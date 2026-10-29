package ui

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/gpttui/control"
	tk "gitlab.com/koushamad/tuikit/ui"
)

const cannedAnswer = "Here is a poem.\n\n```go\nfmt.Println(\"one\")\n```\n\nAnd more:\n\n```sh\necho two\n```\n\nDone."

// fakeBackend streams a canned answer and records what it was asked.
type fakeBackend struct {
	mu       sync.Mutex
	convs    []Conversation
	calls    []string
	stopped  int
	model    string
	answer   string
	speakErr error
	sendErr  error
	sendConv string            // the conversation Send answers in ("" is c-new)
	title    string            // the title the answer stream brings
	titles   map[string]string // what Title fetches
	files    [][]string        // the files of each Send
}

func (f *fakeBackend) log(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
}

func (f *fakeBackend) Conversations(offset, limit int) ([]Conversation, error) {
	f.log(fmt.Sprintf("conversations %d %d", offset, limit))
	end := min(len(f.convs), offset+limit)
	if offset > end {
		return nil, nil
	}
	return append([]Conversation{}, f.convs[offset:end]...), nil
}

func (f *fakeBackend) Open(id string) (Thread, error) {
	f.log("open " + id)
	return Thread{ID: id, Title: "Opened", Model: "gpt-6", Messages: []Message{
		{ID: "u1", Role: "user", Text: "hello"},
		{ID: "a1", Role: "assistant", Text: cannedAnswer},
	}}, nil
}

func (f *fakeBackend) Title(id string) (string, error) {
	f.log("title " + id)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.titles[id], nil
}

func (f *fakeBackend) New(temporary bool) error {
	f.log(fmt.Sprintf("new %v", temporary))
	return nil
}

func (f *fakeBackend) Send(text string, files []string) (<-chan Event, error) {
	f.log("send " + text)
	f.mu.Lock()
	f.files = append(f.files, files)
	f.mu.Unlock()
	if f.sendErr != nil {
		return nil, f.sendErr
	}
	answer := firstOf(f.answer, cannedAnswer)
	conv, title := firstOf(f.sendConv, "c-new"), f.title
	ch := make(chan Event, 8)
	go func() {
		defer close(ch)
		ch <- Event{Kind: "start", ConversationID: conv, MessageID: "m-new"}
		ch <- Event{Kind: "delta", ConversationID: conv, MessageID: "m-new", Text: answer[:10]}
		ch <- Event{Kind: "delta", ConversationID: conv, MessageID: "m-new", Text: answer[:30]}
		ch <- Event{Kind: "done", ConversationID: conv, MessageID: "m-new", Text: answer, Title: title}
	}()
	return ch, nil
}

func (f *fakeBackend) Stop() error {
	f.mu.Lock()
	f.stopped++
	f.mu.Unlock()
	return nil
}

func (f *fakeBackend) Models() ([]Model, error) {
	return []Model{{Slug: "gpt-5", Title: "GPT-5"}, {Slug: "gpt-5-thinking", Title: "Thinking"}}, nil
}

func (f *fakeBackend) Speak(cid, mid, voice string) ([]byte, error) {
	f.log(fmt.Sprintf("speak %s %s %s", cid, mid, voice))
	if f.speakErr != nil {
		return nil, f.speakErr
	}
	return []byte("aac"), nil
}

func (f *fakeBackend) SignedIn() (bool, string, error) { return true, "me@example.com", nil }

func (f *fakeBackend) SetModel(slug string) error {
	f.model = slug
	return nil
}

