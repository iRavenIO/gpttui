package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// The action row under the selected answer: its keys as pills, which the
// mouse can click too. Share asks first, as it publishes the chat.

const (
	actNone = iota
	actCopy
	actShare
	actRead
	actStopRead
	actOpen
	actCode // actCode+n is code block n
)

// action is one item of the row; act 0 is a label that does nothing.
type action struct {
	act        int
	key, label string
}

// actionsAt is the message the row is under, or -1: the selected answer,
// once it is complete.
func (m *window) actionsAt() int {
	i := m.msgSel
	if i < 0 || i >= len(m.thread.Messages) {
		return -1
	}
	msg := m.thread.Messages[i]
	if msg.Role != "assistant" || (strings.TrimSpace(msg.Text) == "" && len(m.picList(i)) == 0) {
		return -1
	}
	if m.streaming() && i == len(m.thread.Messages)-1 {
		return -1
	}
	return i
}

func (m *window) actions(i int) []action {
	read := "Read aloud"
	switch {
	case m.speech.paused:
		read = "Resume"
	case m.speech.state != speechIdle && !m.speech.susu:
		read = "Pause"
	}
	msg := m.thread.Messages[i]
	var out []action
	hasText := strings.TrimSpace(cleanMarkup(m.display(msg.Text))) != ""
	if hasText {
		out = append(out, action{actCopy, "y", "Copy"})
	}
	out = append(out, action{actShare, "S", "Share"})
	if hasText {
		if m.speech.state == speechIdle || !m.speech.susu {
			out = append(out, action{actRead, "r", read})
		}
		if m.speech.state != speechIdle {
			out = append(out, action{actStopRead, "R", "Stop"})
		}
	}
	if len(m.picList(i)) > 0 && m.imagesOn() {
		out = append(out, action{actOpen, "o", "Open picture"})
	}
	// Every block of the answer can be copied, so every one gets a pill
	// with its number and what it is. The row drops whatever does not fit
	// on one line, so the blocks nearest the start are the ones shown.
	if blocks := copyableBlocks(m.display(msg.Text)); worthPills(blocks) {
		out = append(out, action{actNone, "", "Copy a block"})
		for _, b := range blocks {
			out = append(out, action{actCode + b.n, fmt.Sprintf("%dy", b.n), clipLabel(b.label(), 12)})
		}
	}
	return out
}

// placedAction is an action and the cells it takes on its row.
type placedAction struct {
	action
	x, w int
}

// placeActions lays the row out from x in w cells; what does not fit is
// left out, so the row is always one line. When the blocks do not all fit
// with their labels, the labels go instead of the blocks: a number you can
// click is worth more than a name you cannot reach.
func (m *window) placeActions(i, x, w int) []placedAction {
	acts := m.actions(i)
	if out, all := layActions(acts, x, w); all {
		return out
	}
	bare := make([]action, len(acts))
	copy(bare, acts)
	for k := range bare {
		if bare[k].act > actCode {
			bare[k].label = ""
		}
	}
	out, _ := layActions(bare, x, w)
	return out
}

// layActions places as many of the row's items as fit, and says whether
// they all did.
func layActions(acts []action, x, w int) ([]placedAction, bool) {
	var out []placedAction
	at := x
	for k, a := range acts {
		text := strings.TrimSpace(a.key + " " + a.label)
		pw := runewidth.StringWidth(text) + 2
		if at+pw > x+w {
			return out, false
		}
		out = append(out, placedAction{a, at, pw})
		at += pw + 1
		_ = k
	}
	return out, true
}

func (m *window) drawActions(cv *tk.Canvas, x, y, w, i int) {
	accent := m.theme.Accent()
	for _, p := range m.placeActions(i, x, w) {
		if p.act == actNone {
			cv.Text(p.x+1, y, p.label, tk.Style{Faint: true}, p.w-1)
			continue
		}
		bg := tk.Style{BG: m.theme.Sel()}
		keySt := tk.Style{BG: bg.BG, FG: accent, Bold: true}
		if m.hover.kind == hitAction && m.hover.act == p.act && m.hover.index == i {
			bg = tk.Style{BG: accent, FG: tk.ReadableOn(accent)}
			keySt = tk.Style{BG: accent, FG: bg.FG, Bold: true}
		}
		cv.Fill(p.x, y, p.w, 1, bg)
		n := cv.Text(p.x+1, y, p.key, keySt, p.w-2)
		if p.label != "" {
			cv.Text(p.x+1+n+1, y, p.label, bg, p.w-n-3)
		}
	}
}

