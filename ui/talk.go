package ui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// Voice mode: a live spoken conversation on the open chat. ChatGPT's page
// does the audio; the window shows the state as a little picture of soot
// sprites and the transcript as chat bubbles. When it ends, the
// conversation is opened again so what was said stays.

// talk is the voice session the window shows.
type talk struct {
	on     bool
	state  string // the last state the page reported
	muted  bool
	ending bool
	// endEarly: the end was asked before VoiceStart answered, when there
	// may be no session yet to end; it is asked again once there is.
	endEarly bool
	turns    []VoiceTurn
	convID   string
	events   <-chan VoiceEvent
	gen      int // each session; ticks of an older one are dropped
	frame    int
}

type voiceStartedMsg struct {
	ch  <-chan VoiceEvent
	err error
}

type voiceEventMsg struct {
	ev VoiceEvent
	ok bool // false: the channel closed
}

type voiceMutedMsg struct {
	muted bool
	err   error
}

type voiceEndMsg struct{ err error }

type voiceTickMsg struct{ gen int }

func waitVoice(ch <-chan VoiceEvent) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		return voiceEventMsg{ev: ev, ok: ok}
	}
}

// voiceMode starts voice mode, or ends it when it is on. It works on normal
// chats only: on a temporary chat or a chat not started yet a new normal
// chat opens first.
func (m *window) voiceMode() tea.Cmd {
	if m.talk.on {
		return m.endTalk()
	}
	if _, ok := m.b.(Voicer); !ok {
		return m.say("Voice mode is not available", true)
	}
	if why := m.pageBusy(); why != "" {
		return m.say(why, true)
	}
	if m.temporary || m.thread.ID == "" {
		m.talkAfterNew = "Voice mode: started a new chat"
		if m.temporary {
			m.talkAfterNew = "Voice mode works in normal chats; started a new chat"
		}
		m.busy = pageNewChat
		b := m.b
		return func() tea.Msg { return newChatMsg{false, b.New(false)} }
	}
	return m.startTalk()
}

func (m *window) startTalk() tea.Cmd {
	v, ok := m.b.(Voicer)
	if !ok {
		return m.say("Voice mode is not available", true)
	}
	m.stopSpeaking()
	m.leaveComposer(paneChat)
	m.busy = pageVoice
	m.talk = talk{on: true, state: "connecting", convID: m.thread.ID, gen: m.talk.gen + 1}
	return tea.Batch(
		func() tea.Msg {
			ch, err := v.VoiceStart()
			return voiceStartedMsg{ch, err}
		},
		m.nextFrame(),
	)
}

func (m *window) nextFrame() tea.Cmd {
	gen := m.talk.gen
	return tea.Tick(m.frameEvery, func(time.Time) tea.Msg { return voiceTickMsg{gen} })
}

func (m *window) voiceTick(msg voiceTickMsg) tea.Cmd {
	if !m.talk.on || msg.gen != m.talk.gen {
		return nil
	}
	m.talk.frame++
	return m.nextFrame()
}

func (m *window) voiceStarted(msg voiceStartedMsg) tea.Cmd {
	if !m.talk.on {
		return nil
	}
	if msg.err != nil {
		m.talk = talk{gen: m.talk.gen + 1}
		m.busy = pageIdle
		if errors.Is(msg.err, ErrVoiceCancelled) {
			return m.say("Voice mode cancelled", false)
		}
		return m.fail(msg.err)
	}
	m.talk.events = msg.ch
	if m.talk.endEarly {
		m.talk.endEarly = false
		return tea.Batch(waitVoice(msg.ch), m.askEnd())
	}
	return waitVoice(msg.ch)
}

func (m *window) voiceEvent(msg voiceEventMsg) tea.Cmd {
	if !m.talk.on {
		return nil
	}
	if !msg.ok {
		return m.finishTalk(nil)
	}
	ev := msg.ev
	if ev.Turns != nil {
		m.talk.turns = ev.Turns
	}
	if ev.ConversationID != "" {
		m.talk.convID = ev.ConversationID
	}
	switch ev.State {
	case "ended":
		return m.finishTalk(nil)
	case "error":
		if ev.Err == nil {
			ev.Err = errors.New("voice mode stopped with an error")
		}
		return m.finishTalk(ev.Err)
	case "muted":
		m.talk.muted = true
	case "listening":
		m.talk.muted = false
	}
	if ev.State != "" {
		m.talk.state = ev.State
	}
	return waitVoice(m.talk.events)
}