func (f *fakeBackend) has(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

// fakeSystem records what would be started; nothing real runs.
type fakeSystem struct {
	mu      sync.Mutex
	have    map[string]bool
	started [][]string
	removed []string
	procs   []*fakeProc
}

type fakeProc struct {
	done    chan struct{}
	once    sync.Once
	killed  bool
	paused  bool
	waitErr error
}

func (p *fakeProc) Pause() error  { p.paused = true; return nil }
func (p *fakeProc) Resume() error { p.paused = false; return nil }

func (p *fakeProc) Wait() error { <-p.done; return p.waitErr }
func (p *fakeProc) Kill() error {
	p.killed = true
	p.once.Do(func() { close(p.done) })
	return nil
}

func (s *fakeSystem) LookPath(name string) (string, error) {
	if s.have[name] {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (s *fakeSystem) Start(name string, args ...string) (process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.started = append(s.started, append([]string{name}, args...))
	p := &fakeProc{done: make(chan struct{})}
	s.procs = append(s.procs, p)
	return p, nil
}

func (s *fakeSystem) TempFile([]byte) (string, error) { return "/tmp/fake.aac", nil }
func (s *fakeSystem) Remove(path string) {
	s.mu.Lock()
	s.removed = append(s.removed, path)
	s.mu.Unlock()
}

func newTest(t *testing.T, b Backend) (*window, *fakeSystem, *[]string) {
	t.Helper()
	return newTestWith(t, b, Options{})
}

func newTestWith(t *testing.T, b Backend, opts Options) (*window, *fakeSystem, *[]string) {
	t.Helper()
	m := newWindow(b, opts, palette{Theme: tk.Theme{Dark: true}}, tk.ColorsOff)
	m.frameEvery = time.Hour // drive leaves the animation out
	sys := &fakeSystem{have: map[string]bool{}}
	m.sys = sys
	copied := &[]string{}
	m.copyText = func(s string) error { *copied = append(*copied, s); return nil }
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	drive(m, m.Init())
	return m, sys, copied
}

// drive runs cmd and feeds what it returns back into the window, as the
// program would. Timers longer than a moment (the status line's) are
// left out.
func drive(m *window, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	got := make(chan tea.Msg, 1)
	go func() { got <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-got:
	case <-time.After(300 * time.Millisecond):
		return
	}
	switch msg := msg.(type) {
	case nil:
	case tea.BatchMsg:
		for _, c := range msg {
			drive(m, c)
		}
	default:
		if fmt.Sprintf("%T", msg) == "tea.QuitMsg" {
			return
		}
		_, next := m.Update(msg)
		drive(m, next)
	}
}

// TestSidebarFitsTheTitles: the list was a quarter of the window capped at
// 42 cells, so it cut the title of most chats even on a wide screen with
// room to spare.
func TestSidebarFitsTheTitles(t *testing.T) {
	title := "Scrolling in the terminal keeps jumping"
	b := &fakeBackend{convs: []Conversation{{ID: "c0", Title: title, Updated: time.Now()}}}
	m, _, _ := newTest(t, b)
	for _, w := range []int{100, 160, 220} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		if lw := m.listW(); lw < 34 || lw > m.w/2 {
			t.Fatalf("window %d: list %d cells", w, lw)
		}
		v := stripANSI(m.View())
		if w >= 160 && !strings.Contains(v, title) {
			t.Fatalf("window %d (list %d): the title is cut\n%s", w, m.listW(), v)
		}
	}
}

func keys(m *window, s ...string) {
	for _, k := range s {
		drive(m, m.key(keyMsg(k)))
	}
}

func keyMsg(k string) tea.KeyMsg {
	switch k {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "alt+enter":
		return tea.KeyMsg{Type: tea.KeyEnter, Alt: true}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "backspace":
		return tea.KeyMsg{Type: tea.KeyBackspace}
	case "ctrl+c":
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	case " ":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
}

// later moves the window's clock on by d.
func later(m *window, d time.Duration) {
	at := m.now().Add(d)
	m.now = func() time.Time { return at }
}

// slot fires the list gate's booked tick.
func slot(m *window) {
	gen := m.listGen
	drive(m, func() tea.Msg { return listSlotMsg{gen} })
}

func typeText(m *window, s string) {
	for _, r := range s {
		keys(m, string(r))
	}
}

func sampleConvs(n int) []Conversation {
	var out []Conversation
	now := time.Now()
	for i := 0; i < n; i++ {
		out = append(out, Conversation{ID: fmt.Sprintf("c%d", i), Title: fmt.Sprintf("Chat %d", i), Updated: now.Add(-time.Duration(i) * time.Hour)})
	}
	return out
}

func TestSendStreamDone(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(3)}
	m, _, _ := newTest(t, b)
	keys(m, "n")
	if m.focus != paneComposer {
		t.Fatalf("n should go to the composer, focus %v", m.focus)
	}
	typeText(m, "write")
	keys(m, "alt+enter")
	typeText(m, "a poem")
	if got := m.ta.Value(); got != "write\na poem" {
		t.Fatalf("composer = %q", got)
	}
	keys(m, "enter")
	if m.streaming() {
		t.Fatal("still streaming after done")
	}
	if !b.has("send write\na poem") {
		t.Fatalf("send not called: %v", b.calls)
	}
	if n := len(m.thread.Messages); n != 2 {
		t.Fatalf("%d messages, want 2", n)
	}
	last := m.thread.Messages[1]
	if last.Role != "assistant" || last.Text != cannedAnswer || last.ID != "m-new" {
		t.Fatalf("answer = %+v", last)
	}
	if m.thread.ID != "c-new" {
		t.Fatalf("thread id = %q", m.thread.ID)
	}
	if m.ta.Value() != "" {
		t.Fatal("composer not cleared")
	}
	// the new chat shows at the top without a list request
	n := 0
	for _, c := range b.calls {
		if strings.HasPrefix(c, "conversations") {
			n++
		}
	}
	if n != 1 || len(m.convs) == 0 || m.convs[0].ID != "c-new" {
		t.Fatalf("list after the answer: %v", b.calls)
	}
	view := m.View()
	for _, want := range []string{"You", "write", "ChatGPT", "Here is a poem", " 1 ", " 2 ", "me@example.com"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q", want)
		}
	}
}

func TestStreamingThrottlesAndStops(t *testing.T) {
	b := &fakeBackend{}
	m, _, _ := newTest(t, b)
	m.thread.Messages = []Message{{Role: "user", Text: "q"}, {Role: "assistant"}}
	m.busy = pageStreaming
	ch := make(chan Event, 4)
	m.events = ch
	m.Update(eventMsg{ev: Event{Kind: "delta", Text: "par"}, ok: true})
	if m.placeholder().Text != "" || !m.dirty || !m.ticking {
		t.Fatal("a delta should wait for the render tick")
	}
	m.Update(eventMsg{ev: Event{Kind: "delta", Text: "partial"}, ok: true})
	m.Update(renderTickMsg{})
	if m.placeholder().Text != "partial" {
		t.Fatalf("after tick: %q", m.placeholder().Text)
	}
	m.focus = paneComposer
	keys(m, "s")
	if b.stopped != 1 {
		t.Fatalf("s in the composer while streaming should stop, stopped=%d", b.stopped)
	}
	keys(m, "ctrl+c")
	if b.stopped != 2 {
		t.Fatalf("ctrl+c in the composer while streaming should stop, stopped=%d", b.stopped)
	}
	close(ch)
	m.Update(eventMsg{ok: false})
	if m.streaming() || m.thread.Messages[1].Text != "partial" {
		t.Fatal("a closed stream should end with what arrived")
	}
}

func TestStreamErrorShowsPlainWords(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	m.thread.Messages = []Message{{Role: "user", Text: "q"}, {Role: "assistant"}}
	m.busy = pageStreaming
	m.Update(eventMsg{ev: Event{Kind: "error", Err: errors.New("the network went away")}, ok: true})
	if m.streaming() || !m.bad || m.status != "The network went away." {
		t.Fatalf("status %q bad %v", m.status, m.bad)
	}
	if len(m.thread.Messages) != 1 {
		t.Fatal("an empty answer should not stay")
	}
}

// codeNum is the copy number of the nth code block (from 1) of an answer,
// under the numbering that runs over every block of it.
func codeNum(text string, nth int) int {
	k := 0
	for _, b := range copyableBlocks(text) {
		if b.kind != blkCode {
			continue
		}
		if k++; k == nth {
			return b.n
		}
	}
	return 0
}

func TestCopy(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, _, copied := newTest(t, b)
	keys(m, "enter") // open the first conversation
	if m.thread.ID != "c0" {
		t.Fatalf("not opened: %+v", m.thread)
	}
	// the numbers cover every block of the answer, not only its code
	keys(m, "l", strconv.Itoa(codeNum(cannedAnswer, 2)), "y")
	keys(m, "Y")
	keys(m, strconv.Itoa(codeNum(cannedAnswer, 1)), "y")
	keys(m, "1", "y") // block 1 is the first paragraph
	keys(m, "y")
	want := []string{"echo two", "echo two", "fmt.Println(\"one\")", "Here is a poem.", cannedAnswer}
	if !reflect.DeepEqual(*copied, want) {
		t.Fatalf("copied %q", *copied)
	}
	if m.status != "Copied answer" {
		t.Fatalf("status %q", m.status)
	}
	keys(m, "9", "y")
	if !m.bad || !strings.Contains(m.status, "no block 9") {
		t.Fatalf("status %q", m.status)
	}
	drive(m, m.execute("copy "+strconv.Itoa(codeNum(cannedAnswer, 2))))
	if (*copied)[len(*copied)-1] != "echo two" || !strings.Contains(m.status, "Copied block") {
		t.Fatalf(":copy N -> %q %q", (*copied)[len(*copied)-1], m.status)
	}
	// a kind instead of a number: the first block of that kind, or the Nth
	drive(m, m.execute("copy code"))
	if (*copied)[len(*copied)-1] != "fmt.Println(\"one\")" {
		t.Fatalf(":copy code -> %q", (*copied)[len(*copied)-1])
	}
	drive(m, m.execute("copy code 2"))
	if (*copied)[len(*copied)-1] != "echo two" {
		t.Fatalf(":copy code 2 -> %q", (*copied)[len(*copied)-1])
	}
	drive(m, m.execute("copy text"))
	if (*copied)[len(*copied)-1] != "Here is a poem." {
		t.Fatalf(":copy text -> %q", (*copied)[len(*copied)-1])
	}
	drive(m, m.execute("copy table"))
	if !m.bad || !strings.Contains(m.status, "no table") {
		t.Fatalf(":copy table in an answer without one: %q", m.status)
	}
	keys(m, "k", "y")
	if (*copied)[len(*copied)-1] != "hello" {
		t.Fatal("y on your own message copies it")
	}
}

func TestCodeBlocks(t *testing.T) {
	md := "intro\n\n```python\nprint(1)\n\n```\n\n1. step\n\n   ~~~\n   indented\n     more\n   ~~~\n\n````md\n```inner```\n````\n\n```js\nstill streaming"
	got := codeBlocks(md)
	want := []codeBlock{
		{Lang: "python", Body: "print(1)\n"},
		{Lang: "", Body: "indented\n  more"},
		{Lang: "md", Body: "```inner```"},
		{Lang: "js", Body: "still streaming"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
	marked := markCode(md)
	for n := 1; n <= 4; n++ {
		if !strings.Contains(marked, fmt.Sprintf("%s%d\n", codeMarkPrefix, n)) || !strings.Contains(marked, fmt.Sprintf("%s%d\n", codeEndPrefix, n)) {
			t.Fatalf("marker %d missing:\n%s", n, marked)
		}
	}
	if len(codeBlocks(marked)) != 4 {
		t.Fatal("markers must not change the blocks")
	}
}

func TestRenderedBlocksAreNumbered(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	m.thread = Thread{ID: "c", Messages: []Message{{ID: "a", Role: "assistant", Text: cannedAnswer}}}
	var nums []int
	for _, l := range m.layout(80) {
		if l.kind == lineCodeTop {
			nums = append(nums, l.block)
		}
		if strings.Contains(stripANSI(l.text), codeMarkPrefix) || strings.Contains(stripANSI(l.text), codeEndPrefix) {
			t.Fatal("a marker leaked into the view")
		}
	}
	// the numbers run over every block of the answer, not only the code
	var want []int
	for _, b := range copyableBlocks(cannedAnswer) {
		if b.kind == blkCode {
			want = append(want, b.n)
		}
	}
	if !reflect.DeepEqual(nums, want) {
		t.Fatalf("labels %v, want %v", nums, want)
	}
}

func TestPlainText(t *testing.T) {
	got := plainText("# Title\n\nSome **bold** and `code` and [a link](http://x).\n\n```go\nx := 1\n```\n\n- item one\n- item two")
	want := "Title\n\nSome bold and code and a link.\n\nitem one\nitem two"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestFilterAndPersianTitles(t *testing.T) {
	convs := []Conversation{
		{ID: "a", Title: "Go generics"},
		{ID: "b", Title: "سلام دنیا"},
		{ID: "c", Title: "Pinned one", Pinned: true},
		{ID: "d", Title: "علي و كتاب"}, // Arabic forms of ی and ک
	}
	b := &fakeBackend{convs: convs}
	m, _, _ := newTest(t, b)
	if m.convs[0].ID != "c" {
		t.Fatalf("pinned should be first: %v", m.convs)
	}
	keys(m, "/")
	typeText(m, "سلام")
	if v := m.visible(); len(v) != 1 || m.convs[v[0]].ID != "b" {
		t.Fatalf("filter: %v", v)
	}
	keys(m, "ctrl+c")
	keys(m, "/")
	typeText(m, "علی و کتاب")
	if v := m.visible(); len(v) != 1 || m.convs[v[0]].ID != "d" {
		t.Fatalf("Persian letters should match the Arabic forms: %v", v)
	}
	keys(m, "esc")
	if m.filter != "" || len(m.visible()) != 4 {
		t.Fatal("esc clears the filter")
	}
	keys(m, "/")
	typeText(m, "GO")
	keys(m, "enter")
	if m.thread.ID != "a" {
		t.Fatalf("enter in the filter opens the match, got %q", m.thread.ID)
	}
	keys(m, "esc")
	view := m.View()
	if !strings.Contains(view, tk.Visual("سلام دنیا")) {
		t.Fatal("a Persian title should be drawn shaped and in visual order")
	}
}

func TestLoadMoreAtTheEnd(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(60)}
	m, _, _ := newTest(t, b)
	if len(m.convs) != 28 {
		t.Fatalf("first page %d", len(m.convs))
	}
	// the next page waits for the gate's next slot
	keys(m, "G")
	if len(m.convs) != 28 || b.has("conversations 28 28") || !m.listSlot {
		t.Fatalf("more went past the gate: %d %v", len(m.convs), b.calls)
	}
	later(m, 61*time.Second)
	slot(m)
	if len(m.convs) != 56 || !b.has("conversations 28 28") {
		t.Fatalf("more not loaded: %d %v", len(m.convs), b.calls)
	}
	keys(m, "G")
	later(m, 61*time.Second)
	slot(m)
	if len(m.convs) != 60 {
		t.Fatalf("all: %d", len(m.convs))
	}
	keys(m, "g", "g")
	if m.listSel != 0 {
		t.Fatal("gg goes to the top")
	}
}

func TestHelpToggle(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	keys(m, "?")
	if m.popup != popHelp {
		t.Fatal("? opens the help")
	}
	view := m.View()
	for _, want := range []string{"gpttui keys and commands", "Moving"} {
		if !strings.Contains(view, want) {
			t.Errorf("help lacks %q", want)
		}
	}
	keys(m, "?")
	if m.popup != popNone {
		t.Fatal("? closes the help")
	}
	// every command is in the help
	all := fmt.Sprint(helpLines())
	for _, c := range commands {
		if !strings.Contains(all, ":"+c.name) {
			t.Errorf("help lacks :%s", c.name)
		}
	}
	for _, k := range []string{"gg", "Y", "1y", "/", "r", "s", "n", "t", "i", "q"} {
		if !strings.Contains(all, k) {
			t.Errorf("help lacks key %s", k)
		}
	}
}

func TestCommandParsing(t *testing.T) {
	p, err := parseCommand(":open  My long title ")
	if err != nil || p.name != "open" || p.rest != "My long title" {
		t.Fatalf("%+v %v", p, err)
	}
	for in, want := range map[string]string{"q": "quit", "quit": "quit", "mod": "model", "co": "copy", "temp": "temp", "t": "temp", "h": "help"} {
		if got := resolveCommand(in); got != want {
			t.Errorf("%s -> %s, want %s", in, got, want)
		}
	}
	if _, err := parseCommand(`copy "x`); err == nil {
		t.Error("an open quote is an error")
	}
	b := &fakeBackend{convs: []Conversation{{ID: "x1", Title: "Trip to Rome"}}}
	m, _, _ := newTest(t, b)
	drive(m, m.execute("open rome"))
	if m.thread.ID != "x1" {
		t.Fatal(":open finds by part of the title")
	}
	drive(m, m.execute("model gpt-5-thinking"))
	if b.model != "gpt-5-thinking" || m.model != "gpt-5-thinking" {
		t.Fatalf("model %q %q", b.model, m.model)
	}
	drive(m, m.execute("model nope"))
	if !m.bad {
		t.Fatal("an unknown model is refused")
	}
	drive(m, m.execute("voice Cove"))
	if m.voice != "cove" {
		t.Fatal(":voice sets the voice")
	}
	drive(m, m.execute("frobnicate"))
	if !m.bad || !strings.Contains(m.status, "Unknown command") {
		t.Fatalf("status %q", m.status)
	}
	drive(m, m.execute("copy x"))
	if !m.bad {
		t.Fatal(":copy x is refused")
	}
	drive(m, m.execute("temp"))
	if !m.temporary || !b.has("new true") {
		t.Fatal(":temp starts a temporary chat")
	}
}

func TestCmdlineTyping(t *testing.T) {
	b := &fakeBackend{convs: []Conversation{{ID: "x1", Title: "Trip to Rome"}, {ID: "x2", Title: "Taxes"}}}
	m, _, _ := newTest(t, b)
	keys(m, ":")
	typeText(m, "mo")
	if len(m.cmd.Menu) != 1 || m.cmd.Menu[0].Insert != "model" {
		t.Fatalf("menu %v", m.cmd.Menu)
	}
	keys(m, "tab")
	if m.cmd.Text != "model " {
		t.Fatalf("line %q", m.cmd.Text)
	}
	keys(m, "ctrl+c", "ctrl+c")
	if m.popup != popNone {
		t.Fatal("ctrl+c closes the line")
	}
	keys(m, ":")
	typeText(m, "open tax")
	if len(m.cmd.Menu) != 1 || m.cmd.Menu[0].ID != "x2" {
		t.Fatalf("open menu %v", m.cmd.Menu)
	}
	keys(m, "tab", "enter")
	if m.thread.ID != "x2" {
		t.Fatalf("opened %q", m.thread.ID)
	}
	if !strings.Contains(m.View(), "Opened") {
		t.Fatal("title of the open thread")
	}
}

func TestReadAloudChatGPT(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	sys.have["ffplay"], sys.have["paplay"] = true, true
	m.voice = "cove"
	keys(m, "enter", "l")
	keys(m, "r")
	if !b.has("speak c0 a1 cove") {
		t.Fatalf("speak not called: %v", b.calls)
	}
	if len(sys.started) != 1 || sys.started[0][0] != "ffplay" || sys.started[0][len(sys.started[0])-1] != "/tmp/fake.aac" || !contains(sys.started[0], "-nodisp") || !contains(sys.started[0], "-autoexit") {
		t.Fatalf("started %v", sys.started)
	}
	if m.speech.state != speechPlaying || !strings.Contains(m.View(), "♪ reading") {
		t.Fatal("no speaking indicator")
	}
	keys(m, "r")
	// pausing ends the player, never freezes it: a frozen stream stops all
	// sound in PipeWire
	if sys.procs[0].paused || !sys.procs[0].killed || !m.speech.paused || !strings.Contains(m.View(), "paused") {
		t.Fatal("r again pauses")
	}
	keys(m, "r")
	if len(sys.procs) != 2 || sys.procs[1].paused || m.speech.paused || sys.started[1][0] != "ffplay" {
		t.Fatalf("r a third time resumes: %v", sys.started)
	}
	keys(m, "R")
	if !sys.procs[1].killed || m.speech.state != speechIdle {
		t.Fatal("R stops")
	}
	if len(sys.removed) == 0 || sys.removed[0] != "/tmp/fake.aac" {
		t.Fatalf("temp file not removed: %v", sys.removed)
	}
}

func TestReadAloudNoPlayer(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	keys(m, "enter", "l", "r")
	if len(sys.started) != 0 || !m.bad || !strings.Contains(m.status, "No audio player") {
		t.Fatalf("status %q", m.status)
	}
}

func TestReadAloudSusu(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	m.opts.ReadAloud = "susu"
	keys(m, "enter", "l", "r")
	if len(sys.started) != 1 {
		t.Fatalf("started %v", sys.started)
	}
	got := sys.started[0]
	if got[0] != "susu" || got[1] != "say" || strings.Contains(got[2], "```") || !strings.Contains(got[2], "Here is a poem.") {
		t.Fatalf("susu call %q", got)
	}
	if b.has("speak") {
		t.Fatal("susu mode must not fetch ChatGPT's audio")
	}
	sys.procs[0].Kill()
}

func TestMouse(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(5)}
	m, _, _ := newTest(t, b)
	m.View()
	// the conversations start at row 3 (panel top at 1, the search row at 2)
	// and take listCellRows rows each, so the second one is at y=5, and its
	// date row under it at y=6 opens the same chat
	drive(m, m.mouse(tea.MouseMsg{X: 5, Y: 5, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}))
	if m.thread.ID != "c1" {
		t.Fatalf("click opened %q", m.thread.ID)
	}
	drive(m, m.mouse(tea.MouseMsg{X: 5, Y: 3, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}))
	drive(m, m.mouse(tea.MouseMsg{X: 5, Y: 6, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}))
	if m.thread.ID != "c1" {
		t.Fatalf("a click on the date row of a chat opens it: %q", m.thread.ID)
	}
	// a click on the search row starts the search
	drive(m, m.mouse(tea.MouseMsg{X: 5, Y: 2, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}))
	if !m.filtering || m.focus != paneList {
		t.Fatal("a click on the search field starts the search")
	}
	m.filtering = false
	m.View()
	for _, h := range m.hits {
		if h.kind == hitMessage && h.index == 0 {
			drive(m, m.mouse(tea.MouseMsg{X: h.x + 2, Y: h.y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}))
			break
		}
	}
	if m.msgSel != 0 || m.focus != paneChat {
		t.Fatalf("click on a message selects it: sel %d focus %v", m.msgSel, m.focus)
	}
}

func TestViewSizesNeverPanic(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(40)}
	m, _, _ := newTest(t, b)
	keys(m, "enter")
	for _, s := range [][2]int{{10, 5}, {50, 12}, {60, 20}, {89, 30}, {200, 60}} {
		m.Update(tea.WindowSizeMsg{Width: s[0], Height: s[1]})
		for _, f := range []pane{paneList, paneChat, paneComposer} {
			m.focus = f
			_ = m.View()
		}
		m.popup = popHelp
		_ = m.View()
		m.popup = popNone
	}
}

func TestSignedOut(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	m.Update(signedInMsg{ok: false, err: errors.New("Not signed in to ChatGPT. Run: gpttui login")})
	if !strings.Contains(m.status, "gpttui login") || !strings.Contains(m.View(), "not signed in") {
		t.Fatalf("status %q", m.status)
	}
}

func TestPutColours(t *testing.T) {
	cv := tk.NewCanvas(20, 1)
	n := put(cv, 0, 0, 20, "\x1b[1;38;5;196mred\x1b[0m \x1b[38;2;1;2;3mx\x1b[m", tk.Style{})
	if n != 5 || cv.Plain() != "red x"+strings.Repeat(" ", 15) {
		t.Fatalf("n %d plain %q", n, cv.Plain())
	}
	if st := cv.At(0, 0).St; !st.Bold || st.FG != "#FF0000" {
		t.Fatalf("style %+v", st)
	}
	if st := cv.At(4, 0).St; st.FG != "#010203" || st.Bold {
		t.Fatalf("style %+v", st)
	}
	if stripANSI("\x1b]8;;http://x\x1b\\a\x1b]8;;\x1b\\b") != "ab" {
		t.Fatal("OSC links are dropped")
	}
}

func contains(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}
	return false
}

