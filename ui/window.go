package ui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"gitlab.com/koushamad/gpttui/listcache"
	"gitlab.com/koushamad/tuikit/clip"
	"gitlab.com/koushamad/tuikit/cmdline"
	tk "gitlab.com/koushamad/tuikit/ui"
)

const (
	pageSize    = 28
	renderEvery = 80 * time.Millisecond
	statusFor   = 4 * time.Second
	// reopenAfter is the pause before the one more try to open the chat
	// after voice mode (its page may still be changing its address).
	reopenAfter = 1500 * time.Millisecond
	// titleAfter is when a chat that is still without a title is fetched
	// (that one conversation, never the list) for it. The answer stream
	// usually names a new chat itself.
	titleAfter = 5 * time.Second
)

// listBackoff are the waits after a failed list request, one after
// another (the last repeats), so a rate limit is not hammered.
var listBackoff = []time.Duration{60 * time.Second, 120 * time.Second, 240 * time.Second}

type pane int

const (
	paneList pane = iota
	paneChat
	paneComposer
)

// pageState is what holds ChatGPT's page: one request at a time.
type pageState int

const (
	pageIdle pageState = iota
	pageOpening
	pageNewChat
	pageStreaming
	pageDictating
	pageVoice
)

type popup int

const (
	popNone popup = iota
	popHelp
	popCmdline
)

// window is the Bubble Tea model.
type window struct {
	b     Backend
	opts  Options
	theme palette
	mode  tk.ColorMode
	md    *renderer

	w, h  int
	focus pane
	popup popup

	// the screens other than Chats (see sections.go)
	sec  sectionID
	secs [nSections]section

	// sidebar
	convs     []Conversation
	more      bool // the last page was full: there may be more
	loading   bool // a list request is out
	listSel   int  // index into visible()
	listTop   int
	filter    string
	filtering bool
	listOff   bool // b hid the list: the chat takes the whole width

	// chat
	thread    Thread
	temporary bool
	msgSel    int       // index into thread.Messages, -1 for none
	scroll    int       // first line of the chat shown
	follow    bool      // keep the end in view (while an answer streams)
	reveal    revealWay // bring the selected message into view, and which way the reader is going
	selFirst  int       // first and last chat line of the selected message, and the rows shown, as last drawn
	selLast   int
	selArea   int
	topMsg    int // the messages at the top and bottom of the chat as last drawn, -1 for none
	botMsg    int
	ansMemo   map[ansKey]ansRows // the answers' rows, kept between frames (answerRows)

	// the page, and the answer being streamed
	busy    pageState // what holds the page now
	draft   string    // the text being sent, back to the composer if Send fails
	sentAt  int       // where the messages added for it begin
	events  <-chan Event
	answer  string // the full answer as it arrives
	dirty   bool   // answer changed since the last draw
	ticking bool

	// composer
	ta  textarea.Model
	att attachState

	// status
	status      string
	bad         bool
	statusSeq   int
	email       string
	signedIn    bool
	signChecked bool // SignedIn has answered
	model       string
	models      []Model
	voice       string

	// keys
	count   int
	pendG   bool
	cmd     *cmdline.Line
	helpTop int

	// read aloud
	speech     speech
	controlCmd tea.Cmd // what control left to run

	// what the last View placed, for the mouse
	hits  []hit
	hover hit       // the action under the mouse (act 0: none)
	sel   textSel   // text dragged over in the chat (selection.go)
	junk  mouseJunk // a mouse report that came as keys (mousejunk.go)

	// a yes/no question in the status line, and what yes does
	ask *confirm

	// code blocks and pictures (see codebox.go and images.go)
	walk       walkState
	copied     copiedState
	pics       *pictures
	imgs       map[string]*imgState
	place      []placement
	imgBusy    bool // a picture is being fetched
	retryArmed bool // a timer waits to fetch a failed picture again

	lastShare    string                // the share id of the last link made here
	tool         string                // the tool for the next message ("" none)
	sentTool     string                // the tool of the message being sent, for a refused send
	sureResearch bool                  // deep research was confirmed for this send
	prev         map[string]*prevState // link previews, by address
	prevBusy     bool                  // a preview is being fetched
	prevArmed    bool                  // a timer waits to fetch a failed preview again
	linkMemo     map[string][]link
	sources      map[string]Source // pages the answers cite, by ref
	wantSrc      bool              // the sources of the open chat are to be read again
	dispMemo     map[string]string
	pins         map[string]bool // chats pinned in gpttui itself
	renameID     string          // the chat the ":rename" typed by the key is for
	dictStarting bool
	dictStopping bool
	talk         talk
	talkAfterNew string        // a new chat opens for voice mode; this is what to say then
	reopen       string        // the chat opened again after voice mode
	reopenTry    bool          // one more try left for it
	frameEvery   time.Duration // the voice picture's animation step

	// the list gate: every list request goes through requestList, at most
	// one per listcache.Gap; wishes meanwhile wait for the next slot
	listAt     time.Time // when the last list request went out
	listUntil  time.Time // no list request before this (after an error)
	listFails  int       // failed list requests in a row
	listSlot   bool      // a tick for the next slot is waiting
	listGen    int       // the slot tick that counts
	wantTop    bool      // the first page is wished
	wantMore   bool      // the next page is wished
	fetched    time.Time // when the list was last read from ChatGPT
	titleAsked map[string]bool

	// replaceable in tests
	now      func() time.Time
	copyText func(string) error
	sys      system
}

