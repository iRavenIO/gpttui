package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// projWindow is a window on the Projects screen with the list loaded.
func projWindow(t *testing.T, f *projFake) (*window, *projectsSection) {
	t.Helper()
	m, _, _ := newTest(t, f)
	s, ok := m.secs[secProjects].(*projectsSection)
	if !ok {
		t.Fatal("the Projects section is missing")
	}
	drive(m, m.switchSection(secProjects))
	return m, s
}

// calledN is how many recorded calls start with prefix.
func (f *projFake) calledN(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// run types a ":" command.
func run(m *window, line string) {
	drive(m, m.execute(line))
}

func TestProjectsLoadAndKeepAcrossTabs(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	if len(s.items) != 3 {
		t.Fatalf("items = %d", len(s.items))
	}
	view := m.View()
	for _, want := range []string{"Alpha", "Beta notes", "Gamma", "Overview", "Sources", "Chats", "◈"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q", want)
		}
	}
	// switching away and back must not load again
	keys(m, "g", "t", "g", "T")
	if m.sec != secProjects {
		t.Fatalf("section = %d", m.sec)
	}
	if n := f.calledN("projects"); n != 1 {
		t.Errorf("list loaded %d times", n)
	}
	keys(m, "r")
	if n := f.calledN("projects"); n != 2 {
		t.Errorf("after r: list loaded %d times", n)
	}
}

func TestProjectsEmptyAndLoadingStates(t *testing.T) {
	f := newProjFake()
	f.projects = nil
	m, _ := projWindow(t, f)
	if v := m.View(); !strings.Contains(v, "No projects yet.") || !strings.Contains(v, "to make one.") {
		t.Errorf("empty state missing:\n%s", m.View())
	}
	m2, _, _ := newTest(t, newProjFake())
	s2 := m2.secs[secProjects].(*projectsSection)
	m2.sec = secProjects
	s2.loading = true
	if !strings.Contains(m2.View(), "Loading...") {
		t.Error("loading state missing")
	}
}

func TestProjectsSelectionKeys(t *testing.T) {
	m, s := projWindow(t, newProjFake())
	keys(m, "j")
	if s.sel != 1 {
		t.Errorf("j: sel = %d", s.sel)
	}
	keys(m, "G")
	if s.sel != 2 {
		t.Errorf("G: sel = %d", s.sel)
	}
	keys(m, "k", "k", "k")
	if s.sel != 0 {
		t.Errorf("k: sel = %d", s.sel)
	}
	drive(m, m.key(tea.KeyMsg{Type: tea.KeyCtrlD}))
	if s.sel != 2 {
		t.Errorf("ctrl+d: sel = %d", s.sel)
	}
	drive(m, m.key(tea.KeyMsg{Type: tea.KeyCtrlU}))
	if s.sel != 0 {
		t.Errorf("ctrl+u: sel = %d", s.sel)
	}
	keys(m, "G")
	drive(m, m.key(tea.KeyMsg{Type: tea.KeyHome}))
	if s.sel != 0 {
		t.Errorf("home: sel = %d", s.sel)
	}
	// the second g of gg reaches the section as "g"
	keys(m, "G")
	drive(m, s.key(keyMsg("g")))
	if s.sel != 0 {
		t.Errorf("g: sel = %d", s.sel)
	}
}

func TestProjectsDetailViews(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	if f.has("project g-p-1") {
		t.Fatal("moving over the list must not load a project")
	}
	keys(m, "enter")
	if !s.detailFocus || s.detail.ID != "g-p-1" {
		t.Fatalf("detail not open: focus %v", s.detailFocus)
	}
	view := m.View()
	if !strings.Contains(view, "Be brief.") || !strings.Contains(view, "Shared with your other chats") {
		t.Error("overview lacks the instructions or the memory scope")
	}
	keys(m, "2")
	view = m.View()
	if !strings.Contains(view, "spec.pdf") || !strings.Contains(view, "2.0 KB") {
		t.Errorf("sources view lacks the files:\n%s", view)
	}
	keys(m, "j")
	if s.srcSel != 1 {
		t.Errorf("srcSel = %d", s.srcSel)
	}
	keys(m, "l")
	if s.view != viewChats {
		t.Errorf("l: view = %d", s.view)
	}
	keys(m, "h", "h")
	if s.view != viewOverview {
		t.Errorf("h h: view = %d", s.view)
	}
	keys(m, "tab")
	if s.view != viewSources {
		t.Errorf("tab: view = %d", s.view)
	}
	keys(m, "esc")
	if s.detailFocus {
		t.Error("esc must go back to the list")
	}
}