// finishTalk closes the voice view and opens the conversation again. The
// engine frees the page before its last event, so the open can start at
// once; a page still changing its address gets one more try (reopen).
func (m *window) finishTalk(err error) tea.Cmd {
	t := m.talk
	m.talk = talk{gen: t.gen + 1}
	m.busy = pageIdle
	id := firstOf(t.convID, m.thread.ID)
	if len(m.thread.Messages) == 0 {
		// what was said stays in view until the conversation is loaded
		m.thread.ID, m.thread.Messages = id, turnMessages(t.turns)
		m.msgSel, m.follow = len(m.thread.Messages)-1, true
	}
	var cmds []tea.Cmd
	if err != nil {
		cmds = append(cmds, m.fail(fmt.Errorf("voice mode stopped: %w", err)))
	} else {
		cmds = append(cmds, m.say("Voice mode ended", false))
	}
	if id != "" {
		m.reopen, m.reopenTry = id, true
		cmds = append(cmds, m.open(id))
	} else {
		cmds = append(cmds, m.loadConvs(0))
	}
	return tea.Batch(cmds...)
}

func (m *window) toggleMute() tea.Cmd {
	v, ok := m.b.(Voicer)
	if !ok || !m.talk.on {
		return nil
	}
	if m.talk.ending {
		return m.say("Wait: voice mode is ending", false)
	}
	muted := !m.talk.muted
	return func() tea.Msg { return voiceMutedMsg{muted, v.VoiceMute(muted)} }
}

func (m *window) voiceMuted(msg voiceMutedMsg) tea.Cmd {
	if !m.talk.on {
		return nil
	}
	if msg.err != nil {
		return m.fail(msg.err)
	}
	m.talk.muted = msg.muted
	if msg.muted {
		if m.talk.state == "listening" {
			m.talk.state = "muted"
		}
		return m.say("Muted: ChatGPT does not hear you; m unmutes", false)
	}
	if m.talk.state == "muted" {
		m.talk.state = "listening"
	}
	return m.say("Listening again", false)
}

// endTalk asks the page to end voice mode; the view closes when the page
// says it has ended.
func (m *window) endTalk() tea.Cmd {
	if !m.talk.on {
		return nil
	}
	if m.talk.ending {
		return m.say("Wait: voice mode is ending", false)
	}
	m.talk.ending = true
	if m.talk.events == nil {
		m.talk.endEarly = true
	}
	return m.askEnd()
}

func (m *window) askEnd() tea.Cmd {
	v, ok := m.b.(Voicer)
	if !ok {
		return nil
	}
	return func() tea.Msg { return voiceEndMsg{v.VoiceEnd()} }
}

func (m *window) voiceEndAnswered(msg voiceEndMsg) tea.Cmd {
	if !m.talk.on || msg.err == nil {
		return nil
	}
	m.talk.ending = false
	return m.fail(msg.err)
}

func (m *window) voiceKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "m":
		return m.toggleMute()
	case "v", "esc", "ctrl+c":
		return m.endTalk()
	case "?":
		m.popup, m.helpTop = popHelp, 0
	case ":":
		m.openCmdline("")
	case "q":
		return m.quit()
	default:
		if k.Type == tea.KeyRunes {
			return m.say("Voice mode: m mutes, v or esc ends", false)
		}
	}
	return nil
}

func turnMessages(turns []VoiceTurn) []Message {
	var out []Message
	for _, t := range turns {
		if strings.TrimSpace(t.Text) == "" {
			continue
		}
		role := "assistant"
		if t.Role == "user" {
			role = "user"
		}
		out = append(out, Message{Role: role, Text: t.Text})
	}
	return out
}

// --- the voice view ---------------------------------------------------------------

// look is what the picture shows: the state, with muted winning over
// listening (the page may still say listening for a moment).
func (t talk) look() string {
	switch {
	case t.ending:
		return "ending"
	case t.muted || t.state == "muted":
		return "muted"
	case t.state == "listening":
		return "listening"
	}
	return "connecting"
}

func (m *window) talkCaption() (string, string) {
	switch m.talk.look() {
	case "ending":
		return "Ending…", ""
	case "muted":
		return "Muted", "ChatGPT does not hear you · m unmutes"
	case "listening":
		return "Listening", "speak now"
	}
	return "Connecting" + strings.Repeat(".", m.talk.frame/3%4), ""
}

const pictureRows = 7 // spare row, sprites, caption, keys, rule