type hitKind int

const (
	hitConv hitKind = iota
	hitMessage
	hitComposer
	hitList
	hitChat
	hitAction
	hitChip   // the ✕ of an attached file
	hitCopy   // the Copy label of a code block: index is the message, act the block
	hitLink   // a link in an answer: index is the message, act the link
	hitTab    // a tab of the toolbar: index is the sectionID
	hitSearch // the search field over the sidebar
)

type hit struct {
	x, y, w, h int
	kind       hitKind
	index      int
	act        int // for hitAction: which action (see actions.go)
}

func newWindow(b Backend, opts Options, theme palette, mode tk.ColorMode) *window {
	setRTLFromEnv()
	ta := textarea.New()
	ta.ShowLineNumbers = false
	ta.Prompt = ""
	ta.Placeholder = "Message ChatGPT"
	ta.CharLimit = 0
	ta.KeyMap.InsertNewline.SetKeys("alt+enter", "ctrl+j")
	ta.FocusedStyle.CursorLine = lipgloss.NewStyle()
	ta.FocusedStyle.Base = lipgloss.NewStyle()
	ta.BlurredStyle.Base = lipgloss.NewStyle()
	ta.FocusedStyle.Placeholder = lipgloss.NewStyle().Faint(true)
	ta.BlurredStyle.Placeholder = lipgloss.NewStyle().Faint(true)
	ta.Cursor.SetMode(cursor.CursorStatic)
	ta.SetHeight(1)
	if opts.ReadAloud == "" {
		opts.ReadAloud = "chatgpt"
	}
	m := &window{
		b: b, opts: opts, theme: theme, mode: mode,
		md:         newRenderer(mode, theme.Dark),
		ta:         ta,
		msgSel:     -1,
		selFirst:   -1,
		selLast:    -1,
		topMsg:     -1,
		botMsg:     -1,
		follow:     true,
		model:      opts.Model,
		voice:      opts.Voice,
		copyText:   clip.Copy,
		pics:       &pictures{},
		imgs:       map[string]*imgState{},
		now:        time.Now,
		titleAsked: map[string]bool{},
		sys:        realSystem{},
		frameEvery: 120 * time.Millisecond,
	}
	m.initSections()
	return m
}

// --- messages --------------------------------------------------------------------

type convsMsg struct {
	offset int
	items  []Conversation
	err    error
}

type signedInMsg struct {
	ok    bool
	email string
	err   error
}

type modelsMsg struct {
	models []Model
	err    error
}

type threadMsg struct {
	id  string
	t   Thread
	err error
}

type reopenMsg struct{ id string }

type listSlotMsg struct{ gen int }

type titleCheckMsg struct{ id string }

type titleMsg struct {
	id, title string
	err       error
}

type newChatMsg struct {
	temporary bool
	err       error
}

type sentMsg struct {
	ch  <-chan Event
	err error
}

type eventMsg struct {
	ev Event
	ok bool // false: the channel closed
}

type renderTickMsg struct{}

type statusMsg struct {
	text string
	bad  bool
}

type statusClearMsg struct{ seq int }