func TestProjectsViewKeyOpensTheProject(t *testing.T) {
	f := newProjFake()
	f.chats["g-p-1"] = []Conversation{{ID: "c1", Title: "First"}}
	m, s := projWindow(t, f)
	keys(m, "3")
	if !s.detailFocus || s.view != viewChats || !f.has("chats g-p-1 ") {
		t.Errorf("3 must open the project at its chats (focus %v view %d)", s.detailFocus, s.view)
	}
}

func TestProjectsNewCommand(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	run(m, "project new Fresh start")
	if !f.has("create Fresh start") {
		t.Fatalf("calls: %v", f.calls)
	}
	if len(s.items) != 4 || s.items[0].Name != "Fresh start" {
		t.Errorf("items: %+v", s.items)
	}
	if !s.detailFocus || s.detailID != s.items[0].ID {
		t.Error("the new project must be opened")
	}
	run(m, "project new   ")
	if f.calledN("create") != 1 || !strings.Contains(m.status, "Project names cannot be empty.") {
		t.Errorf("empty name: status %q", m.status)
	}
	keys(m, "esc", "n")
	if m.popup != popCmdline || m.cmd.Text != "project new " {
		t.Errorf("n: popup %v text %q", m.popup, m.cmd.Text)
	}
}

func TestProjectsRename(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	keys(m, "e")
	if m.cmd == nil || m.cmd.Text != "project rename Alpha" {
		t.Fatalf("e: line %q", m.cmd.Text)
	}
	m.popup = popNone
	run(m, "project rename Omega one")
	if !f.has("update g-p-1 name=Omega one") {
		t.Fatalf("calls: %v", f.calls)
	}
	if s.items[0].Name != "Omega one" {
		t.Errorf("name = %q", s.items[0].Name)
	}
	run(m, "project rename")
	if !strings.Contains(m.status, "cannot be empty") {
		t.Errorf("status %q", m.status)
	}
}

func TestProjectsInstructionsViaEditor(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	var got string
	s.edit = func(initial, ext string, done func(string, bool, error) tea.Msg) tea.Cmd {
		got = initial
		return func() tea.Msg { return done("Use bullet points.\n", true, nil) }
	}
	keys(m, "i") // opens the project first, then the editor
	if got != "Be brief.\nAnswer in English." {
		t.Fatalf("editor got %q", got)
	}
	if !f.has("update g-p-1 instructions=Use bullet points.") {
		t.Fatalf("calls: %v", f.calls)
	}
	if s.items[0].Instructions != "Use bullet points." || m.status != "Instructions saved" {
		t.Errorf("instructions %q status %q", s.items[0].Instructions, m.status)
	}
	// unchanged text saves nothing
	n := f.calledN("update")
	s.edit = func(initial, ext string, done func(string, bool, error) tea.Msg) tea.Cmd {
		return func() tea.Msg { return done(initial+"\n", false, nil) }
	}
	keys(m, "i")
	if f.calledN("update") != n || m.status != "No changes" {
		t.Errorf("unchanged: updates %d status %q", f.calledN("update"), m.status)
	}
	// text on the command line needs no editor
	run(m, "project instructions Short and sweet")
	if !f.has("update g-p-1 instructions=Short and sweet") {
		t.Errorf("calls: %v", f.calls)
	}
}