func (m *window) drawVoice(cv *tk.Canvas, x, y, w, h int) {
	title := firstOf(strings.TrimSpace(m.thread.Title), "New chat")
	m.panel(cv, x, y, w, h, "Voice · "+title, "", true)
	m.hits = append(m.hits, hit{x: x, y: y, w: w, h: h, kind: hitChat})
	ix, iw, top, area := x+2, w-4, y+1, h-2
	if area >= pictureRows+3 {
		m.drawSprites(cv, ix, top, iw)
		top += 4
		area -= 4
	}
	head, sub := m.talkCaption()
	line := head
	if sub != "" {
		line += "  ·  " + sub
	}
	cv.Text(ix+max(0, (iw-runewidth.StringWidth(line))/2), top, head, tk.Style{FG: m.theme.Accent(), Bold: true}, iw)
	if sub != "" {
		hx := ix + max(0, (iw-runewidth.StringWidth(line))/2) + runewidth.StringWidth(head)
		cv.Text(hx, top, "  ·  "+sub, tk.Style{Faint: true}, max(0, ix+iw-hx))
	}
	keys := "m mute · v or esc ends · ? keys"
	if m.talk.muted {
		keys = "m unmute · v or esc ends · ? keys"
	}
	cv.Text(ix+max(0, (iw-runewidth.StringWidth(keys))/2), top+1, keys, tk.Style{Faint: true}, iw)
	for i := 0; i < iw; i++ {
		cv.Set(ix+i, top+2, '─', tk.Style{FG: m.theme.Line()})
	}
	top, area = top+3, area-3
	if area <= 0 {
		return
	}
	msgs := turnMessages(m.talk.turns)
	if len(msgs) == 0 {
		hint := "What you say and what ChatGPT answers shows here"
		cv.Text(ix+max(0, (iw-runewidth.StringWidth(hint))/2), top+area/2, hint, tk.Style{Faint: true}, iw)
		return
	}
	lines := m.layoutMessages(msgs, iw, false, -1)
	for i := range lines {
		lines[i].msg = -1 // nothing is selected in the transcript
	}
	// always the newest at the bottom
	from := max(0, len(lines)-area)
	for row := 0; row < area && from+row < len(lines); row++ {
		m.drawLine(cv, ix, top+row, iw, lines[from+row])
	}
	if from > 0 {
		cv.TextRight(x, top-1, w-2, " ↑ earlier ", tk.Style{Faint: true})
	}
}

// The picture: three soot sprites, as on the owner's desktop. Each state
// has its own look: connecting, they hop one after another with sleepy
// eyes; listening, eyes wide open looking around; muted, eyes shut and a
// drifting z; ending, still.

var spriteBody = [3]string{" ⣠⣾⣿⣷⣄ ", "⣾⣿⣿⣿⣿⣿⣷", " ⠙⢿⣿⡿⠋ "}

const spriteW, spriteGap = 7, 3

func (m *window) drawSprites(cv *tk.Canvas, x, y, w int) {
	f := m.talk.frame
	look := m.talk.look()
	n := 3
	total := n*spriteW + (n-1)*spriteGap
	if total > w {
		n, total = 1, spriteW
	}
	sx := x + (w-total)/2
	soot := tk.Style{FG: m.theme.Soot()}
	eyeSt := tk.Style{FG: "#FFFFFF", Bold: true}
	if look == "ending" {
		soot.Faint, eyeSt = true, tk.Style{Faint: true}
	}
	for i := 0; i < n; i++ {
		px := sx + i*(spriteW+spriteGap)
		lift, eye, gaze := 0, '•', 0
		switch look {
		case "connecting":
			if (f/2)%(n+2) == i {
				lift = 1
			}
		case "listening":
			eye = '●'
			gaze = []int{0, -1, 0, 1}[(f/8)%4]
			if (f+i*7)%30 == 0 {
				eye = '─' // a blink
			}
		case "muted":
			eye = '─'
			if i == n/2 {
				zx := px + spriteW - 1 + (f/5)%2
				cv.Set(zx, y+(f/10)%2, 'z', tk.Style{Faint: true})
			}
		}
		top := y + 1 - lift
		for r, row := range spriteBody {
			cx := px
			for _, ch := range row {
				if ch != ' ' {
					cv.Set(cx, top+r, ch, soot)
				}
				cx++
			}
		}
		cv.Set(px+2+gaze, top+1, eye, eyeSt)
		cv.Set(px+4+gaze, top+1, eye, eyeSt)
	}
}
