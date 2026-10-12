package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// newLibTest is a window on the Library with a fake Librarian, the first
// page loaded.
func newLibTest(t *testing.T, lib *fakeLib) (*window, *librarySection) {
	t.Helper()
	m, _, _ := newTest(t, &libBackend{&fakeBackend{}, lib})
	drive(m, m.switchSection(secLibrary))
	s, ok := m.secs[secLibrary].(*librarySection)
	if !ok {
		t.Fatal("no Library section")
	}
	s.dlDir = t.TempDir()
	return m, s
}

// top sends the second g of "gg": the window keeps the first, and passes
// the second to the section only once sections.go lets "g" through.
func top(m *window, s *librarySection) { drive(m, s.key(keyMsg("g"))) }

func runCmd(m *window, line string) { drive(m, m.execute(line)) }

func resize(m *window, w, h int) { m.Update(tea.WindowSizeMsg{Width: w, Height: h}) }

func names(s *librarySection) string {
	var n []string
	for _, it := range s.items {
		n = append(n, it.Name)
	}
	return strings.Join(n, ",")
}

func TestLibraryFirstLoad(t *testing.T) {
	lib := newFakeLib()
	m, s := newLibTest(t, lib)
	if got := names(s); got != "Photos,report.txt,pic.png" {
		t.Fatalf("items = %s", got)
	}
	if q := lib.queries[0]; q != (LibraryQuery{}) {
		t.Fatalf("first query = %+v", q)
	}
	if !strings.Contains(lib.callsText(), "usage") {
		t.Fatal("usage not loaded")
	}
	v := m.View()
	for _, want := range []string{"Library", "Photos", "report.txt", "Favorites", "Trash", "1.0 GB of 4.0 GB"} {
		if !strings.Contains(v, want) {
			t.Fatalf("view lacks %q:\n%s", want, v)
		}
	}
	// the screen is kept when the tabs are switched, with no new load
	n := lib.queryCount()
	drive(m, m.switchSection(secChats))
	drive(m, m.switchSection(secLibrary))
	if lib.queryCount() != n {
		t.Fatal("switching back loaded the list again")
	}
}

func TestLibraryFolders(t *testing.T) {
	lib := newFakeLib()
	m, s := newLibTest(t, lib)
	keys(m, "enter")
	if q := lib.lastQuery(); q.Folder != "dir1" {
		t.Fatalf("query = %+v", q)
	}
	if names(s) != "cat.png" {
		t.Fatalf("items = %s", names(s))
	}
	if v := m.View(); !strings.Contains(v, "Library › Photos") {
		t.Fatalf("no breadcrumb:\n%s", v)
	}
	keys(m, "backspace")
	if len(s.path) != 0 || names(s) != "Photos,report.txt,pic.png" {
		t.Fatalf("path %v items %s", s.path, names(s))
	}
	if it, _ := s.current(); it.Name != "Photos" {
		t.Fatalf("selection after going up = %s", it.Name)
	}
	keys(m, "enter", "h")
	if len(s.path) != 0 {
		t.Fatal("h did not go up")
	}
	runCmd(m, "library cd Pho")
	if len(s.path) != 1 || s.path[0].name != "Photos" {
		t.Fatalf("cd: %v", s.path)
	}
	runCmd(m, "library cd ..")
	if len(s.path) != 0 {
		t.Fatal("cd .. did not go up")
	}
}

func TestLibraryViewsMapToQueries(t *testing.T) {
	lib := newFakeLib()
	m, s := newLibTest(t, lib)
	want := []LibraryQuery{
		{Favorites: true},
		{Category: "image"},
		{Category: "document"},
		{Category: "spreadsheet"},
		{Category: "presentation"},
		{Category: "pdf"},
		{Source: "uploaded"},
		{Source: "generated"},
		{Trash: true},
	}
	for i, w := range want {
		keys(m, "]")
		if got := lib.lastQuery(); got != w {
			t.Fatalf("view %d: query %+v, want %+v", i+1, got, w)
		}
	}
	keys(m, "]")
	if s.view != viewAll || lib.lastQuery() != (LibraryQuery{}) {
		t.Fatalf("the cycle did not wrap: view %d", s.view)
	}
	keys(m, "[")
	if s.view != viewTrash {
		t.Fatalf("[ went to view %d", s.view)
	}
	runCmd(m, "library view pdfs")
	if got := lib.lastQuery(); got != (LibraryQuery{Category: "pdf"}) {
		t.Fatalf("view pdfs: %+v", got)
	}
	runCmd(m, "library view all")
	if s.view != viewAll {
		t.Fatal("view all")
	}
}