// Keys typed fast arrive as one message with several runes.
func TestFastKeysAreSplit(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, _, copied := newTest(t, b)
	keys(m, "enter", "l")
	drive(m, m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("1y")}))
	if len(*copied) != 1 || (*copied)[0] != "Here is a poem." {
		t.Fatalf("1y as one message copied %q", *copied)
	}
	drive(m, m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("kk")}))
	if m.msgSel != 0 {
		t.Fatalf("kk as one message: sel %d", m.msgSel)
	}
	// after i the rest is text for the composer
	drive(m, m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ihi")}))
	if m.focus != paneComposer || m.ta.Value() != "hi" {
		t.Fatalf("ihi: focus %v value %q", m.focus, m.ta.Value())
	}
}

// Every row's date ends at the same column, whatever the title's script.
func TestSidebarDatesAlign(t *testing.T) {
	at := time.Now().Add(-time.Minute)
	titles := []string{
		"Go generics",
		"ترجمه ایده gpttui برای فارسی زبانان و چیزهای دیگر",
		"سلام لاله‌ها",
		"لا إله",
		"کتابِ خوب",
		"Short",
		"A very long English title that will surely need to be cut somewhere",
		"emoji 🎉 title",
		"mixed فارسی and English",
	}
	var convs []Conversation
	for i, title := range titles {
		convs = append(convs, Conversation{ID: fmt.Sprint(i), Title: title, Updated: at})
	}
	label := dateLabel(at)
	for _, width := range []int{90, 120, 140} {
		m, _, _ := newTest(t, &fakeBackend{convs: convs})
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		lines := strings.Split(m.View(), "\n")
		col := -1
		rows := 0
		for _, l := range lines {
			i := strings.Index(l, label)
			if i < 0 {
				continue
			}
			end := drawnWidth(l[:i+len(label)])
			if col >= 0 && end != col {
				t.Fatalf("width %d: a date ends at %d, another at %d:\n%s", width, end, col, strings.Join(lines[:12], "\n"))
			}
			col = end
			rows++
		}
		if rows != len(titles) {
			t.Fatalf("width %d: %d rows with a date, want %d", width, rows, len(titles))
		}
	}
}

