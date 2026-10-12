package ui

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// clipFake answers the clipboard programs from a table, so a test never
// touches the real clipboard.
type clipFake struct {
	types map[string]string // program -> its list of types
	image []byte
	text  string
	calls []string
}

func (c *clipFake) run(name string, args ...string) ([]byte, error) {
	c.calls = append(c.calls, name+" "+strings.Join(args, " "))
	line := strings.Join(args, " ")
	switch {
	case name == "wl-paste" && line == "--list-types":
		if t, ok := c.types["wl-paste"]; ok {
			return []byte(t), nil
		}
	case name == "wl-paste" && strings.HasPrefix(line, "--type image/"):
		return c.image, nil
	case name == "wl-paste" && line == "-n" && c.text != "":
		return []byte(c.text), nil
	}
	return nil, os.ErrNotExist
}

func newAttachTest(t *testing.T, b Backend) (*window, *clipFake) {
	t.Helper()
	clip := &clipFake{}
	m, _, _ := newTestWith(t, b, Options{PasteAsFile: 2000, PasteDir: filepath.Join(t.TempDir(), "paste")})
	m.att.run, m.att.goos = clip.run, "linux"
	return m, clip
}

func writeFile(t *testing.T, dir, name string, size int) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func pending(m *window) []string {
	var out []string
	for _, a := range m.att.pending {
		out = append(out, a.name)
	}
	return out
}

func TestAttachAddsRefusesAndSkipsDuplicates(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	dir := t.TempDir()
	a := writeFile(t, dir, "a.txt", 12*1024)
	b := writeFile(t, dir, "b.txt", 5)
	drive(m, m.execute("attach "+a+" "+b+" "+a))
	if !reflect.DeepEqual(pending(m), []string{"a.txt", "b.txt"}) || m.bad {
		t.Fatalf("pending %v bad %v %q", pending(m), m.bad, m.status)
	}
	m.execute("attach " + a) // a duplicate is silent
	if len(m.att.pending) != 2 || m.bad {
		t.Fatalf("duplicate: %v %q", pending(m), m.status)
	}
	for _, c := range []struct{ path, want string }{
		{filepath.Join(dir, "missing"), "There is no file"},
		{dir, "is a folder"},
	} {
		m.execute("attach " + c.path)
		if !m.bad || !strings.Contains(m.status, c.want) {
			t.Fatalf("%s: %q", c.path, m.status)
		}
	}
	big := filepath.Join(dir, "big.bin")
	f, _ := os.Create(big)
	f.Truncate(maxAttachSize + 1)
	f.Close()
	m.execute("attach " + big)
	if !m.bad || !strings.Contains(m.status, "over 512 MB") || len(m.att.pending) != 2 {
		t.Fatalf("big: %q %v", m.status, pending(m))
	}
}

func TestAttachRelativeAndHome(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	dir := t.TempDir()
	writeFile(t, dir, "rel.txt", 3)
	t.Setenv("HOME", dir)
	old, _ := os.Getwd()
	defer os.Chdir(old)
	os.Chdir(dir)
	m.execute("attach rel.txt")
	m.execute("attach ~/rel.txt") // the same file: a duplicate
	if len(m.att.pending) != 1 {
		t.Fatalf("%v %q", pending(m), m.status)
	}
	m.execute(`attach "~/rel.txt"`)
	if len(m.att.pending) != 1 {
		t.Fatalf("%v", pending(m))
	}
}

func TestDetachAndBackspaceAndKeyA(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	dir := t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		m.execute("attach " + writeFile(t, dir, n, 1))
	}
	m.execute("detach 2")
	if !reflect.DeepEqual(pending(m), []string{"a", "c"}) {
		t.Fatalf("%v", pending(m))
	}
	m.execute("detach 9")
	if !m.bad {
		t.Fatalf("detach 9: %q", m.status)
	}
	keys(m, "i", "backspace")
	if !reflect.DeepEqual(pending(m), []string{"a"}) {
		t.Fatalf("backspace: %v", pending(m))
	}
	typeText(m, "x")
	keys(m, "backspace") // takes the letter, not the chip
	if len(m.att.pending) != 1 || m.ta.Value() != "" {
		t.Fatalf("%v %q", pending(m), m.ta.Value())
	}
	m.execute("detach")
	if len(m.att.pending) != 0 {
		t.Fatalf("%v", pending(m))
	}
	keys(m, "esc", "a")
	if m.popup != popCmdline || m.cmd.Text != "attach " {
		t.Fatalf("a: popup %v text %q", m.popup, m.cmd.Text)
	}
}