func TestProjectsMemoryToggleAsks(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	keys(m, "m")
	if m.ask == nil || f.has("update") {
		t.Fatal("m must ask first")
	}
	keys(m, "n")
	if m.ask != nil || f.has("update") || s.items[0].ProjectOnlyMemory {
		t.Fatal("n must cancel")
	}
	keys(m, "m", "y")
	if !f.has("update g-p-1 only=true") || !s.items[0].ProjectOnlyMemory {
		t.Fatalf("calls: %v", f.calls)
	}
	run(m, "project memory project")
	if m.ask != nil || !strings.Contains(m.status, "already project-only") {
		t.Errorf("status %q", m.status)
	}
	run(m, "project memory shared")
	if m.ask == nil {
		t.Fatal("changing memory by command must ask too")
	}
	keys(m, "y")
	if s.items[0].ProjectOnlyMemory {
		t.Error("memory must be shared again")
	}
	run(m, "project memory nonsense")
	if !m.bad {
		t.Error("a bad value must be an error")
	}
}

func TestProjectsDeleteAsksAndCancels(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	keys(m, "D")
	if m.ask == nil || !strings.Contains(m.ask.text, "ALL its chats") || !strings.Contains(m.ask.text, "for good") {
		t.Fatalf("question: %+v", m.ask)
	}
	keys(m, "n")
	if f.has("delete") || len(s.items) != 3 || m.status != "Nothing was deleted" {
		t.Fatalf("cancel: calls %v status %q", f.calls, m.status)
	}
	keys(m, "enter", "D", "esc") // from inside the project too; esc cancels
	if f.has("delete") {
		t.Fatal("esc must cancel")
	}
	keys(m, "D", "y")
	if !f.has("delete g-p-1") || len(s.items) != 2 || s.detailFocus {
		t.Fatalf("delete: calls %v items %d", f.calls, len(s.items))
	}
}