// requestList wishes the first page (top) or the next one. It is the
// only way to the list endpoint: ChatGPT limits it hard (HTTP 429), so
// at most one request goes out per listcache.Gap, and wishes made
// meanwhile are served together in the next slot.
func (m *window) requestList(top bool) tea.Cmd {
	if top {
		m.wantTop = true
	} else {
		m.wantMore = true
	}
	return m.pumpList()
}

// pumpList sends the wished request when the gate allows it, else books a
// tick for the moment it does.
func (m *window) pumpList() tea.Cmd {
	if m.loading || (!m.wantTop && !m.wantMore) {
		return nil
	}
	now, at := m.now(), m.nextListAt()
	if now.Before(at) {
		if m.listSlot {
			return nil
		}
		m.listSlot = true
		m.listGen++
		gen := m.listGen
		return tea.Tick(at.Sub(now), func(time.Time) tea.Msg { return listSlotMsg{gen} })
	}
	offset := 0
	if m.wantTop {
		m.wantTop = false
	} else {
		m.wantMore = false
		offset = len(m.convs)
	}
	m.loading, m.listAt = true, now
	b := m.b
	return func() tea.Msg {
		items, err := b.Conversations(offset, pageSize)
		return convsMsg{offset: offset, items: items, err: err}
	}
}

// nextListAt is the first moment the gate lets a list request out.
func (m *window) nextListAt() time.Time {
	var at time.Time
	if !m.listAt.IsZero() {
		at = m.listAt.Add(listcache.Gap)
	}
	if m.listUntil.After(at) {
		at = m.listUntil
	}
	return at
}

// loadCache shows the list saved on disk at once; the gate counts from
// when it was read from ChatGPT, so a list read a moment ago (by another
// gpttui) is not asked again at once.
func (m *window) loadCache() {
	if m.opts.CachePath == "" {
		return
	}
	f, err := listcache.Load(m.opts.CachePath)
	if err != nil {
		return
	}
	m.convs = m.convs[:0]
	for _, it := range f.Items {
		m.convs = append(m.convs, Conversation{ID: it.ID, Title: it.Title, Updated: it.Updated, Pinned: it.Pinned})
	}
	m.sortConvs()
	m.more, m.fetched = f.More, f.Fetched
	if now := m.now(); f.Fetched.Before(now) {
		m.listAt = f.Fetched
	}
}

// saveCache writes the list to disk after every change.
func (m *window) saveCache() {
	if m.opts.CachePath == "" {
		return
	}
	f := listcache.File{Fetched: m.fetched, More: m.more}
	for _, c := range m.convs {
		if !c.Archived {
			f.Items = append(f.Items, listcache.Item{ID: c.ID, Title: c.Title, Updated: c.Updated, Pinned: c.Pinned})
		}
	}
	if err := listcache.Save(m.opts.CachePath, f); err != nil && m.opts.Log != nil {
		m.opts.Log("error saving the list: %v", err)
	}
}

func (m *window) Init() tea.Cmd {
	b := m.b
	m.loadPins()
	m.loadCache()
	return tea.Batch(
		m.requestList(true),
		func() tea.Msg {
			ok, email, err := b.SignedIn()
			return signedInMsg{ok, email, err}
		},
		func() tea.Msg {
			ms, err := b.Models()
			return modelsMsg{ms, err}
		},
	)
}

// say puts a message in the status line for a few seconds.
func (m *window) say(text string, bad bool) tea.Cmd {
	return m.sayFor(text, bad, statusFor)
}

func (m *window) sayFor(text string, bad bool, d time.Duration) tea.Cmd {
	m.status, m.bad = text, bad
	if m.opts.Log != nil {
		level := "status"
		if bad {
			level = "problem"
		}
		m.opts.Log("%s: %s", level, text)
	}
	m.statusSeq++
	seq := m.statusSeq
	return tea.Tick(d, func(time.Time) tea.Msg { return statusClearMsg{seq} })
}

func (m *window) fail(err error) tea.Cmd {
	if err == nil {
		return nil
	}
	return m.say(plainError(err), true)
}

// plainError is err as one sentence for the status line.
func plainError(err error) string {
	s := strings.TrimSpace(err.Error())
	if s == "" {
		return "Something went wrong."
	}
	s = strings.ToUpper(s[:1]) + s[1:]
	if !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, "?") && !strings.HasSuffix(s, "!") {
		s += "."
	}
	return strings.ReplaceAll(s, "\n", " ")
}