func TestChipsAreDrawnAndClickable(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	dir := t.TempDir()
	m.execute("attach " + writeFile(t, dir, "report-with-a-very-long-name-indeed-yes.txt", 12*1024) + " " + writeFile(t, dir, "b.png", 3))
	view := m.View()
	if !strings.Contains(view, "📎 report-with-a-very-long… · 12 KB ✕") || !strings.Contains(view, "b.png · 3 B ✕") {
		t.Fatalf("chips not drawn:\n%s", view)
	}
	var chip *hit
	for i, h := range m.hits {
		if h.kind == hitChip && h.index == 0 {
			chip = &m.hits[i]
		}
	}
	if chip == nil {
		t.Fatal("no chip hit")
	}
	m.Update(tea.MouseMsg{X: chip.x + 1, Y: chip.y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if !reflect.DeepEqual(pending(m), []string{"b.png"}) {
		t.Fatalf("click: %v", pending(m))
	}
}

func TestChipsOverflowShowsMore(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	dir := t.TempDir()
	for i := 0; i < 12; i++ {
		m.execute("attach " + writeFile(t, dir, "file-number-"+string(rune('a'+i))+".txt", 100))
	}
	places, more := m.layoutChips(60)
	if more == 0 || len(places)+more != 12 {
		t.Fatalf("%d placed, %d more", len(places), more)
	}
	if !strings.Contains(m.View(), "+") || !strings.Contains(m.View(), "more") {
		t.Fatal("no +N more")
	}
	last := places[len(places)-1]
	if last.x+last.w+1+len(moreLabel(more)) > 60 {
		t.Fatalf("the label does not fit: %+v", last)
	}
}

func TestSendTakesChipsAndShowsThemInTheBubble(t *testing.T) {
	b := &fakeBackend{}
	m, _ := newAttachTest(t, b)
	dir := t.TempDir()
	p := writeFile(t, dir, "notes.txt", 2048)
	m.execute("attach " + p)
	keys(m, "i", "enter") // no text, but a file
	if !reflect.DeepEqual(b.files, [][]string{{p}}) {
		t.Fatalf("files %v", b.files)
	}
	if len(m.att.pending) != 0 {
		t.Fatalf("chips stay: %v", pending(m))
	}
	msg := m.thread.Messages[0]
	if len(msg.Attachments) != 1 || msg.Attachments[0].Name != "notes.txt" || msg.Attachments[0].Size != 2048 {
		t.Fatalf("bubble %+v", msg)
	}
	if v := m.View(); !strings.Contains(v, "📎 notes.txt · 2.0 KB") {
		t.Fatalf("the bubble shows no chip:\n%s", v)
	}
}

func TestLoadedThreadShowsAttachments(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	m.thread = Thread{Messages: []Message{
		{Role: "user", Text: "look", Attachments: []Attachment{{Name: "a.pdf", Size: 3 << 20}}},
		{Role: "assistant", Text: "ok"},
	}}
	if v := m.View(); !strings.Contains(v, "📎 a.pdf · 3.0 MB") {
		t.Fatalf("%s", v)
	}
}

func TestRefusedSendKeepsTextAndChips(t *testing.T) {
	b := &fakeBackend{sendErr: ErrBusy}
	m, _ := newAttachTest(t, b)
	dir := t.TempDir()
	m.execute("attach " + writeFile(t, dir, "a.txt", 1))
	m.execute("attach " + writeFile(t, dir, "b.txt", 1))
	keys(m, "i")
	typeText(m, "hello")
	keys(m, "enter")
	if m.ta.Value() != "hello" || !reflect.DeepEqual(pending(m), []string{"a.txt", "b.txt"}) || len(m.thread.Messages) != 0 {
		t.Fatalf("text %q chips %v messages %d", m.ta.Value(), pending(m), len(m.thread.Messages))
	}
	b.sendErr = nil
	keys(m, "enter")
	if len(b.files) != 2 || len(b.files[1]) != 2 {
		t.Fatalf("files %v", b.files)
	}
}

func TestTempFilesAreDeleted(t *testing.T) {
	b := &fakeBackend{}
	m, _ := newAttachTest(t, b)
	big := strings.Repeat("line\n", 50)
	keys(m, "i")
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(big), Paste: true}) // over 40 lines
	if len(m.att.pending) != 1 || !m.att.pending[0].temp {
		t.Fatalf("%v", pending(m))
	}
	p := m.att.pending[0].path
	m.removeChip(0)
	if _, err := os.Stat(p); err == nil {
		t.Fatal("a removed chip leaves its file")
	}
	// sent: deleted when the answer is over
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(big), Paste: true})
	p = m.att.pending[0].path
	keys(m, "enter")
	if _, err := os.Stat(p); err == nil {
		t.Fatal("a sent file stays")
	}
	// left at exit: cleanup
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(big), Paste: true})
	p = m.att.pending[0].path
	m.cleanupAttachments()
	if _, err := os.Stat(p); err == nil {
		t.Fatal("exit leaves a pasted file")
	}
	// a refused send keeps the file
	b.sendErr = ErrBusy
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(big), Paste: true})
	p = m.att.pending[0].path
	keys(m, "enter")
	if _, err := os.Stat(p); err != nil || len(m.att.pending) != 1 {
		t.Fatalf("a refused send lost the file: %v", err)
	}
}