func TestLibrarySearch(t *testing.T) {
	lib := newFakeLib()
	m, s := newLibTest(t, lib)
	keys(m, "enter") // into Photos
	runCmd(m, "library search cat")
	if q := lib.lastQuery(); q.Search != "cat" || q.Folder != "dir1" {
		t.Fatalf("query = %+v", q)
	}
	if names(s) != "cat.png" {
		t.Fatalf("items = %s", names(s))
	}
	keys(m, "esc")
	if s.search != "" || lib.lastQuery().Search != "" || lib.lastQuery().Folder != "dir1" {
		t.Fatalf("search not left: %+v", lib.lastQuery())
	}
	// "/" opens the command line with the subcommand typed
	keys(m, "/")
	if m.popup != popCmdline || m.cmd.Text != "library search " {
		t.Fatalf("popup %v text %q", m.popup, m.cmd.Text)
	}
	m.popup = popNone
	runCmd(m, "library search nothing-here")
	if v := m.View(); !strings.Contains(v, "Nothing matches") {
		t.Fatalf("no empty text:\n%s", v)
	}
}

func TestLibraryPaging(t *testing.T) {
	lib := newFakeLib()
	var items []LibraryItem
	for i := 1; i <= 120; i++ {
		items = append(items, libFile(i, fmt.Sprintf("f%03d.txt", i), "text"))
	}
	lib.tree[""] = items
	lib.pageSize = 50
	m, s := newLibTest(t, lib)
	if len(s.items) != 50 || lib.queryCount() != 1 {
		t.Fatalf("first page: %d items, %d queries", len(s.items), lib.queryCount())
	}
	keys(m, "G")
	if len(s.items) != 100 || lib.lastQuery().Cursor != "50" {
		t.Fatalf("second page: %d items, query %+v", len(s.items), lib.lastQuery())
	}
	keys(m, "G")
	if len(s.items) != 120 || s.more {
		t.Fatalf("last page: %d items, more %v", len(s.items), s.more)
	}
	if lib.queryCount() != 3 {
		t.Fatalf("%d queries", lib.queryCount())
	}
	top(m, s)
	if s.sel != 0 {
		t.Fatalf("g left selection at %d", s.sel)
	}
}