func (m *window) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil
	case clipMsg:
		return m, m.clipPasted(msg)
	case tea.KeyMsg:
		if mm, ok, eat := m.junk.feed(msg); eat {
			if ok {
				return m, m.mouse(mm)
			}
			return m, nil
		}
		return m, m.key(msg)
	case tea.MouseMsg:
		return m, m.mouse(msg)
	case convsMsg:
		m.loading = false
		if msg.err != nil {
			return m, m.listFailed(msg)
		}
		m.listFails, m.listUntil = 0, time.Time{}
		m.mergeConvs(msg.offset, msg.items)
		m.more = len(msg.items) >= pageSize
		m.fetched = m.now()
		m.titleFromList()
		m.saveCache()
		return m, m.pumpList()
	case listSlotMsg:
		if msg.gen != m.listGen {
			return m, nil
		}
		m.listSlot = false
		return m, m.pumpList()
	case reopenMsg:
		if m.reopen != msg.id || m.busy != pageIdle {
			return m, nil
		}
		return m, m.open(msg.id)
	case titleCheckMsg:
		return m, m.fetchTitle(msg.id)
	case titleMsg:
		return m, m.gotTitle(msg)
	case signedInMsg:
		m.signChecked, m.signedIn, m.email = true, msg.ok, msg.email
		return m, m.fail(msg.err)
	case modelsMsg:
		if msg.err == nil {
			m.models = msg.models
		}
		return m, nil
	case threadMsg:
		if m.busy != pageOpening {
			return m, nil // never over an answer being written
		}
		m.busy = pageIdle
		return m, m.opened(msg)
	case newChatMsg:
		if m.busy != pageNewChat {
			return m, nil
		}
		m.busy = pageIdle
		note := m.talkAfterNew
		m.talkAfterNew = ""
		if msg.err != nil {
			return m, m.fail(msg.err)
		}
		m.thread, m.temporary, m.msgSel, m.scroll, m.follow = Thread{}, msg.temporary, -1, 0, true
		m.setSources(nil)
		if note != "" {
			return m, tea.Batch(m.sayFor(note, false, 2*statusFor), m.startTalk())
		}
		m.focusComposer()
		if msg.temporary {
			return m, m.say("New temporary chat: it is not saved in your history", false)
		}
		return m, m.say("New chat", false)
	case sentMsg:
		if !m.streaming() {
			return m, nil
		}
		if msg.err != nil {
			m.unsend()
			return m, m.fail(msg.err)
		}
		m.events = msg.ch
		return m, waitEvent(msg.ch)
	case eventMsg:
		return m, m.event(msg)
	case renderTickMsg:
		m.ticking = false
		if m.dirty {
			m.showAnswer()
		}
		return m, nil
	case statusMsg:
		return m, m.say(msg.text, msg.bad)
	case statusClearMsg:
		if msg.seq == m.statusSeq {
			m.status, m.bad = "", false
		}
		return m, nil
	case modelSetMsg:
		m.model = msg.slug
		return m, m.say("Model: "+msg.slug, false)
	case speechMsg:
		return m, m.speechUpdate(msg)
	case controlMsg:
		msg.reply <- m.control(msg.cmd)
		cmd := m.controlCmd
		m.controlCmd = nil
		return m, cmd
	case speechTickMsg:
		return m, m.speechTicked(msg)
	case renamedMsg:
		return m, m.renamed(msg)
	case deletedMsg:
		return m, m.deleted(msg)
	case shareMsg:
		return m, m.shared(msg)
	case unshareMsg:
		return m, m.unshared(msg)
	case dictateStartedMsg:
		return m, m.dictateStarted(msg)
	case dictatedMsg:
		return m, m.dictated(msg)
	case voiceStartedMsg:
		return m, m.voiceStarted(msg)
	case voiceEventMsg:
		return m, m.voiceEvent(msg)
	case voiceMutedMsg:
		return m, m.voiceMuted(msg)
	case voiceEndMsg:
		return m, m.voiceEndAnswered(msg)
	case voiceTickMsg:
		return m, m.voiceTick(msg)
	}
	if cmd, ok := m.sectionMsg(msg); ok {
		return m, cmd
	}
	return m, nil
}

