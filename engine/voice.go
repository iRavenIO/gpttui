package engine

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"
)

// VoiceEvent is what VoiceStart streams back. Turns is nil when only the
// state changed, and the whole transcript of the session when it changed.
type VoiceEvent struct {
	State          string // "connecting" | "listening" | "muted" | "ended" | "error"
	Turns          []VoiceTurn
	ConversationID string
	Err            error
}

type VoiceTurn struct{ Role, Text string } // Role: "user" | "assistant"

var (
	ErrVoiceTemporary = errors.New("Voice mode is not available in temporary chats")
	ErrVoiceCancelled = errors.New("voice mode was cancelled")
)

// The waits of a voice session; tests shorten them.
var (
	// voiceConnect is how long voice mode may take to come up.
	voiceConnect = 30 * time.Second
	// voiceQuiet is how long the watcher may go without a word before it is
	// put in again (it says something every 3 s).
	voiceQuiet = 10 * time.Second
	// voiceFetchEvery spaces the conversation fetches that fill in
	// ChatGPT's spoken answers.
	voiceFetchEvery = 1500 * time.Millisecond
	// voiceSaved is how long a new chat may take to get its id after the end.
	voiceSaved = 15 * time.Second
	// voiceEndWait is how long End Voice may take before the next, firmer
	// step (the page is never loaded again; see endVoicePage).
	voiceEndWait = 5 * time.Second
	// endConfirm is how long "ended" must hold before it counts: the page
	// redraws its buttons and may drop End Voice for a moment.
	endConfirm = 500 * time.Millisecond
	// buttonPoll spaces the button reads while waiting for the page.
	buttonPoll = 200 * time.Millisecond
	// pageWait is how long one read of the page may take.
	pageWait = 5 * time.Second
	// voiceEndLimit is how long VoiceEnd waits for the session to be over.
	voiceEndLimit = 2 * time.Minute
)

// voiceButtons are the labels that tell the voice session's state.
var voiceButtons = []string{labelStartVoice, labelEndVoice, labelMicOff, labelMicOn}

// voiceMsg is one snapshot from voiceJS.
type voiceMsg struct {
	P string      `json:"p"` // location.pathname
	B []string    `json:"b"` // voice buttons present
	U []voiceUnit `json:"u"`
}

// voiceUnit is one "You said:" / "ChatGPT said:" block of the page.
type voiceUnit struct {
	L string `json:"l"` // the label
	R string `json:"r"` // data-conversation-role, when the page sets it
	T string `json:"t"` // the block's text, label included
}

// voiceSession is published as soon as VoiceStart holds the page, so
// VoiceEnd can cancel a start too. Only the session itself ends the page's
// voice mode; VoiceEnd signals and waits for done.
type voiceSession struct {
	in      chan voiceMsg
	end     chan struct{} // closed by VoiceEnd
	endOnce sync.Once
	done    chan struct{} // closed when the session is over and the page free
}

func newVoiceSession() *voiceSession {
	return &voiceSession{in: make(chan voiceMsg, 256), end: make(chan struct{}), done: make(chan struct{})}
}

func (s *voiceSession) ending() { s.endOnce.Do(func() { close(s.end) }) }

func (s *voiceSession) cancelled() bool {
	select {
	case <-s.end:
		return true
	default:
		return false
	}
}

var convPathRE = regexp.MustCompile(`^/c/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/?$`)

// conversationFromPath is the id in /c/<id>. A new chat first shows
// /c/local-chatgpt:<uuid>, which is no id yet.
func conversationFromPath(p string) string {
	if m := convPathRE.FindStringSubmatch(p); m != nil {
		return m[1]
	}
	return ""
}

// unsaved says the page is a new chat whose id is not known yet.
func unsaved(p string) bool { return strings.HasPrefix(p, "/c/local-chatgpt") }

// voiceState reads the state from the voice buttons present. Before End
// Voice shows the session is still connecting (the page shows "Turn on
// microphone" then too). The page does not show whether ChatGPT is
// speaking, so an open microphone is "listening". Whether the session has
// ended is not read from one snapshot: see voiceRun.over.
func voiceState(buttons []string) string {
	switch {
	case hasLabel(buttons, labelEndVoice) && hasLabel(buttons, labelMicOn):
		return "muted"
	case hasLabel(buttons, labelEndVoice):
		return "listening"
	}
	return "connecting"
}

// voiceOver says the page holds no voice session: no End Voice or
// microphone button is left, and the composer is back (Start Voice, or
// Dictate when text in the composer shows Send instead of Start Voice).
func voiceOver(b map[string]bool) bool {
	return (b[labelStartVoice] || b[labelDictate]) && !b[labelEndVoice] && !b[labelMicOff] && !b[labelMicOn]
}