func TestProjectsSourcesAddTextRemove(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	keys(m, "enter", "2")
	dir := t.TempDir()
	file := filepath.Join(dir, "my notes.md")
	if err := os.WriteFile(file, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(m, `project source add "`+file+`"`)
	if !f.has("addfile g-p-1 " + file) {
		t.Fatalf("calls: %v", f.calls)
	}
	run(m, "project source add "+filepath.Join(dir, "missing.txt"))
	if !m.bad || !strings.Contains(m.status, "There is no file") {
		t.Errorf("status %q", m.status)
	}
	run(m, "project source add "+dir)
	if !strings.Contains(m.status, "is a folder") {
		t.Errorf("status %q", m.status)
	}
	run(m, "project source text Memo some words here")
	if !f.has("addtext g-p-1 Memo some words here") {
		t.Errorf("calls: %v", f.calls)
	}
	// text from the editor: two steps, the title and then the text
	s.edit = func(initial, ext string, done func(string, bool, error) tea.Msg) tea.Cmd {
		return func() tea.Msg { return done("typed in the editor", true, nil) }
	}
	run(m, `project source text "Long form"`)
	if !f.has("addtext g-p-1 Long form typed in the editor") {
		t.Errorf("calls: %v", f.calls)
	}
	s.edit = func(initial, ext string, done func(string, bool, error) tea.Msg) tea.Cmd {
		return func() tea.Msg { return done("  \n", true, nil) }
	}
	n := f.calledN("addtext")
	run(m, "project source text Empty")
	if f.calledN("addtext") != n || !m.bad {
		t.Errorf("an empty text must not be added (status %q)", m.status)
	}
	// x asks
	keys(m, "x")
	if m.ask == nil || !strings.Contains(m.ask.text, "spec.pdf") {
		t.Fatalf("x must ask about the selected source: %+v", m.ask)
	}
	keys(m, "n")
	if f.has("rmsource") {
		t.Fatal("n must keep the source")
	}
	keys(m, "x", "y")
	if !f.has("rmsource g-p-1 file-1") || len(s.detail.Sources) != 1 {
		t.Fatalf("calls: %v sources %d", f.calls, len(s.detail.Sources))
	}
	run(m, "project source rm notes")
	if m.ask == nil {
		t.Fatal("rm must ask")
	}
	keys(m, "y")
	if !f.has("rmsource g-p-1 file-2") {
		t.Errorf("calls: %v", f.calls)
	}
	run(m, "project source rm 7")
	if !m.bad {
		t.Error("a number out of range must be an error")
	}
	for _, c := range f.calls {
		if (strings.HasPrefix(c, "rmsource") || strings.HasPrefix(c, "addfile") || strings.HasPrefix(c, "addtext")) && !strings.Contains(c, "g-p-1") {
			t.Errorf("touched another project: %s", c)
		}
	}
}

func TestProjectsXOutsideSourcesOnlyExplains(t *testing.T) {
	m, _ := projWindow(t, newProjFake())
	keys(m, "x")
	if m.ask != nil || !m.bad {
		t.Error("x on the list must only say what to do")
	}
}

func TestProjectsChatsPageAndOpen(t *testing.T) {
	f := newProjFake()
	for i := 1; i <= 7; i++ {
		f.chats["g-p-1"] = append(f.chats["g-p-1"], Conversation{ID: fmt.Sprintf("c%d", i), Title: fmt.Sprintf("Chat %d", i), Updated: time.Now()})
	}
	m, s := projWindow(t, f)
	keys(m, "enter", "3")
	// the first page is short, so the next one follows at once
	if len(s.chats) != 4 || s.chatsNext == "" {
		t.Fatalf("first pages: %d chats next %q", len(s.chats), s.chatsNext)
	}
	if !strings.Contains(m.View(), "Chat 1") {
		t.Error("chats are not drawn")
	}
	keys(m, "j")
	if len(s.chats) != 6 {
		t.Fatalf("near the end the next page must load: %d chats", len(s.chats))
	}
	keys(m, "G", "G", "G", "G")
	if len(s.chats) != 7 || s.chatsNext != "" {
		t.Fatalf("all pages: %d chats next %q", len(s.chats), s.chatsNext)
	}
	before := f.calledN("chats")
	keys(m, "j", "j")
	if f.calledN("chats") != before {
		t.Error("no request after the last page")
	}
	keys(m, "enter")
	if m.sec != secChats || !f.has("open c7") {
		t.Errorf("enter must open the chat (section %d, calls %v)", m.sec, f.calls)
	}
}

func TestProjectsNewChat(t *testing.T) {
	f := newProjFake()
	m, _ := projWindow(t, f)
	keys(m, "c")
	if !f.has("newinproject g-p-1") || m.sec != secChats {
		t.Errorf("calls: %v section %d", f.calls, m.sec)
	}
}

func TestProjectsFilter(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	keys(m, "/")
	if !s.capturing() {
		t.Fatal("the filter field owns the keyboard")
	}
	keys(m, "b", "e", "t")
	if v := s.visible(); len(v) != 1 || s.items[v[0]].Name != "Beta notes" {
		t.Fatalf("visible: %v", v)
	}
	if !strings.Contains(m.View(), "1 found") {
		t.Error("the count is missing")
	}
	keys(m, "enter")
	if s.capturing() || s.detailID != "g-p-2" {
		t.Errorf("enter must open the match (detail %q)", s.detailID)
	}
	keys(m, "esc", "esc")
	if s.filter != "" || len(s.visible()) != 3 {
		t.Errorf("esc must clear the filter: %q", s.filter)
	}
	keys(m, "/", "z", "z")
	if !strings.Contains(m.View(), "No project matches") {
		t.Error("no-match note missing")
	}
	keys(m, "esc")
}

func TestProjectsErrorsReachTheStatusLine(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	f.err = ErrRateLimited
	run(m, "project new Z")
	if !m.bad || !strings.Contains(m.status, "limiting requests") {
		t.Errorf("status %q", m.status)
	}
	f.err = ErrBusy
	run(m, "project rename Q")
	if !strings.Contains(m.status, "still answering") {
		t.Errorf("status %q", m.status)
	}
	if s.items[0].Name != "Alpha" {
		t.Error("a failed change must not be applied")
	}
}

func TestProjectsOpenCommandAndCompletion(t *testing.T) {
	f := newProjFake()
	m, s := projWindow(t, f)
	run(m, "project open beta")
	if s.detailID != "g-p-2" || s.sel != 1 {
		t.Errorf("open: detail %q sel %d", s.detailID, s.sel)
	}
	run(m, "project open nothing here")
	if !m.bad {
		t.Error("an unknown name must be an error")
	}
	if got := s.complete(nil, "ne"); len(got) != 1 || got[0].Insert != "new" {
		t.Errorf("subcommands: %+v", got)
	}
	if got := s.complete([]string{"open"}, "ga"); len(got) != 1 || got[0].Insert != "Gamma" {
		t.Errorf("names: %+v", got)
	}
	if got := s.complete([]string{"open"}, "beta"); len(got) != 1 || got[0].Insert != `"Beta notes"` {
		t.Errorf("a name with a space is quoted: %+v", got)
	}
	if got := s.complete([]string{"memory"}, "p"); len(got) != 1 || got[0].Insert != "project" {
		t.Errorf("memory: %+v", got)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "alpha.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.complete([]string{"source", "add"}, dir+"/al"); len(got) != 1 || !strings.HasSuffix(got[0].Insert, "alpha.txt") {
		t.Errorf("paths: %+v", got)
	}
	run(m, "project open alpha")
	keys(m, "2")
	if got := s.complete([]string{"source", "rm"}, "sp"); len(got) != 1 || got[0].Insert != "spec.pdf" {
		t.Errorf("source names: %+v", got)
	}
}

func TestProjectsKeysPrefillTheCommandLine(t *testing.T) {
	m, _ := projWindow(t, newProjFake())
	for key, want := range map[string]string{"a": "project source add ", "t": "project source text "} {
		m.popup = popNone
		keys(m, key)
		if m.popup != popCmdline || m.cmd.Text != want {
			t.Errorf("%s: popup %v line %q", key, m.popup, m.cmd.Text)
		}
	}
}

func TestProjectsRefreshAndChatCommand(t *testing.T) {
	f := newProjFake()
	m, _ := projWindow(t, f)
	run(m, "project refresh")
	if f.calledN("projects") != 2 {
		t.Errorf("refresh loaded %d times", f.calledN("projects"))
	}
	run(m, "project chat")
	if !f.has("newinproject g-p-1") {
		t.Errorf("calls: %v", f.calls)
	}
}

func TestProjectsNarrowShowsOnePane(t *testing.T) {
	m, s := projWindow(t, newProjFake())
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 24})
	view := m.View()
	if !strings.Contains(view, "Gamma") || strings.Contains(view, "Overview") {
		t.Errorf("narrow list must show only the list:\n%s", view)
	}
	keys(m, "enter")
	view = m.View()
	if strings.Contains(view, "Gamma") || !strings.Contains(view, "Overview") {
		t.Errorf("narrow detail must show only the detail:\n%s", view)
	}
	keys(m, "esc")
	if s.detailFocus {
		t.Error("esc goes back")
	}
}