func TestPasteAsFileThreshold(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	keys(m, "i")
	paste := func(s string) {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true})
	}
	paste(strings.Repeat("a", 2000))
	if len(m.att.pending) != 0 || len(m.ta.Value()) != 2000 {
		t.Fatalf("2000 characters stay text: %v", pending(m))
	}
	m.ta.Reset()
	paste(strings.Repeat("a", 3214))
	if !reflect.DeepEqual(pending(m), []string{"Pasted text.txt"}) || m.ta.Value() != "" {
		t.Fatalf("%v %q", pending(m), m.ta.Value())
	}
	if m.status != "Pasted 3,214 characters as a file" {
		t.Fatalf("status %q", m.status)
	}
	st, err := os.Stat(m.att.pending[0].path)
	if err != nil || st.Mode().Perm() != 0o600 || st.Size() != 3214 {
		t.Fatalf("file %v %v", st, err)
	}
	paste(strings.Repeat("b\n", 41))
	if !reflect.DeepEqual(pending(m), []string{"Pasted text.txt", "Pasted text 2.txt"}) {
		t.Fatalf("41 lines: %v", pending(m))
	}
	paste(strings.Repeat("b\n", 40))
	if len(m.att.pending) != 2 {
		t.Fatalf("40 lines stay text: %v", pending(m))
	}
	m.opts.PasteAsFile = 0
	paste(strings.Repeat("c", 9000))
	if len(m.att.pending) != 2 {
		t.Fatalf("0 means never: %v", pending(m))
	}
}

func TestPastedFilePathsAttachTheFiles(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	dir := t.TempDir()
	a := writeFile(t, dir, "a b.txt", 1)
	b := writeFile(t, dir, "c.txt", 1)
	keys(m, "i")
	paste := func(s string) {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: true})
	}
	paste("'" + a + "'")
	paste("file://" + strings.ReplaceAll(b, " ", "%20"))
	if !reflect.DeepEqual(pending(m), []string{"a b.txt", "c.txt"}) || m.ta.Value() != "" {
		t.Fatalf("%v %q", pending(m), m.ta.Value())
	}
	m.execute("detach")
	paste(strings.ReplaceAll(a, " ", `\ `) + " " + b)
	if len(m.att.pending) != 2 {
		t.Fatalf("shell forms: %v", pending(m))
	}
	m.execute("detach")
	paste(a + "\n" + b + "\n")
	if len(m.att.pending) != 2 {
		t.Fatalf("lines: %v", pending(m))
	}
	m.execute("detach")
	paste(a) // a name with spaces, unquoted
	if len(m.att.pending) != 1 {
		t.Fatalf("unquoted: %v", pending(m))
	}
	m.execute("detach")
	// a path that does not exist is plain text; so is a folder
	paste(filepath.Join(dir, "nope.txt"))
	paste(dir)
	paste("see " + b)
	if len(m.att.pending) != 0 || !strings.Contains(m.ta.Value(), "nope.txt") || !strings.Contains(m.ta.Value(), "see ") {
		t.Fatalf("%v %q", pending(m), m.ta.Value())
	}
}