func TestVisualFitMeasuresTheDrawnText(t *testing.T) {
	for _, s := range []string{"سلام لاله‌ها", "لا لا لا لا لا", "abc", "ترجمه ایده gpttui"} {
		for w := 1; w < 20; w++ {
			got, n := visualFit(s, w)
			if n > w || n != drawnWidth(got) {
				t.Fatalf("%q in %d: %q is %d wide", s, w, got, n)
			}
		}
	}
}

func TestSendFailureRestoresTheDraft(t *testing.T) {
	b := &fakeBackend{sendErr: errors.New("could not find the ChatGPT message box")}
	m, _, _ := newTest(t, b)
	m.thread.Messages = []Message{{Role: "user", Text: "before"}, {Role: "assistant", Text: "answer"}}
	keys(m, "i")
	typeText(m, "hello")
	keys(m, "enter")
	if m.streaming() || len(m.thread.Messages) != 2 || m.thread.Messages[1].Text != "answer" {
		t.Fatalf("the refused message should leave: %+v", m.thread.Messages)
	}
	if m.ta.Value() != "hello" || m.focus != paneComposer {
		t.Fatalf("draft %q focus %v", m.ta.Value(), m.focus)
	}
	if !m.bad || !strings.Contains(m.status, "message box") {
		t.Fatalf("status %q", m.status)
	}
}