// listFailed keeps the list as it is (never cleared on an error), says
// why once in plain words and wishes the same page again after a growing
// wait (listBackoff); further failures are quiet.
func (m *window) listFailed(msg convsMsg) tea.Cmd {
	wait := listBackoff[min(m.listFails, len(listBackoff)-1)]
	m.listFails++
	m.listUntil = m.now().Add(wait)
	if msg.offset == 0 {
		m.wantTop = true
	} else {
		m.wantMore = true
	}
	var say tea.Cmd
	if m.listFails == 1 {
		text := fmt.Sprintf("Could not load the conversations: %s Trying again in %d s", plainError(msg.err), int(wait.Seconds()))
		if errors.Is(msg.err, ErrRateLimited) {
			text = "ChatGPT is limiting requests: the list will refresh in a minute"
		}
		say = m.sayFor(text, true, 2*statusFor)
	}
	return tea.Batch(say, m.pumpList())
}

// touched brings a conversation that was just written to (an answer, a
// voice session) to the top of the list with the time now, without asking
// ChatGPT for the list: a new one is put in. Without a title yet it shows
// "New chat", and its title is fetched once a moment later unless the
// answer stream brings it first.
func (m *window) touched(id, title string) tea.Cmd {
	if id == "" {
		return nil
	}
	title = strings.TrimSpace(title)
	m.keepSelection(func() {
		c := Conversation{ID: id}
		for i, x := range m.convs {
			if x.ID == id {
				c = x
				m.convs = append(m.convs[:i:i], m.convs[i+1:]...)
				break
			}
		}
		c.Updated = m.now()
		if title != "" {
			c.Title = title
		}
		m.convs = append([]Conversation{c}, m.convs...)
		m.sortConvs()
	})
	m.saveCache()
	return m.needTitle(id)
}

// needTitle books one title fetch for a conversation still without one.
func (m *window) needTitle(id string) tea.Cmd {
	if m.titleAsked[id] || m.convTitle(id) != "" {
		return nil
	}
	m.titleAsked[id] = true
	return tea.Tick(titleAfter, func(time.Time) tea.Msg { return titleCheckMsg{id} })
}

func (m *window) convTitle(id string) string {
	for _, c := range m.convs {
		if c.ID == id {
			return strings.TrimSpace(c.Title)
		}
	}
	return ""
}

// fetchTitle reads that one conversation (not the list) for its title.
func (m *window) fetchTitle(id string) tea.Cmd {
	if m.convTitle(id) != "" {
		return nil
	}
	b := m.b
	return func() tea.Msg {
		title, err := b.Title(id)
		return titleMsg{id, title, err}
	}
}

// gotTitle names the conversation in the list and, when open, the chat.
func (m *window) gotTitle(msg titleMsg) tea.Cmd {
	title := strings.TrimSpace(msg.title)
	if msg.err != nil || title == "" {
		if msg.err != nil && m.opts.Log != nil {
			m.opts.Log("no title for a new chat: %v", msg.err)
		}
		return nil
	}
	m.setTitle(msg.id, title)
	return nil
}

func (m *window) setTitle(id, title string) {
	changed := false
	for i := range m.convs {
		if m.convs[i].ID == id && m.convs[i].Title != title {
			m.convs[i].Title, changed = title, true
		}
	}
	if m.thread.ID == id && strings.TrimSpace(m.thread.Title) == "" {
		m.thread.Title = title
	}
	if changed {
		m.saveCache()
	}
}

// titleFromList names the open chat from the list when its fetch had no
// title yet.
func (m *window) titleFromList() {
	if m.thread.ID == "" || strings.TrimSpace(m.thread.Title) != "" {
		return
	}
	for _, c := range m.convs {
		if c.ID == m.thread.ID {
			m.thread.Title = c.Title
			return
		}
	}
}

// mergeConvs takes a page of conversations: the first page replaces what
// was loaded, later ones add to it. Pinned ones go first.
func (m *window) mergeConvs(offset int, items []Conversation) {
	m.keepSelection(func() { m.merge(offset, items) })
}

// keepSelection runs change and keeps the same conversation selected.
func (m *window) keepSelection(change func()) {
	var keepID string
	if v := m.visible(); m.listSel < len(v) {
		keepID = m.convs[v[m.listSel]].ID
	}
	change()
	if keepID != "" {
		for i, idx := range m.visible() {
			if m.convs[idx].ID == keepID {
				m.listSel = i
			}
		}
	}
}