func TestCtrlVImageThenText(t *testing.T) {
	m, clip := newAttachTest(t, &fakeBackend{})
	clip.types = map[string]string{"wl-paste": "text/plain\nimage/png\n"}
	clip.image = []byte("\x89PNG-data")
	keys(m, "i")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if !reflect.DeepEqual(pending(m), []string{"Pasted image.png"}) {
		t.Fatalf("%v %q", pending(m), m.status)
	}
	if data, _ := os.ReadFile(m.att.pending[0].path); string(data) != "\x89PNG-data" {
		t.Fatalf("data %q", data)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if !reflect.DeepEqual(pending(m), []string{"Pasted image.png", "Pasted image 2.png"}) {
		t.Fatalf("%v", pending(m))
	}
	// no image: the text, by the paste rule
	m.execute("detach")
	clip.types = nil
	clip.text = "short text"
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if len(m.att.pending) != 0 || m.ta.Value() != "short text" {
		t.Fatalf("%v %q", pending(m), m.ta.Value())
	}
	clip.text = strings.Repeat("z", 5000)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if !reflect.DeepEqual(pending(m), []string{"Pasted text.txt"}) {
		t.Fatalf("%v", pending(m))
	}
	clip.text = ""
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if !strings.Contains(m.status, "no image and no text") {
		t.Fatalf("%q", m.status)
	}
}

func TestPathCompletion(t *testing.T) {
	m, _ := newAttachTest(t, &fakeBackend{})
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "docs", "deep"), 0o700)
	os.MkdirAll(filepath.Join(dir, "dots"), 0o700)
	writeFile(t, dir, "docs/readme.md", 4)
	writeFile(t, dir, "my file.txt", 4)
	writeFile(t, dir, ".hidden", 1)
	t.Setenv("HOME", dir)

	menu := func(text string) []string {
		m.openCmdline(text)
		var out []string
		for _, s := range m.cmd.Menu {
			out = append(out, s.Insert)
		}
		return out
	}
	if got := menu("attach " + dir + "/do"); !reflect.DeepEqual(got, []string{dir + "/docs/", dir + "/dots/"}) {
		t.Fatalf("folders %v", got)
	}
	if got := menu("attach ~/docs/"); !reflect.DeepEqual(got, []string{"~/docs/deep/", "~/docs/readme.md"}) {
		t.Fatalf("home %v", got)
	}
	if got := menu("attach ~/my"); !reflect.DeepEqual(got, []string{`~/my\ file.txt`}) {
		t.Fatalf("spaces %v", got)
	}
	if got := menu("attach ~/"); len(got) != 3 || strings.Contains(strings.Join(got, ""), ".hidden") {
		t.Fatalf("hidden %v", got)
	}
	if got := menu("attach ~/."); !reflect.DeepEqual(got, []string{"~/.hidden"}) {
		t.Fatalf("dot %v", got)
	}
	old, _ := os.Getwd()
	defer os.Chdir(old)
	os.Chdir(dir)
	if got := menu("attach doc"); !reflect.DeepEqual(got, []string{"docs/"}) {
		t.Fatalf("relative %v", got)
	}
	// the second path completes on its own
	if got := menu("attach a.txt doc"); !reflect.DeepEqual(got, []string{"docs/"}) {
		t.Fatalf("second %v", got)
	}
	// tab on the only folder keeps the path open
	m.openCmdline("attach doc")
	drive(m, m.cmdlineKey(tea.KeyMsg{Type: tea.KeyTab}))
	if m.cmd.Text != "attach docs/" {
		t.Fatalf("text %q", m.cmd.Text)
	}
	if len(m.cmd.Menu) != 2 {
		t.Fatalf("menu inside the folder: %v", m.cmd.Menu)
	}
	// :detach completes the numbers
	m.execute("attach " + escapePath(filepath.Join(dir, "my file.txt")))
	m.openCmdline("detach ")
	if len(m.cmd.Menu) != 1 || m.cmd.Menu[0].Insert != "1" {
		t.Fatalf("detach menu %v", m.cmd.Menu)
	}
}

func TestHelpMentionsAttachments(t *testing.T) {
	var all string
	for _, l := range helpLines() {
		all += l[0] + " " + l[1] + "\n"
	}
	for _, want := range []string{":attach", ":detach", "ctrl-v", "paste_as_file"} {
		if !strings.Contains(all, want) {
			t.Fatalf("help lacks %q", want)
		}
	}
}