// parseVoiceTurns turns the page's blocks into turns. The role attribute
// wins when the page sets it (only on ChatGPT's blocks today); else the
// label says who spoke. ChatGPT's spoken answers have no text in the page:
// those turns keep an empty Text for mergeTurns to fill.
func parseVoiceTurns(units []voiceUnit) []VoiceTurn {
	var out []VoiceTurn
	for _, u := range units {
		label := strings.TrimSpace(u.L)
		role := u.R
		if role != "user" && role != "assistant" {
			switch label {
			case "You said:":
				role = "user"
			case "ChatGPT said:":
				role = "assistant"
			default:
				continue
			}
		}
		text := strings.TrimSpace(u.T)
		text = strings.TrimSpace(strings.TrimPrefix(text, label))
		out = append(out, VoiceTurn{Role: role, Text: text})
	}
	return out
}

// mergeTurns lays the saved conversation over the page's turns: the page
// has the user's words as they are heard, the conversation has ChatGPT's
// spoken answers. Turns without text are left out.
func mergeTurns(page, saved []VoiceTurn) []VoiceTurn {
	n := max(len(page), len(saved))
	out := make([]VoiceTurn, 0, n)
	for i := 0; i < n; i++ {
		var t VoiceTurn
		if i < len(page) {
			t = page[i]
		}
		if t.Text == "" && i < len(saved) && (t.Role == "" || t.Role == saved[i].Role) {
			t = saved[i]
		}
		if t.Text != "" {
			out = append(out, t)
		}
	}
	return out
}

// needSaved says whether a turn of the page waits for its text.
func needSaved(page, saved []VoiceTurn) bool {
	for i, t := range page {
		if t.Text == "" && (i >= len(saved) || saved[i].Text == "") {
			return true
		}
	}
	return false
}

func sameTurns(a, b []VoiceTurn) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func threadTurns(th Thread, from int) []VoiceTurn {
	var out []VoiceTurn
	for i := from; i < len(th.Messages); i++ {
		out = append(out, VoiceTurn{Role: th.Messages[i].Role, Text: th.Messages[i].Text})
	}
	return out
}

// voiceUnitsJS counts the said-blocks already in the page, so a session on
// an open conversation reports only its own turns.
const voiceUnitsJS = `[...document.querySelectorAll('main h4')].filter(h=>/ said:$/.test((h.innerText||'').trim())).length`

// VoiceStart starts ChatGPT's voice mode on the current chat. The page does
// the audio; the transcript is read from the page and the conversation.
// The page stays held until the session ends (VoiceEnd, or the page ends
// it); the channel is closed after the "ended" or "error" event, and the
// page is free again before that event is sent.
func (e *Engine) VoiceStart() (<-chan VoiceEvent, error) {
	if !e.page.TryLock() {
		return nil, ErrBusy
	}
	s := newVoiceSession()
	e.mu.Lock()
	e.voice = s
	e.mu.Unlock()
	release := func() {
		e.c.eval(voiceOffJS, pageWait)
		e.mu.Lock()
		e.voice = nil
		e.mu.Unlock()
		e.page.Unlock()
	}
	convID := ""
	// fail ends a start that never reached the session. Once Start Voice
	// may have been clicked, the page's session is torn down first.
	fail := func(err error, clicked bool) (<-chan VoiceEvent, error) {
		if clicked {
			e.endVoicePage()
		}
		release()
		close(s.done)
		return nil, err
	}
	pg, err := e.where()
	if err != nil {
		return fail(err, false)
	}
	if pg.Temp {
		return fail(ErrVoiceTemporary, false)
	}
	convID = conversationFromPath(pg.Path)
	pageFrom, savedFrom := 0, 0
	if raw, err := e.c.eval(voiceUnitsJS, pageWait); err == nil {
		json.Unmarshal(raw, &pageFrom)
	}
	if convID != "" {
		th, err := e.Thread(convID)
		if err != nil {
			return fail(err, false)
		}
		savedFrom = len(th.Messages)
	}
	// Start Voice is only there while the composer is empty.
	if err := e.clearComposer(); err != nil {
		return fail(err, false)
	}
	if _, err := e.c.eval(voiceJS, pageWait); err != nil {
		return fail(err, false)
	}
	if s.cancelled() {
		return fail(ErrVoiceCancelled, false)
	}
	ok, err := e.click(labelStartVoice, 15*time.Second)
	if err != nil {
		// The click may have landed before the page stopped answering.
		return fail(err, true)
	}
	if !ok {
		return fail(errors.New("ChatGPT shows no Start Voice button here"), false)
	}
	out := make(chan VoiceEvent, 64)
	out <- VoiceEvent{State: "connecting", ConversationID: convID}
	go func() {
		v := voiceRun{e: e, s: s, out: out, convID: convID, pageFrom: pageFrom, savedFrom: savedFrom, state: "connecting"}
		err := v.follow()
		// Every way out ends the page's session for sure.
		e.endVoicePage()
		v.finish()
		// The page is free before the last event, so the caller can open
		// the conversation as soon as it sees it.
		release()
		ev := VoiceEvent{State: "ended", Turns: v.turns, ConversationID: v.convID}
		if err != nil {
			ev.State, ev.Err = "error", err
		}
		v.emit(ev, true)
		close(out)
		close(s.done)
	}()
	return out, nil
}