func (m *window) merge(offset int, items []Conversation) {
	if offset == 0 {
		m.convs = listcache.Merge(m.convs, items,
			func(c Conversation) string { return c.ID },
			func(c Conversation) time.Time { return c.Updated },
			len(items) >= pageSize)
	} else {
		seen := map[string]bool{}
		for _, c := range m.convs {
			seen[c.ID] = true
		}
		for _, c := range items {
			if !seen[c.ID] {
				m.convs = append(m.convs, c)
			}
		}
	}
	m.sortConvs()
}

// visible are the indexes of the conversations the filter lets through.
func (m *window) visible() []int {
	var out []int
	q := fold(m.filter)
	for i, c := range m.convs {
		if c.Archived {
			continue
		}
		if q == "" || strings.Contains(fold(c.Title), q) {
			out = append(out, i)
		}
	}
	return out
}

// fold makes a title comparable: lower case, and the Arabic forms of
// Persian letters as the Persian ones.
func fold(s string) string {
	return strings.NewReplacer("ي", "ی", "ك", "ک", "ى", "ی", "ة", "ه", "‌", " ").Replace(strings.ToLower(strings.TrimSpace(s)))
}

// --- sending and streaming -----------------------------------------------------------

func waitEvent(ch <-chan Event) tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-ch
		return eventMsg{ev: ev, ok: ok}
	}
}

func (m *window) send() tea.Cmd {
	text := strings.TrimSpace(m.ta.Value())
	if text == "" && len(m.att.pending) == 0 {
		return nil
	}
	if why := m.pageBusy(); why != "" {
		return m.say(why, true)
	}
	if m.tool == "research" && !m.sureResearch {
		m.ask = &confirm{
			text: "Start deep research? It runs for a long time and Free allows only a few a month. y/n",
			no:   "Not sent",
			yes: func() tea.Cmd {
				m.sureResearch = true
				defer func() { m.sureResearch = false }()
				return m.send()
			},
		}
		return nil
	}
	m.draft, m.sentAt = m.ta.Value(), len(m.thread.Messages)
	tool := m.tool
	m.sentTool, m.tool = tool, ""
	m.ta.Reset()
	files, shown := m.takeForSend()
	now := time.Now()
	m.thread.Messages = append(m.thread.Messages,
		Message{Role: "user", Text: text, Created: now, Attachments: shown},
		Message{Role: "assistant", Created: now})
	m.msgSel = len(m.thread.Messages) - 1
	m.busy, m.answer, m.dirty, m.follow = pageStreaming, "", false, true
	m.ta.Blur()
	b := m.b
	return func() tea.Msg {
		if t, ok := b.(Tooler); ok {
			if err := t.SetTool(tool); err != nil {
				return sentMsg{err: err}
			}
		}
		ch, err := b.Send(text, files)
		return sentMsg{ch: ch, err: err}
	}
}

// unsend takes back a message Send refused: it leaves the thread and its
// text goes back into the composer.
func (m *window) unsend() {
	if m.sentAt <= len(m.thread.Messages) {
		m.thread.Messages = m.thread.Messages[:m.sentAt]
	}
	m.msgSel = len(m.thread.Messages) - 1
	m.busy, m.events, m.dirty = pageIdle, nil, false
	m.ta.SetValue(m.draft)
	m.draft, m.tool, m.sentTool = "", m.sentTool, ""
	m.restoreSend()
	m.focusComposer()
}