func TestBusyPageRefusesAndKeepsTheStream(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(2)}
	m, _, _ := newTest(t, b)
	m.thread.Messages = []Message{{Role: "user", Text: "q"}, {Role: "assistant"}}
	m.busy = pageStreaming
	keys(m, "n")
	if b.has("new") || !strings.Contains(m.status, "Wait for the answer") {
		t.Fatalf("n while streaming: %v %q", b.calls, m.status)
	}
	keys(m, "h", "enter")
	if b.has("open") {
		t.Fatal("open while streaming")
	}
	// late results of a navigation never replace the thread being written
	m.Update(threadMsg{t: Thread{ID: "x"}})
	m.Update(newChatMsg{temporary: true})
	if len(m.thread.Messages) != 2 || m.temporary || !m.streaming() {
		t.Fatalf("clobbered: %+v temporary=%v", m.thread, m.temporary)
	}
	m.busy = pageOpening
	keys(m, "i")
	typeText(m, "x")
	keys(m, "enter")
	if b.has("send") || !strings.Contains(m.status, "opening") {
		t.Fatalf("send while opening: %v %q", b.calls, m.status)
	}
	// an event outside a stream, or without a placeholder, writes nothing
	m.busy = pageIdle
	m.thread.Messages = nil
	m.Update(eventMsg{ev: Event{Kind: "delta", MessageID: "m", Text: "x"}, ok: true})
	m.busy, m.sentAt = pageStreaming, 0
	m.Update(eventMsg{ev: Event{Kind: "delta", MessageID: "m", Text: "x"}, ok: true})
	m.Update(renderTickMsg{})
	if len(m.thread.Messages) != 0 {
		t.Fatal("an event created a message")
	}
}