// voiceRun follows one voice session.
type voiceRun struct {
	e         *Engine
	s         *voiceSession
	out       chan<- VoiceEvent
	convID    string
	pageFrom  int // said-blocks in the page before the session
	savedFrom int // messages in the conversation before the session

	active    bool      // End Voice was seen
	goneSince time.Time // when End Voice was first missing after that
	state     string
	turns     []VoiceTurn
	page      []VoiceTurn
	saved     []VoiceTurn
	lastFetch time.Time
}

func (v *voiceRun) emit(ev VoiceEvent, must bool) {
	if !must {
		select {
		case v.out <- ev:
		default: // a later event carries the whole state again
		}
		return
	}
	select {
	case v.out <- ev:
	case <-time.After(5 * time.Second):
	}
}

// fetch reads ChatGPT's spoken answers from the saved conversation.
func (v *voiceRun) fetch() {
	if v.convID == "" {
		return
	}
	v.lastFetch = time.Now()
	if th, err := v.e.Thread(v.convID); err == nil {
		v.saved = threadTurns(th, v.savedFrom)
	}
}

// follow reports the session until it is over: nil when VoiceEnd asked or
// the page ended it, else why it stopped. It never ends the page itself;
// its caller does, on every way out.
func (v *voiceRun) follow() error {
	connect := time.NewTimer(voiceConnect)
	defer connect.Stop()
	quiet := time.NewTimer(voiceQuiet)
	defer quiet.Stop()
	misses := 0
	for {
		select {
		case <-v.e.c.dead:
			return errEngineStopped
		case <-v.s.end:
			return nil
		case <-connect.C:
			if !v.active {
				return errors.New("voice mode did not start" + micHint)
			}
		case <-quiet.C:
			// The page lost the watcher (or never ran it): put it in again.
			if _, err := v.e.c.eval(voiceJS, pageWait); err != nil {
				if misses++; misses >= 3 {
					return errors.New("lost the voice mode page")
				}
			} else {
				misses = 0
			}
			quiet.Reset(voiceQuiet)
		case m := <-v.s.in:
			if !quiet.Stop() {
				select {
				case <-quiet.C:
				default:
				}
			}
			quiet.Reset(voiceQuiet)
			if id := conversationFromPath(m.P); id != "" {
				v.convID = id
			}
			page := parseVoiceTurns(m.U)
			if len(page) >= v.pageFrom {
				page = page[v.pageFrom:]
			} else {
				page = nil
			}
			v.page = page
			if v.over(m.B, time.Now()) {
				return nil
			}
			st := voiceState(m.B)
			if st == "connecting" && v.active {
				st = v.state // End Voice is gone for a moment: not confirmed yet
			}
			if needSaved(v.page, v.saved) && time.Since(v.lastFetch) > voiceFetchEvery {
				v.fetch()
			}
			v.report(st)
		}
	}
}

// over says whether the page ended the session: once it was connected,
// Start Voice is back, or End Voice is missing from two snapshots at least
// endConfirm apart and from a direct read of the buttons.
func (v *voiceRun) over(buttons []string, now time.Time) bool {
	if hasLabel(buttons, labelEndVoice) {
		v.active, v.goneSince = true, time.Time{}
		return false
	}
	if !v.active {
		return false
	}
	if hasLabel(buttons, labelStartVoice) {
		return true
	}
	if v.goneSince.IsZero() {
		v.goneSince = now
		return false
	}
	if now.Sub(v.goneSince) < endConfirm {
		return false
	}
	b, err := v.e.buttons(labelEndVoice)
	return err == nil && !b[labelEndVoice]
}

// report sends the state, with the transcript only when it changed.
func (v *voiceRun) report(st string) {
	ev := VoiceEvent{State: st, ConversationID: v.convID}
	if turns := mergeTurns(v.page, v.saved); !sameTurns(turns, v.turns) {
		v.turns = turns
		ev.Turns = turns
	}
	if ev.Turns == nil && st == v.state {
		return
	}
	v.state = st
	v.emit(ev, false)
}