// event takes one Event of the answer being streamed.
func (m *window) event(msg eventMsg) tea.Cmd {
	if !m.streaming() {
		return nil
	}
	if !msg.ok {
		m.finishAnswer()
		return nil
	}
	ev := msg.ev
	if ev.ConversationID != "" && m.thread.ID == "" {
		m.thread.ID = ev.ConversationID
	}
	if p := m.placeholder(); ev.MessageID != "" && p != nil {
		p.ID = ev.MessageID
	}
	if p := m.placeholder(); p != nil && ev.Images != nil {
		p.Images = ev.Images
	}
	switch ev.Kind {
	case "error":
		if ev.Text != "" {
			m.answer = ev.Text
		}
		m.finishAnswer()
		if ev.Err == nil {
			ev.Err = errors.New("the answer stopped with an error")
		}
		return m.fail(ev.Err)
	case "done":
		if ev.Text != "" {
			m.answer = ev.Text
		}
		m.finishAnswer()
		if m.temporary {
			return nil
		}
		if ev.Title != "" {
			m.thread.Title = ev.Title
		}
		return m.touched(m.thread.ID, firstOf(ev.Title, m.thread.Title))
	}
	if ev.Text != m.answer {
		m.answer, m.dirty = ev.Text, true
	}
	cmds := []tea.Cmd{waitEvent(m.events)}
	if m.dirty && !m.ticking {
		m.ticking = true
		cmds = append(cmds, tea.Tick(renderEvery, func(time.Time) tea.Msg { return renderTickMsg{} }))
	}
	return tea.Batch(cmds...)
}

func (m *window) streaming() bool { return m.busy == pageStreaming }

// pageBusy says why the page cannot take another request now, or "".
func (m *window) pageBusy() string {
	switch m.busy {
	case pageOpening:
		return "Wait: a conversation is opening"
	case pageNewChat:
		return "Wait: a new chat is opening"
	case pageStreaming:
		return "Wait for the answer, or press s to stop it"
	case pageDictating:
		return "Wait: dictation is on; d stops it"
	case pageVoice:
		return "Voice mode is on; v ends it"
	}
	return ""
}

// placeholder is the answer being written: the last message while it is
// the assistant's during a stream, else nil.
func (m *window) placeholder() *Message {
	n := len(m.thread.Messages)
	if !m.streaming() || n != m.sentAt+2 || m.thread.Messages[n-1].Role != "assistant" {
		return nil
	}
	return &m.thread.Messages[n-1]
}

// showAnswer puts the answer so far in the thread (at most every
// renderEvery, so a fast stream stays smooth).
func (m *window) showAnswer() {
	if p := m.placeholder(); p != nil {
		p.Text = m.answer
	}
	m.dirty = false
}

// finishAnswer ends the stream with what arrived; an empty answer leaves.
func (m *window) finishAnswer() {
	if !m.streaming() {
		return
	}
	m.showAnswer()
	if p := m.placeholder(); p != nil && strings.TrimSpace(p.Text) == "" && len(p.Images) == 0 {
		m.thread.Messages = m.thread.Messages[:len(m.thread.Messages)-1]
		m.msgSel = len(m.thread.Messages) - 1
	}
	m.busy, m.events, m.dirty = pageIdle, nil, false
	m.sendDone()
	m.wantSrc = true
	if m.focus == paneComposer {
		m.ta.Focus()
	}
}

func (m *window) stop() tea.Cmd {
	if !m.streaming() {
		return m.say("Nothing is being written", false)
	}
	b := m.b
	return func() tea.Msg {
		if err := b.Stop(); err != nil {
			return statusMsg{plainError(err), true}
		}
		return statusMsg{"Stopped", false}
	}
}

// --- focus ---------------------------------------------------------------------------

func (m *window) focusComposer() {
	m.focus = paneComposer
	if !m.streaming() {
		m.ta.Focus()
	}
}

func (m *window) leaveComposer(to pane) {
	m.ta.Blur()
	m.focus = to
}

// --- copying -------------------------------------------------------------------------

// selected is the selected message, or the last answer.
func (m *window) selected() (Message, bool) {
	if m.msgSel >= 0 && m.msgSel < len(m.thread.Messages) {
		return m.thread.Messages[m.msgSel], true
	}
	for i := len(m.thread.Messages) - 1; i >= 0; i-- {
		if m.thread.Messages[i].Role == "assistant" {
			return m.thread.Messages[i], true
		}
	}
	return Message{}, false
}

func (m *window) copyAnswer() tea.Cmd {
	msg, ok := m.selected()
	if !ok || strings.TrimSpace(msg.Text) == "" {
		return m.say("Nothing to copy: choose a message first", true)
	}
	if err := m.copyText(cleanMarkup(m.display(msg.Text))); err != nil {
		return m.fail(err)
	}
	if msg.Role == "user" {
		return m.say("Copied your message", false)
	}
	return m.say("Copied answer", false)
}