func TestListCountIsLoaded(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(60)}
	m, _, _ := newTest(t, b)
	if got := m.listCount(); got != "28+" {
		t.Fatalf("first page: %q", got)
	}
	for range 2 {
		keys(m, "G")
		later(m, 61*time.Second)
		slot(m)
	}
	if got := m.listCount(); got != "60" || len(m.convs) != 60 {
		t.Fatalf("all: %q", got)
	}
}

func TestModelInTheStatusLine(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, _, _ := newTest(t, b)
	if !strings.Contains(m.View(), "auto · me@example.com") {
		t.Fatal("no model chosen and none known should say auto")
	}
	keys(m, "enter")
	if !strings.Contains(m.View(), "gpt-6 · me@example.com") {
		t.Fatal("the conversation's model should show")
	}
	drive(m, m.execute("model gpt-5"))
	if b.model != "gpt-5" || !strings.Contains(m.View(), "gpt-5 · me@example.com") {
		t.Fatalf("chosen model: %q", b.model)
	}
}

func TestPlayers(t *testing.T) {
	if p := playersFor("darwin"); p[0][0] != "afplay" || p[1][0] != "mpv" || p[2][0] != "ffplay" {
		t.Fatalf("darwin %v", p)
	}
	p := playersFor("linux")
	if len(p) != 2 || p[0][0] != "mpv" || p[1][0] != "ffplay" {
		t.Fatalf("linux %v", p)
	}
}