func TestLibraryRenameMoveMkdir(t *testing.T) {
	lib := newFakeLib()
	m, s := newLibTest(t, lib)
	keys(m, "j") // report.txt
	keys(m, "r")
	if m.popup != popCmdline || m.cmd.Text != "library rename report.txt" {
		t.Fatalf("rename line: %q", m.cmd.Text)
	}
	m.popup = popNone
	runCmd(m, "library rename final\\ report.txt")
	if !strings.Contains(lib.callsText(), "rename libfile_1 final report.txt") {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
	runCmd(m, "library rename a/b")
	if strings.Contains(lib.callsText(), "a/b") {
		t.Fatal("a name with a slash went through")
	}
	keys(m, "m")
	if m.popup != popCmdline || m.cmd.Text != "library move " {
		t.Fatalf("move line: %q", m.cmd.Text)
	}
	sug := s.complete([]string{"move"}, "Ph")
	if len(sug) != 1 || sug[0].Insert != "Photos" {
		t.Fatalf("completion: %+v", sug)
	}
	m.popup = popNone
	runCmd(m, "library move Photos")
	if !strings.Contains(lib.callsText(), "move libfile_1 dir1") {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
	runCmd(m, "library move /")
	if !strings.Contains(lib.callsText(), "move libfile_1 root1") {
		t.Fatalf("move to the top:\n%s", lib.callsText())
	}
	runCmd(m, "library move Nowhere")
	if !strings.Contains(m.status, "no folder named") {
		t.Fatalf("status %q", m.status)
	}
	keys(m, "F")
	if m.cmd.Text != "library mkdir " {
		t.Fatalf("mkdir line: %q", m.cmd.Text)
	}
	m.popup = popNone
	runCmd(m, "library mkdir New stuff")
	if !strings.Contains(lib.callsText(), "mkdir New stuff in ") {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
}

func TestLibraryFavorite(t *testing.T) {
	lib := newFakeLib()
	m, s := newLibTest(t, lib)
	keys(m, "j", "*")
	if !strings.Contains(lib.callsText(), "favorite libfile_1") {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
	if it := s.items[1]; !it.Favorite || it.FavoriteID != "fav_libfile_1" {
		t.Fatalf("item %+v", it)
	}
	keys(m, "*")
	if !strings.Contains(lib.callsText(), "unfavorite fav_libfile_1") {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
	if s.items[1].Favorite {
		t.Fatal("still a favorite")
	}
	// an unfavorite without the mark's id asks the person to open the Favorites view
	s.items[2].Favorite = true
	keys(m, "j", "*")
	if !strings.Contains(m.status, "Favorites view") || strings.Contains(lib.callsText(), "unfavorite fav_libfile_2") {
		t.Fatalf("status %q", m.status)
	}
	// in the Favorites view the list brings the ids, and the item leaves it
	lib.favs = []LibraryItem{func() LibraryItem { i := libFile(2, "pic.png", "image"); i.FavoriteID = "fav2"; return i }()}
	keys(m, "]", "*")
	if !strings.Contains(lib.callsText(), "unfavorite fav2") || len(s.items) != 0 {
		t.Fatalf("calls:\n%s\nitems %d", lib.callsText(), len(s.items))
	}
}

func TestLibraryTrash(t *testing.T) {
	lib := newFakeLib()
	m, s := newLibTest(t, lib)
	keys(m, "j", "x")
	if m.ask == nil || !strings.Contains(m.ask.text, "Trash") || !strings.Contains(m.ask.text, "report.txt") {
		t.Fatalf("question: %+v", m.ask)
	}
	keys(m, "n")
	if strings.Contains(lib.callsText(), "trash") {
		t.Fatal("trashed after n")
	}
	keys(m, "x", "y")
	if !strings.Contains(lib.callsText(), "trash libfile_1") {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
	// a folder cannot go to the Trash
	top(m, s)
	keys(m, "x")
	if m.ask != nil {
		t.Fatal("asked to trash a folder")
	}
}

func TestLibraryTrashView(t *testing.T) {
	lib := newFakeLib()
	lib.trashed = []LibraryItem{libFile(5, "old.txt", "text")}
	m, s := newLibTest(t, lib)
	runCmd(m, "library view trash")
	if names(s) != "old.txt" {
		t.Fatalf("items %s", names(s))
	}
	keys(m, "x")
	if m.ask != nil || !strings.Contains(m.status, "Already in the Trash") {
		t.Fatalf("x in the Trash: %q", m.status)
	}
	keys(m, "R")
	if !strings.Contains(lib.callsText(), "restore libfile_5") {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
	keys(m, "X")
	if m.ask == nil || !strings.Contains(m.ask.text, "cannot be undone") {
		t.Fatalf("question: %+v", m.ask)
	}
	keys(m, "n")
	if strings.Contains(lib.callsText(), "forever") {
		t.Fatal("deleted after n")
	}
	keys(m, "X", "y")
	if !strings.Contains(lib.callsText(), "forever libfile_5") {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
	// R outside the Trash does nothing
	keys(m, "[", "[", "[", "[", "[", "[", "[", "[", "[")
	n := len(lib.lcalls)
	keys(m, "R")
	if len(lib.lcalls) != n {
		t.Fatal("R restored outside the Trash")
	}
}

func TestLibraryDeleteFolder(t *testing.T) {
	lib := newFakeLib()
	m, _ := newLibTest(t, lib)
	keys(m, "D")
	if m.ask == nil || !strings.Contains(m.ask.text, "EVERYTHING") || !strings.Contains(m.ask.text, "cannot be undone") {
		t.Fatalf("question: %+v", m.ask)
	}
	keys(m, "n")
	if strings.Contains(lib.callsText(), "deletefolder") {
		t.Fatal("deleted after n")
	}
	keys(m, "D", "y")
	if !strings.Contains(lib.callsText(), "deletefolder dir1") {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
	keys(m, "j", "D")
	if m.ask != nil {
		t.Fatal("D asked about a file")
	}
}

func TestLibraryBatch(t *testing.T) {
	lib := newFakeLib()
	m, s := newLibTest(t, lib)
	keys(m, "j", "v", "v") // marks report.txt, then pic.png
	if len(s.marked) != 2 {
		t.Fatalf("marked %v", s.marked)
	}
	keys(m, "x")
	if m.ask == nil || !strings.Contains(m.ask.text, "2 files") {
		t.Fatalf("question: %+v", m.ask)
	}
	keys(m, "y")
	if !strings.Contains(lib.callsText(), "trash libfile_1,libfile_2") {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
	if len(s.marked) != 0 {
		t.Fatal("marks kept after the reload")
	}
	top(m, s)
	keys(m, "v")
	if len(s.marked) != 0 || !strings.Contains(m.status, "Folders cannot be marked") {
		t.Fatalf("marked a folder: %v", s.marked)
	}
}

func TestLibraryUpload(t *testing.T) {
	lib := newFakeLib()
	m, _ := newLibTest(t, lib)
	keys(m, "u")
	if m.cmd.Text != "library upload " {
		t.Fatalf("line %q", m.cmd.Text)
	}
	m.popup = popNone
	dir := t.TempDir()
	f := filepath.Join(dir, "my notes.txt")
	os.WriteFile(f, []byte("hi"), 0o644)
	runCmd(m, "library upload "+strings.ReplaceAll(f, " ", `\ `))
	if !strings.Contains(lib.callsText(), "upload "+f) {
		t.Fatalf("calls:\n%s", lib.callsText())
	}
	n := len(lib.lcalls)
	runCmd(m, "library upload "+dir)
	runCmd(m, "library upload "+filepath.Join(dir, "missing"))
	if len(lib.lcalls) != n && strings.Contains(lib.callsText(), "upload "+dir+"\n") {
		t.Fatal("uploaded a folder")
	}
	if !strings.Contains(m.status, "Cannot read") {
		t.Fatalf("status %q", m.status)
	}
	// the path completes
	sug := (&librarySection{}).complete([]string{"upload"}, strings.ReplaceAll(dir, " ", `\ `)+"/my")
	if len(sug) != 1 {
		t.Fatalf("completion: %+v", sug)
	}
}

func TestLibraryDownloadNeverOverwrites(t *testing.T) {
	lib := newFakeLib()
	m, s := newLibTest(t, lib)
	keys(m, "j", "d", "d", "d")
	for _, name := range []string{"report.txt", "report (1).txt", "report (2).txt"} {
		b, err := os.ReadFile(filepath.Join(s.dlDir, name))
		if err != nil || string(b) != "one" {
			t.Fatalf("%s: %v %q", name, err, b)
		}
	}
	if !strings.Contains(m.status, "Saved to "+s.dlDir) {
		t.Fatalf("status %q", m.status)
	}
	// a path, a folder
	dest := t.TempDir()
	runCmd(m, "library download "+dest)
	if _, err := os.Stat(filepath.Join(dest, "report.txt")); err != nil {
		t.Fatal(err)
	}
	runCmd(m, "library download "+filepath.Join(dest, "copy.txt"))
	if _, err := os.Stat(filepath.Join(dest, "copy.txt")); err != nil {
		t.Fatal(err)
	}
	// a folder cannot be downloaded
	top(m, s)
	keys(m, "d")
	if !strings.Contains(m.status, "folders cannot be downloaded") {
		t.Fatalf("status %q", m.status)
	}
}

func TestLibraryFileNames(t *testing.T) {
	dir := t.TempDir()
	p, err := writeNew(dir, "../../evil.sh", []byte("x"))
	if err != nil || filepath.Dir(p) != dir || filepath.Base(p) != "evil.sh" {
		t.Fatalf("%q %v", p, err)
	}
	p, _ = writeNew(dir, "archive.tar.gz", []byte("a"))
	p2, _ := writeNew(dir, "archive.tar.gz", []byte("b"))
	if filepath.Base(p) != "archive.tar.gz" || filepath.Base(p2) != "archive.tar (1).gz" {
		t.Fatalf("%q %q", p, p2)
	}
	if got := safeFileName(".."); got != "download" {
		t.Fatalf("%q", got)
	}
}

func TestLibraryOpenChat(t *testing.T) {
	lib := newFakeLib()
	it := libFile(1, "report.txt", "text")
	it.ChatID = "chat-7"
	lib.tree[""][1] = it
	m, _ := newLibTest(t, lib)
	keys(m, "j", "enter")
	if v := m.View(); !strings.Contains(v, "from chat") {
		t.Fatalf("no origin in the details:\n%s", v)
	}
	keys(m, "c")
	if m.sec != secChats {
		t.Fatal("the chat window was not shown")
	}
	// a file with no chat says so
	drive(m, m.switchSection(secLibrary))
	keys(m, "j", "j", "c")
	if m.sec != secLibrary || !strings.Contains(m.status, "did not come from a chat") {
		t.Fatalf("sec %v status %q", m.sec, m.status)
	}
}

func TestLibraryUsage(t *testing.T) {
	lib := newFakeLib()
	m, s := newLibTest(t, lib)
	if got := s.usageText(); got != "Storage: 1.0 GB of 4.0 GB" {
		t.Fatalf("%q", got)
	}
	if n := usageBar(lib.usage, 20); n != 5 {
		t.Fatalf("bar %d", n)
	}
	runCmd(m, "library usage")
	if !strings.Contains(m.status, "1.0 GB of 4.0 GB") {
		t.Fatalf("status %q", m.status)
	}
	// narrow windows show it in the header cycle
	resize(m, 70, 24)
	if v := m.View(); !strings.Contains(v, "‹ All ›") || !strings.Contains(v, "1.0 GB of 4.0 GB") {
		t.Fatalf("header:\n%s", v)
	}
}

func TestLibraryErrors(t *testing.T) {
	lib := newFakeLib()
	lib.failList = ErrRateLimited
	m, s := newLibTest(t, lib)
	if !strings.Contains(m.status, "limiting requests") || !strings.Contains(s.errText, "limiting") {
		t.Fatalf("status %q", m.status)
	}
	if v := m.View(); !strings.Contains(v, "limiting requests") {
		t.Fatalf("not shown:\n%s", v)
	}
	runCmd(m, "library bogus")
	if !strings.Contains(m.status, "no :library bogus") {
		t.Fatalf("status %q", m.status)
	}
	runCmd(m, "library f")
	if !strings.Contains(m.status, "Which one") {
		t.Fatalf("status %q", m.status)
	}
}

func TestLibraryEmptyStates(t *testing.T) {
	lib := newFakeLib()
	lib.tree[""] = nil
	m, _ := newLibTest(t, lib)
	if v := m.View(); !strings.Contains(v, "This folder is empty.") {
		t.Fatalf("empty folder:\n%s", v)
	}
	runCmd(m, "library view trash")
	if v := m.View(); !strings.Contains(v, "Nothing in the Trash.") {
		t.Fatalf("empty trash:\n%s", v)
	}
}

func TestLibraryCompletion(t *testing.T) {
	lib := newFakeLib()
	_, s := newLibTest(t, lib)
	if got := s.complete(nil, "vi"); len(got) != 1 || got[0].Insert != "view" {
		t.Fatalf("%+v", got)
	}
	if got := s.complete([]string{"view"}, "t"); len(got) != 1 || got[0].Insert != "trash" {
		t.Fatalf("%+v", got)
	}
	if got := s.complete([]string{"cd"}, ""); len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	if got := s.complete([]string{"rename"}, "rep"); len(got) != 0 {
		// the current item is the folder, which has no name to offer
		t.Fatalf("%+v", got)
	}
}

func TestLibraryViewNeverPanics(t *testing.T) {
	for _, withData := range []bool{false, true} {
		lib := newFakeLib()
		if !withData {
			lib.tree[""] = nil
		}
		for i := 0; i < 80 && withData; i++ {
			lib.tree[""] = append(lib.tree[""], libFile(i+10, fmt.Sprintf("a-rather-long-file-name-number-%d.txt", i), "text"))
		}
		m, s := newLibTest(t, lib)
		s.expanded = true
		for _, sz := range [][2]int{{50, 12}, {80, 24}, {160, 50}, {89, 16}, {90, 17}, {51, 13}} {
			resize(m, sz[0], sz[1])
			for v := 0; v < len(libViews); v++ {
				m.View()
				keys(m, "]", "j", "j")
			}
			keys(m, "enter", "v", "backspace", "G")
			m.View()
		}
	}
}