// finish runs once the page's session is over: it waits for the
// conversation id (a new chat keeps its /c/local-chatgpt:... address until
// the session is saved, after the end) and a little for ChatGPT's last
// spoken answer to be saved, so the last event has the whole transcript.
func (v *voiceRun) finish() {
	if v.e.c.isDead() {
		v.turns = mergeTurns(v.page, v.saved)
		return
	}
	for deadline := time.Now().Add(voiceSaved); v.convID == "" && time.Now().Before(deadline); {
		pg, err := v.e.where()
		if err != nil {
			break
		}
		if v.convID = conversationFromPath(pg.Path); v.convID == "" {
			if !unsaved(pg.Path) {
				break // the page was loaded again elsewhere: no id to wait for
			}
			time.Sleep(300 * time.Millisecond)
		}
	}
	for i := 0; i < 4 && v.convID != ""; i++ {
		v.fetch()
		if !needSaved(v.page, v.saved) && len(v.saved) > 0 && v.saved[len(v.saved)-1].Role == "assistant" {
			break
		}
		time.Sleep(voiceFetchEvery)
	}
	v.turns = mergeTurns(v.page, v.saved)
}

func hasLabel(list []string, label string) bool {
	for _, l := range list {
		if l == label {
			return true
		}
	}
	return false
}

// endVoicePage ends the page's voice session for sure, the one way it is
// ended, without ever loading the page again: it clicks End Voice until
// the page is back to Start Voice (seen for endConfirm). If that does not
// happen within voiceEndWait, it turns the microphone off with the page's
// own button, presses Escape and clicks End Voice again for one more
// voiceEndWait. A lost connection is replaced by a new one to the same
// page. Only when all that fails is the browser closed, so no microphone
// is ever left on.
func (e *Engine) endVoicePage() {
	c := e.c
	if c.isDead() {
		nc, err := dial(c.url)
		if err != nil {
			logf("voice mode: the page cannot be reached; closing the browser")
			shutBrowser()
			return
		}
		defer nc.close()
		c = nc
	}
	if endVoiceOn(c) {
		return
	}
	c.eval(clickJS(labelMicOff), pageWait)
	pressEscape(c)
	if endVoiceOn(c) {
		return
	}
	logf("voice mode did not end on the page; closing the browser")
	shutBrowser()
}

// endVoiceOn clicks End Voice on the page behind c until the session is
// over (true), for at most voiceEndWait.
func endVoiceOn(c *cdp) bool {
	var overSince time.Time
	for deadline := time.Now().Add(voiceEndWait); time.Now().Before(deadline) && !c.isDead(); time.Sleep(buttonPoll) {
		b, err := buttonsOn(c, append([]string{labelDictate}, voiceButtons...)...)
		if err != nil {
			overSince = time.Time{}
			continue
		}
		if voiceOver(b) {
			if overSince.IsZero() {
				overSince = time.Now()
			} else if time.Since(overSince) >= endConfirm {
				return true
			}
			continue
		}
		overSince = time.Time{}
		if b[labelEndVoice] {
			c.eval(clickJS(labelEndVoice), pageWait)
		}
	}
	return false
}

// pressEscape presses Escape in the page, as a user closing a panel does.
func pressEscape(c *cdp) {
	for _, typ := range []string{"keyDown", "keyUp"} {
		c.call("Input.dispatchKeyEvent", map[string]any{"type": typ, "key": "Escape", "code": "Escape", "windowsVirtualKeyCode": 27}, pageWait)
	}
}

// shutBrowser is the last resort when the page will not end voice mode or
// dictation; tests replace it, so they never touch a real browser.
var shutBrowser = closeBrowser

// VoiceMute turns the microphone off (muted) or on again, and returns once
// the page shows it.
func (e *Engine) VoiceMute(muted bool) error {
	e.mu.Lock()
	s := e.voice
	e.mu.Unlock()
	if s == nil {
		return errors.New("voice mode is not running")
	}
	click, want := labelMicOn, labelMicOff
	if muted {
		click, want = labelMicOff, labelMicOn
	}
	b, err := e.buttons(labelEndVoice, labelMicOn, labelMicOff)
	if err != nil {
		return err
	}
	if !b[labelEndVoice] {
		return errors.New("voice mode is not connected yet")
	}
	if b[want] && !b[click] {
		return nil
	}
	if ok, err := e.click(click, 2*time.Second); err != nil {
		return err
	} else if !ok {
		return errors.New("ChatGPT shows no microphone button")
	}
	ok, err := e.waitButtons(5*time.Second, func(b map[string]bool) bool { return b[want] && !b[click] }, labelMicOn, labelMicOff)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("the microphone did not switch")
	}
	return nil
}

// VoiceEnd asks the voice session to end (also one still starting) and
// waits until it is over and the page free. Nothing running is not an
// error: there is nothing to end.
func (e *Engine) VoiceEnd() error {
	e.mu.Lock()
	s := e.voice
	e.mu.Unlock()
	if s == nil {
		return nil
	}
	s.ending()
	select {
	case <-s.done:
		return nil
	case <-time.After(voiceEndLimit):
		return errors.New("voice mode did not end")
	}
}