func TestPlayerErrorIsShown(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	sys.have["ffplay"] = true
	keys(m, "enter", "l", "r")
	if len(sys.procs) != 1 {
		t.Fatalf("started %v", sys.started)
	}
	sys.procs[0].waitErr = errors.New("exit status 1")
	cmd := m.speechUpdate(speechMsg{gen: m.speech.gen, ended: true, err: sys.procs[0].waitErr})
	drive(m, cmd)
	if !m.bad || !strings.Contains(m.status, "player stopped: exit status 1") || m.speech.state != speechIdle {
		t.Fatalf("status %q", m.status)
	}
}

// q alone must not close gpttui (a slip of the hand); :q and ctrl-c do.
func TestQAloneDoesNotQuit(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	if quits(m.key(keyMsg("q"))) {
		t.Error("q alone closed gpttui")
	}
	if !quits(m.key(tea.KeyMsg{Type: tea.KeyCtrlC})) {
		t.Error("ctrl-c did not close gpttui")
	}
}

// quits says whether cmd (or a command of its batch) ends the program.
func quits(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	got := make(chan tea.Msg, 1)
	go func() { got <- cmd() }()
	select {
	case msg := <-got:
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				if quits(c) {
					return true
				}
			}
			return false
		}
		_, ok := msg.(tea.QuitMsg)
		return ok
	case <-time.After(300 * time.Millisecond):
		return false
	}
}

func TestReadAloudControl(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	sys.have["mpv"] = true
	if r := m.control(control.Pause); r.State != control.Idle || r.Changed {
		t.Fatalf("idle pause %+v", r)
	}
	keys(m, "enter", "l", "r")
	if r := m.control(control.Status); r.State != control.Playing || r.Player != "chatgpt" {
		t.Fatalf("status %+v", r)
	}
	r := m.control(control.Pause)
	if !r.Changed || r.State != control.Paused || r.By != control.ByTool || !sys.procs[0].killed {
		t.Fatalf("pause %+v", r)
	}
	if r := m.control(control.Play); !r.Changed || r.State != control.Playing || len(sys.procs) != 2 {
		t.Fatalf("play %+v", r)
	}
	// a pause made in the window is not undone by a request
	keys(m, "r")
	if r := m.control(control.Play); r.Changed || r.State != control.Paused || r.By != control.ByYou || !sys.procs[1].killed || len(sys.procs) != 2 {
		t.Fatalf("play over the window's pause %+v", r)
	}
	keys(m, "r", "R")
	if r := m.control(control.Status); r.State != control.Idle {
		t.Fatalf("after R %+v", r)
	}
}

func TestReadAloudPausedWhilePreparing(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	sys.have["mpv"] = true
	keys(m, "enter", "l")
	cmd := m.readAloud() // the voice is still on its way
	if r := m.control(control.Pause); !r.Changed || r.State != control.Paused {
		t.Fatalf("pause while preparing %+v", r)
	}
	m.speechUpdate(cmd().(speechMsg))
	if !sys.procs[0].killed || sys.procs[0].paused || m.speech.proc != nil {
		t.Fatal("the player must not play (nor be frozen) while paused")
	}
	m.control(control.Play)
	if len(sys.procs) != 2 || sys.procs[1].killed {
		t.Fatal("play starts it")
	}
	m.stopSpeaking()
}

// afplay cannot start inside a file: it is frozen and let go on.
func TestReadAloudAfplayFreezes(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	keys(m, "enter", "l")
	m.speech.player = []string{"afplay"}
	m.speech.state, m.speech.file = speechPlaying, "/tmp/fake.aac"
	p, _ := sys.Start("afplay", "/tmp/fake.aac")
	m.speech.proc = p
	m.pause(control.ByYou)
	if !sys.procs[0].paused || sys.procs[0].killed {
		t.Fatal("afplay is frozen")
	}
	m.resume()
	if sys.procs[0].paused || len(sys.procs) != 1 {
		t.Fatal("afplay goes on")
	}
	m.stopSpeaking()
}