func TestProjectsViewNeverPanics(t *testing.T) {
	for _, withData := range []bool{false, true} {
		for _, size := range [][2]int{{50, 12}, {80, 24}, {160, 50}, {90, 12}} {
			f := newProjFake()
			if !withData {
				f.projects = nil
			}
			for i := 0; i < 30; i++ {
				f.chats["g-p-1"] = append(f.chats["g-p-1"], Conversation{ID: fmt.Sprint("c", i), Title: strings.Repeat("long title ", 8)})
			}
			m, s := projWindow(t, f)
			m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			for _, k := range []string{"", "enter", "2", "3", "1", "G", "esc", "/", "x", "esc"} {
				if k != "" {
					keys(m, k)
				}
				_ = m.View()
			}
			s.filter = "zz"
			_ = m.View()
			m.ask = &confirm{text: "q y/n"}
			_ = m.View()
		}
	}
}

func TestProjectsListFailureKeepsTheList(t *testing.T) {
	m, s := projWindow(t, newProjFake())
	s.listGen++
	gen := s.listGen
	drive(m, func() tea.Msg { return projListMsg{gen: gen, err: errors.New("boom")} })
	if len(s.items) != 3 || !m.bad {
		t.Errorf("items %d status %q", len(s.items), m.status)
	}
}