// doAction runs an action of the row on message i.
func (m *window) doAction(i, act int) tea.Cmd {
	if i < 0 || i >= len(m.thread.Messages) {
		return nil
	}
	m.msgSel = i
	switch {
	case act == actCopy:
		return m.copyAnswer()
	case act == actShare:
		return m.share()
	case act == actRead:
		return m.readAloud()
	case act == actStopRead:
		return m.readStop()
	case act == actOpen:
		return m.openImage(0)
	case act > actCode:
		return m.copyBlock(act-actCode, "")
	}
	return nil
}

// --- yes/no questions --------------------------------------------------------------

// confirm is a question in the status line; y runs yes, n or esc says no.
type confirm struct {
	text string
	yes  func() tea.Cmd
	no   string
}

// askKey answers the question. Yes needs one deliberate key: a single y,
// not pasted and not part of keys that came together; anything else
// leaves the question open.
func (m *window) askKey(k tea.KeyMsg) tea.Cmd {
	q := m.ask
	single := k.Type == tea.KeyRunes && len(k.Runes) == 1 && !k.Paste && !k.Alt
	switch {
	case single && (k.Runes[0] == 'y' || k.Runes[0] == 'Y'):
		m.ask = nil
		return q.yes()
	case single && (k.Runes[0] == 'n' || k.Runes[0] == 'N'), k.Type == tea.KeyEsc, k.Type == tea.KeyCtrlC:
		m.ask = nil
		return m.say(q.no, false)
	}
	return nil
}

// --- sharing -----------------------------------------------------------------------

type shareMsg struct {
	url, id string
	err     error
}

type unshareMsg struct {
	id  string
	err error
}

// share asks, then makes ChatGPT's public link to the open conversation.
func (m *window) share() tea.Cmd {
	s, ok := m.b.(Sharer)
	if !ok {
		return m.say("Sharing is not available", true)
	}
	switch {
	case m.temporary:
		return m.say("A temporary chat cannot be shared", true)
	case m.thread.ID == "":
		return m.say("There is nothing to share yet: open a conversation first", true)
	}
	if why := m.pageBusy(); why != "" {
		return m.say(why, true)
	}
	id := m.thread.ID
	m.ask = &confirm{
		text: "Make a public link anyone can open? y/n",
		no:   "Not shared",
		yes: func() tea.Cmd {
			return tea.Batch(m.say("Making the link…", false), func() tea.Msg {
				url, sid, err := s.Share(id)
				return shareMsg{url: url, id: sid, err: err}
			})
		},
	}
	return nil
}

func (m *window) shared(msg shareMsg) tea.Cmd {
	if msg.err != nil {
		return m.fail(msg.err)
	}
	if msg.id != "" {
		m.lastShare = msg.id
	}
	if err := m.copyText(msg.url); err != nil {
		return m.sayFor("Link: "+msg.url+" (copying failed: "+strings.TrimSuffix(plainError(err), ".")+")", true, 15*time.Second)
	}
	return m.sayFor("Link copied: "+msg.url, false, 15*time.Second)
}

// unshare asks, then removes the last link made in this window.
func (m *window) unshare() tea.Cmd {
	s, ok := m.b.(Sharer)
	if !ok {
		return m.say("Sharing is not available", true)
	}
	if m.lastShare == "" {
		return m.say("No link was made in this window", true)
	}
	id := m.lastShare
	m.ask = &confirm{
		text: "Remove the public link? Nobody will be able to open it. y/n",
		no:   "The link stays",
		yes: func() tea.Cmd {
			return func() tea.Msg { return unshareMsg{id: id, err: s.Unshare(id)} }
		},
	}
	return nil
}

func (m *window) unshared(msg unshareMsg) tea.Cmd {
	if msg.err != nil {
		return m.fail(msg.err)
	}
	if m.lastShare == msg.id {
		m.lastShare = ""
	}
	return m.say("Link removed", false)
}