// copyBlock copies block n (from 1) of the selected message; 0 is its
// last. form asks for another shape of the same block: a table as "tsv".
func (m *window) copyBlock(n int, form string) tea.Cmd {
	msg, ok := m.selected()
	if !ok {
		return m.say("Nothing to copy: choose a message first", true)
	}
	blocks := copyableBlocks(m.display(msg.Text))
	if len(blocks) == 0 {
		return m.say("This message has nothing to copy", true)
	}
	if n == 0 {
		n = len(blocks)
	}
	if n < 1 || n > len(blocks) {
		return m.say(fmt.Sprintf("There is no block %d; this message has %s", n, plural(len(blocks), "block")), true)
	}
	b := blocks[n-1]
	text, err := b.payload(form)
	if err != nil {
		return m.say(plainError(err), true)
	}
	if err := m.copyText(text); err != nil {
		return m.fail(err)
	}
	what := b.label()
	if b.kind != blkCode {
		what = b.kindName()
	}
	if form != "" {
		what += " as " + form
	}
	return tea.Batch(m.say(fmt.Sprintf("Copied block %d, the %s", n, what), false), m.flashCopied(n))
}

// copyLastCode copies the last code block of the selected message, which
// is what Y does.
func (m *window) copyLastCode() tea.Cmd {
	msg, ok := m.selected()
	if !ok {
		return m.say("Nothing to copy: choose a message first", true)
	}
	last := 0
	for _, b := range copyableBlocks(m.display(msg.Text)) {
		if b.kind == blkCode {
			last = b.n
		}
	}
	if last == 0 {
		return m.say("This message has no code blocks", true)
	}
	return m.copyBlock(last, "")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// --- opening -------------------------------------------------------------------------

func (m *window) open(id string) tea.Cmd {
	if why := m.pageBusy(); why != "" {
		return m.say(why, true)
	}
	m.busy = pageOpening
	b := m.b
	return func() tea.Msg {
		t, err := b.Open(id)
		return threadMsg{id, t, err}
	}
}

// opened shows a conversation Open fetched. After voice mode the page may
// still be changing its address (or busy a moment): that open is tried
// once more, and the chat goes to the top of the list (no list request).
func (m *window) opened(msg threadMsg) tea.Cmd {
	after := msg.id != "" && msg.id == m.reopen
	if msg.err != nil {
		if after && m.reopenTry && (errors.Is(msg.err, ErrPageChanged) || errors.Is(msg.err, ErrBusy)) {
			m.reopenTry = false
			id := msg.id
			return tea.Tick(reopenAfter, func(time.Time) tea.Msg { return reopenMsg{id} })
		}
		if after {
			m.reopen = ""
		}
		return m.fail(msg.err)
	}
	m.thread, m.temporary = msg.t, false
	m.setSources(msg.t.Sources)
	m.msgSel = len(m.thread.Messages) - 1
	m.follow, m.scroll = true, 0
	if !after {
		// a narrow window shows one pane: the opened chat, not the list (h goes back)
		if m.narrow() && m.focus == paneList {
			m.focus = paneChat
		}
		m.titleFromList()
		return nil
	}
	m.reopen = ""
	m.titleFromList()
	return m.touched(msg.id, m.thread.Title)
}

func (m *window) newChat(temporary bool) tea.Cmd {
	if why := m.pageBusy(); why != "" {
		return m.say(why, true)
	}
	m.busy = pageNewChat
	b := m.b
	return func() tea.Msg {
		return newChatMsg{temporary, b.New(temporary)}
	}
}

func (m *window) setModel(slug string) tea.Cmd {
	if slug == "" {
		if len(m.models) == 0 {
			return m.say("No models are known yet", true)
		}
		var names []string
		for _, md := range m.models {
			names = append(names, md.Slug)
		}
		return m.say("Models: "+strings.Join(names, ", "), false)
	}
	if len(m.models) > 0 {
		found := false
		for _, md := range m.models {
			if md.Slug == slug {
				found = true
			}
		}
		if !found {
			return m.say(fmt.Sprintf("There is no model %q; :model and tab lists them", slug), true)
		}
	}
	setter, ok := m.b.(ModelSetter)
	if !ok {
		return m.say("Choosing the model is not possible yet", true)
	}
	return func() tea.Msg {
		if err := setter.SetModel(slug); err != nil {
			return statusMsg{plainError(err), true}
		}
		return modelSetMsg{slug}
	}
}

type modelSetMsg struct{ slug string }