func TestReadAloudSusuNoPause(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	m.opts.ReadAloud = "susu"
	keys(m, "enter", "l", "r")
	if r := m.control(control.Pause); r.Changed || r.Error == "" || r.Player != "susu" {
		t.Fatalf("susu pause %+v", r)
	}
	keys(m, "r")
	if m.speech.paused || !m.bad {
		t.Fatal("r cannot pause what susu reads")
	}
	keys(m, "R")
	if !sys.procs[0].killed || m.speech.state != speechIdle {
		t.Fatal("R stops it")
	}
}

func TestReadAloudSeek(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	sys.have["mpv"] = true
	later(m, 0) // the clock stands still
	keys(m, "enter", "l", "r")
	m.speech.length = 30 * time.Second
	later(m, 10*time.Second)
	if !strings.Contains(m.View(), "0:10 / 0:30") {
		t.Fatalf("the place is shown: %q", m.speakingLabel())
	}
	keys(m, "<")
	if len(sys.procs) != 2 || !sys.procs[0].killed || !contains(sys.started[1], "--start=5.000") || m.position() != 5*time.Second {
		t.Fatalf("< goes 5 s back: %v at %v", sys.started, m.position())
	}
	later(m, 2*time.Second)
	keys(m, ">")
	if !contains(sys.started[2], "--start=12.000") {
		t.Fatalf("> goes 5 s on: %v", sys.started[2])
	}
	// the killed player's end is dropped, not taken for the end of reading
	m.speechUpdate(speechMsg{gen: m.speech.gen - 1, ended: true})
	if m.speech.state != speechPlaying {
		t.Fatal("an old player's end stopped reading")
	}
	// moved while paused: nothing plays until resume, which starts there
	keys(m, "r", "<")
	if len(sys.procs) != 3 || !sys.procs[2].killed || m.speech.proc != nil || m.position() != 7*time.Second {
		t.Fatalf("paused seek: %d procs at %v", len(sys.procs), m.position())
	}
	later(m, time.Minute)
	if m.position() != 7*time.Second {
		t.Fatal("the place stands still while paused")
	}
	keys(m, "r")
	if len(sys.procs) != 4 || !contains(sys.started[3], "--start=7.000") {
		t.Fatalf("resume starts at the place: %v", sys.started)
	}
	runCmd(m, "seek 0:20")
	if !contains(sys.started[4], "--start=20.000") {
		t.Fatalf(":seek 0:20 %v", sys.started[4])
	}
	runCmd(m, "seek +15")
	if m.speech.state != speechIdle || !sys.procs[4].killed {
		t.Fatal("past the end stops")
	}
}

func TestReadAloudSeekFFplayAndAfplay(t *testing.T) {
	if got := playerArgs([]string{"ffplay", "-nodisp"}, "/f.aac", 1500*time.Millisecond); !reflect.DeepEqual(got, []string{"ffplay", "-nodisp", "-ss", "1.500", "/f.aac"}) {
		t.Fatalf("ffplay %v", got)
	}
	if canSeek([]string{"afplay"}) {
		t.Fatal("afplay cannot start inside a file")
	}
}

func TestParsePlace(t *testing.T) {
	for in, want := range map[string]struct {
		d   time.Duration
		abs bool
	}{
		"+10": {10 * time.Second, false}, "-5": {-5 * time.Second, false},
		"1:20": {80 * time.Second, true}, "45": {45 * time.Second, true}, "+1:00": {time.Minute, false},
	} {
		d, abs, ok := parsePlace(in)
		if !ok || d != want.d || abs != want.abs {
			t.Fatalf("%s: %v %v %v", in, d, abs, ok)
		}
	}
	for _, bad := range []string{"", "x", "1:75", "+-3"} {
		if _, _, ok := parsePlace(bad); ok {
			t.Fatalf("%q taken", bad)
		}
	}
}

func TestADTSLength(t *testing.T) {
	// two frames at 24 kHz: 2048 samples
	frame := []byte{0xFF, 0xF1, 0x58, 0x80, 0x01, 0x3F, 0xFC, 0, 0}
	data := append(append([]byte{}, frame...), frame...)
	if got := adtsLength(data); got != 2048*time.Second/24000 {
		t.Fatalf("length %v", got)
	}
	if adtsLength([]byte("ftypisom....")) != 0 {
		t.Fatal("not ADTS is unknown")
	}
}

// A narrow window shows one pane: opening a chat shows the chat, h goes back.
func TestNarrowOpenShowsChat(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(3)}
	m, _, _ := newTest(t, b)
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 24})
	if m.focus != paneList || !strings.Contains(m.View(), "Chats") {
		t.Fatal("the list first")
	}
	keys(m, "enter")
	if m.focus != paneChat || strings.Contains(m.View(), " Chats ") {
		t.Fatalf("the opened chat alone:\n%s", m.View())
	}
	keys(m, "h")
	if m.focus != paneList || !strings.Contains(m.View(), " Chats ") {
		t.Fatal("h goes back to the list")
	}
	// a wide window keeps both panes and the focus where it was
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	keys(m, "j", "enter")
	if m.focus != paneList {
		t.Fatal("wide: the focus stays on the list")
	}
}

func TestBHidesAndShowsTheList(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if !strings.Contains(m.View(), "Chats") {
		t.Fatal("the list shows at first")
	}
	keys(m, "b")
	if strings.Contains(m.View(), " Chats ") || m.focus != paneChat {
		t.Errorf("b hides the list and focuses the chat:\n%s", m.View())
	}
	if x, _, w, _, _, _ := m.chatBox(); x != 0 || w != 120 {
		t.Errorf("the chat takes the whole width: x %d w %d", x, w)
	}
	keys(m, "b")
	if !strings.Contains(m.View(), " Chats ") {
		t.Error("b shows the list again")
	}
	keys(m, "b", "h")
	if m.listOff || m.focus != paneList {
		t.Error("h shows the list again")
	}
}
