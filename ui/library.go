package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	"gitlab.com/koushamad/tuikit/cmdline"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// The Library screen: ChatGPT's file store as a folder browser. A thin
// column of views on the left (All, Favorites, the file types, the sources,
// the Trash), the files and folders in the middle, the selected item's
// details under them. Every backend call is a tea.Cmd that returns one of
// the messages below; Update never waits for ChatGPT. Nothing is fetched
// (no thumbnails, no file contents) unless the person asks for it with d.
// "Empty file trash" is left out on purpose: it deletes everything at once.

// libView is one entry of the views column: a filter on the query.
type libView struct {
	name, label string
	apply       func(q *LibraryQuery)
}

const (
	viewAll = iota
	viewFavorites
	viewTrash = 9
)

var libViews = []libView{
	{"all", "All", nil},
	{"favorites", "Favorites", func(q *LibraryQuery) { q.Favorites = true }},
	{"images", "Images", func(q *LibraryQuery) { q.Category = "image" }},
	{"documents", "Documents", func(q *LibraryQuery) { q.Category = "document" }},
	{"spreadsheets", "Spreadsheets", func(q *LibraryQuery) { q.Category = "spreadsheet" }},
	{"presentations", "Presentations", func(q *LibraryQuery) { q.Category = "presentation" }},
	{"pdfs", "PDFs", func(q *LibraryQuery) { q.Category = "pdf" }},
	{"uploaded", "Uploaded", func(q *LibraryQuery) { q.Source = "uploaded" }},
	{"generated", "Generated", func(q *LibraryQuery) { q.Source = "generated" }},
	{"trash", "Trash", func(q *LibraryQuery) { q.Trash = true }},
}

// libSubs are the ":library" subcommands, with what each takes.
var libSubs = []struct{ name, args, help string }{
	{"search", "TEXT", "find files by name (in this folder); empty leaves the search"},
	{"view", "NAME", "all, favorites, images, documents, spreadsheets, presentations, pdfs, uploaded, generated, trash"},
	{"cd", "NAME|..", "open a folder; .. goes up, / goes to the top"},
	{"mkdir", "NAME", "make a folder here"},
	{"rename", "NAME", "rename the selected file"},
	{"move", "FOLDER", "move the selected (or marked) files to a folder"},
	{"favorite", "", "add the selected file to the Favorites"},
	{"unfavorite", "", "take the selected file off the Favorites"},
	{"trash", "", "move the selected (or marked) files to the Trash; asks first"},
	{"restore", "", "take the selected (or marked) files out of the Trash"},
	{"forever", "", "delete for good; asks first; a folder goes with everything in it"},
	{"upload", "PATH...", "upload files from this computer (tab completes)"},
	{"download", "[PATH]", "save the selected (or marked) files to ~/Downloads, or to PATH"},
	{"usage", "", "show the storage used"},
	{"refresh", "", "load the list again"},
}

// --- messages ----------------------------------------------------------------------

type libListMsg struct {
	seq    int
	more   bool // a following page: append
	items  []LibraryItem
	cursor string
	err    error
}

type libUsageMsg struct {
	u   LibraryUsage
	err error
}

type libDirsMsg struct {
	items []LibraryItem
	err   error
}

// libDoneMsg ends a change: text is said; reload says the list is stale.
type libDoneMsg struct {
	text   string
	err    error
	reload bool
	usage  bool // the storage used changed
	dirs   bool // the folders changed
}

type libFavMsg struct {
	id, name, favID string
	on              bool
	err             error
}

// libHit is a place the mouse can click.
type libHit struct {
	x, y, w, h int
	view       bool // a view of the column, else a row
	idx        int
}

type libFolder struct{ id, name string }

type librarySection struct {
	m *window

	view   int
	path   []libFolder // the folders opened, the top is empty
	search string

	items   []LibraryItem
	cursor  string
	more    bool
	loaded  bool
	loading bool
	seq     int
	errText string

	sel, top int
	rows     int // rows the list showed last time: paging steps
	expanded bool
	marked   map[string]bool
	keepID   string // the item to select when the next first page lands

	usage    LibraryUsage
	usageOK  bool
	usageErr bool
	sayUsage bool
	dirs     []LibraryItem // folders known from LibraryFolders, for completion
	rootID   string        // the id of the top folder, learned from the listing
	favIDs   map[string]string
	dlDir    string // where d saves; empty means the downloads folder
	hits     []libHit
}

func newLibrarySection(m *window) section {
	return &librarySection{m: m, marked: map[string]bool{}, favIDs: map[string]string{}, rows: 10}
}

func (s *librarySection) lib() Librarian {
	l, _ := s.m.b.(Librarian)
	return l
}

func (s *librarySection) capturing() bool { return false }

// --- loading -----------------------------------------------------------------------

// query is what the screen shows now.
func (s *librarySection) query() LibraryQuery {
	var q LibraryQuery
	if v := libViews[s.view]; v.apply != nil {
		v.apply(&q)
	}
	if s.view == viewAll && len(s.path) > 0 {
		q.Folder = s.path[len(s.path)-1].id
	}
	q.Search = s.search
	return q
}

// load fetches the first page, or the next one when more is true. A
// result that arrives after a newer load started is dropped by seq.
func (s *librarySection) load(more bool) tea.Cmd {
	lb := s.lib()
	if lb == nil {
		return nil
	}
	q := s.query()
	if more {
		if !s.more || s.loading {
			return nil
		}
		q.Cursor = s.cursor
	} else {
		s.cursor, s.more = "", false
	}
	s.seq++
	seq := s.seq
	s.loading = true
	return func() tea.Msg {
		items, cursor, err := lb.Library(q)
		return libListMsg{seq, more, items, cursor, err}
	}
}

// navigate shows another place: the list is emptied and loaded afresh.
func (s *librarySection) navigate() tea.Cmd {
	s.items, s.sel, s.top = nil, 0, 0
	s.marked = map[string]bool{}
	s.expanded, s.errText = false, ""
	return tea.Batch(s.load(false), s.loadDirs())
}

// reload loads the first page again and keeps what is shown meanwhile.
func (s *librarySection) reload() tea.Cmd {
	if it, ok := s.current(); ok {
		s.keepID = it.ID
	}
	return s.load(false)
}

func (s *librarySection) loadUsage() tea.Cmd {
	lb := s.lib()
	if lb == nil {
		return nil
	}
	return func() tea.Msg {
		u, err := lb.LibraryUsage()
		return libUsageMsg{u, err}
	}
}

// loadDirs reads the folders of the top and of the open folder, for the
// completion of ":library move" and ":library cd".
func (s *librarySection) loadDirs() tea.Cmd {
	lb := s.lib()
	if lb == nil {
		return nil
	}
	parents := []string{""}
	if len(s.path) > 0 {
		parents = append(parents, s.path[len(s.path)-1].id)
	}
	return func() tea.Msg {
		var all []LibraryItem
		for _, p := range parents {
			items, err := lb.LibraryFolders(p)
			if err != nil {
				return libDirsMsg{nil, err}
			}
			all = append(all, items...)
		}
		return libDirsMsg{all, nil}
	}
}

func (s *librarySection) enter() tea.Cmd {
	var cmds []tea.Cmd
	cmds = append(cmds, s.loadUsage())
	if !s.loaded && !s.loading {
		cmds = append(cmds, s.load(false), s.loadDirs())
	}
	return tea.Batch(cmds...)
}

func (s *librarySection) handle(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case libListMsg:
		return s.listed(msg), true
	case libUsageMsg:
		s.usageErr = msg.err != nil
		if msg.err == nil {
			s.usage, s.usageOK = msg.u, true
		}
		if s.sayUsage {
			s.sayUsage = false
			if msg.err != nil {
				return s.fail(msg.err), true
			}
			return s.m.say(s.usageText(), false), true
		}
		return nil, true
	case libDirsMsg:
		if msg.err == nil {
			s.dirs = msg.items
		}
		return nil, true
	case libDoneMsg:
		var cmds []tea.Cmd
		if msg.err != nil {
			cmds = append(cmds, s.fail(msg.err))
		} else if msg.text != "" {
			cmds = append(cmds, s.m.say(msg.text, false))
		}
		if msg.reload {
			cmds = append(cmds, s.reload())
		}
		if msg.usage {
			cmds = append(cmds, s.loadUsage())
		}
		if msg.dirs {
			cmds = append(cmds, s.loadDirs())
		}
		return tea.Batch(cmds...), true
	case libFavMsg:
		return s.favorited(msg), true
	}
	return nil, false
}

// fail says an error; a rate limit gets its own plain words.
func (s *librarySection) fail(err error) tea.Cmd {
	if errors.Is(err, ErrRateLimited) {
		return s.m.say("ChatGPT is limiting requests: wait a minute, then press ctrl+r", true)
	}
	return s.m.fail(err)
}

func (s *librarySection) listed(msg libListMsg) tea.Cmd {
	if msg.seq != s.seq {
		return nil
	}
	s.loading = false
	if msg.err != nil {
		s.errText = plainError(msg.err)
		if errors.Is(msg.err, ErrRateLimited) {
			s.errText = "ChatGPT is limiting requests: wait a minute, then press ctrl+r."
		}
		s.more = false
		return s.fail(msg.err)
	}
	s.errText = ""
	if msg.more {
		s.items = append(s.items, msg.items...)
		// an empty page that still names a next one would loop for ever
		s.more = msg.cursor != "" && len(msg.items) > 0
	} else {
		s.items = msg.items
		s.more = msg.cursor != ""
		s.marked = map[string]bool{}
		s.sel = 0
		for i, it := range s.items {
			if s.keepID != "" && it.ID == s.keepID {
				s.sel = i
			}
		}
		s.keepID = ""
	}
	s.cursor = msg.cursor
	s.loaded = true
	for _, it := range msg.items {
		if it.FavoriteID != "" {
			s.favIDs[it.ID] = it.FavoriteID
		}
		if s.view == viewAll && s.search == "" && len(s.path) == 0 && it.ParentID != "" {
			s.rootID = it.ParentID
		}
	}
	s.sel = max(0, min(s.sel, len(s.items)-1))
	return s.pageIfNeeded()
}

// pageIfNeeded loads the next page when the selection is near the end.
func (s *librarySection) pageIfNeeded() tea.Cmd {
	if s.more && !s.loading && s.sel >= len(s.items)-5 {
		return s.load(true)
	}
	return nil
}

// --- the selection -----------------------------------------------------------------

func (s *librarySection) current() (LibraryItem, bool) {
	if s.sel < 0 || s.sel >= len(s.items) {
		return LibraryItem{}, false
	}
	return s.items[s.sel], true
}

// targets are the marked items, in list order, or the selected one.
func (s *librarySection) targets() []LibraryItem {
	var out []LibraryItem
	for _, it := range s.items {
		if s.marked[it.ID] {
			out = append(out, it)
		}
	}
	if len(out) == 0 {
		if it, ok := s.current(); ok {
			out = append(out, it)
		}
	}
	return out
}

func filesOf(items []LibraryItem) []LibraryItem {
	var out []LibraryItem
	for _, it := range items {
		if !it.IsFolder() {
			out = append(out, it)
		}
	}
	return out
}

func (s *librarySection) moveSel(d int) tea.Cmd {
	if len(s.items) == 0 {
		return nil
	}
	s.sel = max(0, min(len(s.items)-1, s.sel+d))
	s.expanded = false
	return s.pageIfNeeded()
}

// --- views and folders -------------------------------------------------------------

func (s *librarySection) setView(i int) tea.Cmd {
	n := len(libViews)
	i = (i%n + n) % n
	if i == s.view {
		return nil
	}
	s.view = i
	return s.navigate()
}

func (s *librarySection) setSearch(text string) tea.Cmd {
	text = strings.TrimSpace(text)
	if text == s.search {
		return nil
	}
	s.search = text
	return s.navigate()
}

func (s *librarySection) openFolder(it LibraryItem) tea.Cmd {
	if s.view != viewAll || s.search != "" {
		// the ancestors are not known from a filtered list
		s.path = nil
	}
	s.view, s.search = viewAll, ""
	s.path = append(s.path, libFolder{it.ID, it.Name})
	return s.navigate()
}

// up leaves the search, or goes to the parent folder.
func (s *librarySection) up() tea.Cmd {
	if s.search != "" {
		return s.setSearch("")
	}
	if s.view != viewAll || len(s.path) == 0 {
		return nil
	}
	// the folder just left is selected again in its parent
	s.keepID = s.path[len(s.path)-1].id
	s.path = s.path[:len(s.path)-1]
	return s.navigate()
}

func (s *librarySection) top0() tea.Cmd {
	if s.view == viewAll && len(s.path) == 0 && s.search == "" {
		return nil
	}
	s.view, s.search, s.path = viewAll, "", nil
	return s.navigate()
}

// folderChoices are the folders a file can be moved to or opened by name:
// the folders of this listing, the ones loaded for completion and the
// folders on the way here.
func (s *librarySection) folderChoices() []libFolder {
	var out []libFolder
	seen := map[string]bool{}
	add := func(id, name string) {
		if id != "" && name != "" && !seen[id] {
			seen[id] = true
			out = append(out, libFolder{id, name})
		}
	}
	for _, it := range s.items {
		if it.IsFolder() {
			add(it.ID, it.Name)
		}
	}
	for _, it := range s.dirs {
		add(it.ID, it.Name)
	}
	for _, f := range s.path {
		add(f.id, f.name)
	}
	return out
}

// findFolder is the folder with this name: the same name first, then a
// name that starts with it. ok is false when none or several match.
func (s *librarySection) findFolder(name string) (libFolder, error) {
	want := fold(name)
	var starts []libFolder
	for _, f := range s.folderChoices() {
		switch n := fold(f.name); {
		case n == want:
			return f, nil
		case strings.HasPrefix(n, want):
			starts = append(starts, f)
		}
	}
	switch len(starts) {
	case 1:
		return starts[0], nil
	case 0:
		return libFolder{}, fmt.Errorf("there is no folder named %q here; tab lists the folders", name)
	}
	return libFolder{}, fmt.Errorf("%d folders start with %q; type more of the name", len(starts), name)
}

// --- keys --------------------------------------------------------------------------

func (s *librarySection) key(k tea.KeyMsg) tea.Cmd {
	m := s.m
	switch k.String() {
	case "j", "down":
		return s.moveSel(1)
	case "k", "up":
		return s.moveSel(-1)
	case "g", "home":
		// the window passes the second g of "gg" on
		return s.moveSel(-len(s.items))
	case "G", "end":
		return s.moveSel(len(s.items))
	case "ctrl+d", "pgdown":
		return s.moveSel(max(1, s.rows/2))
	case "ctrl+u", "pgup":
		return s.moveSel(-max(1, s.rows/2))
	case "]", "tab":
		return s.setView(s.view + 1)
	case "[", "shift+tab":
		return s.setView(s.view - 1)
	case "enter", "l", "right":
		it, ok := s.current()
		if !ok {
			return nil
		}
		if it.IsFolder() {
			return s.openFolder(it)
		}
		s.expanded = !s.expanded
	case "backspace", "h", "left":
		return s.up()
	case "esc":
		switch {
		case s.search != "":
			return s.setSearch("")
		case len(s.marked) > 0:
			s.marked = map[string]bool{}
		}
	case "/":
		m.openCmdline("library search ")
	case "r":
		it, ok := s.current()
		if !ok {
			return nil
		}
		if it.IsFolder() {
			return m.say("Folders cannot be renamed here yet", true)
		}
		m.openCmdline("library rename " + escapePath(it.Name))
	case "m":
		m.openCmdline("library move ")
	case "F":
		m.openCmdline("library mkdir ")
	case "u":
		m.openCmdline("library upload ")
	case "*":
		return s.toggleFavorite()
	case "x":
		return s.askTrash()
	case "R":
		return s.restore()
	case "X":
		return s.askForever()
	case "D":
		it, ok := s.current()
		if !ok || !it.IsFolder() {
			return m.say("D deletes a folder with everything in it: select a folder first", true)
		}
		return s.askDeleteFolder(it)
	case "v", " ":
		return s.mark()
	case "d":
		return s.download("")
	case "c":
		it, ok := s.current()
		if !ok {
			return nil
		}
		if it.ChatID == "" {
			return m.say("This item did not come from a chat", true)
		}
		return m.openChatFromSection(it.ChatID)
	case "ctrl+r":
		return tea.Batch(s.reload(), s.loadUsage(), s.loadDirs())
	case "q":
		return m.say(quitHint, false)
	}
	return nil
}

// mark ticks the selected file for a batch and steps down.
func (s *librarySection) mark() tea.Cmd {
	it, ok := s.current()
	if !ok {
		return nil
	}
	if it.IsFolder() {
		return s.m.say("Folders cannot be marked: only files", true)
	}
	if s.marked[it.ID] {
		delete(s.marked, it.ID)
	} else {
		s.marked[it.ID] = true
	}
	return s.moveSel(1)
}

// --- asking and acting -------------------------------------------------------------

func (s *librarySection) askYes(text, no string, yes func() tea.Cmd) {
	s.m.ask = &confirm{text: text, yes: yes, no: no}
}

func nameOrCount(items []LibraryItem, noun string) string {
	if len(items) == 1 {
		return fmt.Sprintf("%q", truncName(items[0].Name, 28))
	}
	return fmt.Sprintf("%d %s", len(items), noun)
}

func (s *librarySection) askTrash() tea.Cmd {
	if s.view == viewTrash {
		return s.m.say("Already in the Trash: R restores, X deletes for good", true)
	}
	targets := s.targets()
	if len(targets) == 0 {
		return nil
	}
	files := filesOf(targets)
	if len(files) == 0 {
		return s.m.say("A folder cannot go to the Trash; D deletes it with everything in it", true)
	}
	s.askYes("Move "+nameOrCount(files, "files")+" to the Trash? It stays there 30 days. y/n", "Not moved", func() tea.Cmd {
		return s.trash(files)
	})
	return nil
}

func (s *librarySection) askForever() tea.Cmd {
	targets := s.targets()
	if len(targets) == 0 {
		return nil
	}
	if len(targets) == 1 && targets[0].IsFolder() {
		return s.askDeleteFolder(targets[0])
	}
	files := filesOf(targets)
	if len(files) == 0 {
		return nil
	}
	s.askYes("Delete "+nameOrCount(files, "files")+" FOREVER? This cannot be undone. y/n", "Nothing deleted", func() tea.Cmd {
		return s.forever(files)
	})
	return nil
}

func (s *librarySection) askDeleteFolder(it LibraryItem) tea.Cmd {
	s.askYes(fmt.Sprintf("Delete the folder %q and EVERYTHING in it, for good? This cannot be undone. y/n", truncName(it.Name, 24)), "Nothing deleted", func() tea.Cmd {
		lb := s.lib()
		return func() tea.Msg {
			err := lb.DeleteLibraryFolder(it.ID)
			return libDoneMsg{text: fmt.Sprintf("Deleted the folder %q", it.Name), err: err, reload: true, usage: true, dirs: true}
		}
	})
	return nil
}

// each runs fn for every item and reports how far it got.
func each(items []LibraryItem, fn func(LibraryItem) error, done string) libDoneMsg {
	for i, it := range items {
		if err := fn(it); err != nil {
			return libDoneMsg{err: fmt.Errorf("%s: %s (%d of %d done)", it.Name, plainError(err), i, len(items)), reload: i > 0, usage: i > 0}
		}
	}
	text := done
	if len(items) == 1 {
		text += ": " + items[0].Name
	} else {
		text += fmt.Sprintf(": %d files", len(items))
	}
	return libDoneMsg{text: text, reload: true, usage: true}
}

func (s *librarySection) trash(files []LibraryItem) tea.Cmd {
	lb := s.lib()
	return func() tea.Msg {
		if err := lb.TrashLibraryFiles(files); err != nil {
			return libDoneMsg{err: err}
		}
		text := "Moved to the Trash: " + nameOrCount(files, "files")
		return libDoneMsg{text: text, reload: true, usage: true}
	}
}

func (s *librarySection) restore() tea.Cmd {
	if s.view != viewTrash {
		return s.m.say("R restores from the Trash: open the Trash view first", true)
	}
	files := filesOf(s.targets())
	if len(files) == 0 {
		return nil
	}
	lb := s.lib()
	return func() tea.Msg {
		return each(files, func(it LibraryItem) error { return lb.RestoreLibraryFile(it.ID) }, "Restored")
	}
}

func (s *librarySection) forever(files []LibraryItem) tea.Cmd {
	lb := s.lib()
	return func() tea.Msg {
		return each(files, func(it LibraryItem) error { return lb.DeleteLibraryFileForever(it) }, "Deleted for good")
	}
}

func (s *librarySection) toggleFavorite() tea.Cmd {
	it, ok := s.current()
	if !ok {
		return nil
	}
	if it.IsFolder() {
		return s.m.say("Only files can be favorites", true)
	}
	if s.view == viewTrash {
		return s.m.say("Restore the file first; the Trash holds no favorites", true)
	}
	if it.Favorite || s.view == viewFavorites {
		return s.unfavorite(it)
	}
	return s.favorite(it)
}

func (s *librarySection) favorite(it LibraryItem) tea.Cmd {
	lb := s.lib()
	return func() tea.Msg {
		id, err := lb.FavoriteLibraryFile(it.ID)
		return libFavMsg{id: it.ID, name: it.Name, favID: id, on: true, err: err}
	}
}

func (s *librarySection) unfavorite(it LibraryItem) tea.Cmd {
	favID := firstOf(it.FavoriteID, s.favIDs[it.ID])
	if favID == "" {
		// the mark's id only comes with the Favorites list
		return s.m.say("Open the Favorites view once so the favorite can be removed, then try again", true)
	}
	lb := s.lib()
	return func() tea.Msg {
		err := lb.UnfavoriteLibraryFile(favID)
		return libFavMsg{id: it.ID, name: it.Name, on: false, err: err}
	}
}

func (s *librarySection) favorited(msg libFavMsg) tea.Cmd {
	if msg.err != nil {
		return s.fail(msg.err)
	}
	text := "Added to the Favorites: " + msg.name
	if msg.on {
		s.favIDs[msg.id] = msg.favID
	} else {
		delete(s.favIDs, msg.id)
		text = "Removed from the Favorites: " + msg.name
	}
	for i := range s.items {
		if s.items[i].ID != msg.id {
			continue
		}
		s.items[i].Favorite, s.items[i].FavoriteID = msg.on, msg.favID
		if !msg.on && s.view == viewFavorites {
			s.items = append(s.items[:i], s.items[i+1:]...)
			s.sel = max(0, min(s.sel, len(s.items)-1))
		}
		break
	}
	return s.m.say(text, false)
}

// --- changes by command ------------------------------------------------------------

func (s *librarySection) rename(name string) tea.Cmd {
	it, ok := s.current()
	if !ok {
		return s.m.say("Select a file to rename", true)
	}
	if it.IsFolder() {
		return s.m.say("Folders cannot be renamed here yet", true)
	}
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "/\\") {
		return s.m.say("A name cannot be empty or hold a slash", true)
	}
	if name == it.Name {
		return nil
	}
	lb := s.lib()
	return func() tea.Msg {
		err := lb.RenameLibraryFile(it.ID, name)
		return libDoneMsg{text: fmt.Sprintf("Renamed to %q", name), err: err, reload: true}
	}
}

func (s *librarySection) move(name string) tea.Cmd {
	files := filesOf(s.targets())
	if len(files) == 0 {
		return s.m.say("Select a file to move; folders cannot be moved here", true)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return s.m.say("Move to which folder? Tab lists them; / is the top, .. the parent", true)
	}
	var dest libFolder
	switch {
	case name == "/" || fold(name) == "library" || fold(name) == "top":
		if s.rootID == "" {
			return s.m.say("Open the top of the Library once first, then move to /", true)
		}
		dest = libFolder{s.rootID, "the top"}
	case name == "..":
		switch {
		case s.view != viewAll || len(s.path) == 0:
			return s.m.say("There is no parent folder here", true)
		case len(s.path) == 1:
			if s.rootID == "" {
				return s.m.say("Open the top of the Library once first, then move to ..", true)
			}
			dest = libFolder{s.rootID, "the top"}
		default:
			dest = s.path[len(s.path)-2]
		}
	default:
		f, err := s.findFolder(name)
		if err != nil {
			return s.m.fail(err)
		}
		dest = f
	}
	lb := s.lib()
	return func() tea.Msg {
		msg := each(files, func(it LibraryItem) error { return lb.MoveLibraryFile(it.ID, dest.id) }, "Moved to "+dest.name)
		return msg
	}
}

func (s *librarySection) mkdir(name string) tea.Cmd {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "/\\") {
		return s.m.say("A folder name cannot be empty or hold a slash", true)
	}
	if s.view != viewAll || s.search != "" {
		return s.m.say("Open the All view without a search to make a folder", true)
	}
	parent := ""
	if len(s.path) > 0 {
		parent = s.path[len(s.path)-1].id
	}
	lb := s.lib()
	return func() tea.Msg {
		_, err := lb.CreateLibraryFolder(name, parent)
		return libDoneMsg{text: fmt.Sprintf("Made the folder %q", name), err: err, reload: true, dirs: true}
	}
}

func (s *librarySection) upload(paths []string) tea.Cmd {
	if len(paths) == 0 {
		return s.m.say("Upload which files? Tab completes the path", true)
	}
	var full []string
	for _, p := range paths {
		p = expandPath(p)
		st, err := os.Stat(p)
		switch {
		case err != nil:
			return s.m.say(fmt.Sprintf("Cannot read %s", p), true)
		case st.IsDir():
			return s.m.say(p+" is a folder: upload files", true)
		case !st.Mode().IsRegular():
			return s.m.say(p+" is not a regular file", true)
		}
		full = append(full, p)
	}
	lb := s.lib()
	note := ""
	if len(s.path) > 0 {
		note = " (it lands at the top; m moves it)"
	}
	return func() tea.Msg {
		for i, p := range full {
			if err := lb.UploadToLibrary(p); err != nil {
				return libDoneMsg{err: fmt.Errorf("%s: %s (%d of %d uploaded)", filepath.Base(p), plainError(err), i, len(full)), reload: i > 0, usage: i > 0}
			}
		}
		text := "Uploaded " + filepath.Base(full[0])
		if len(full) > 1 {
			text = fmt.Sprintf("Uploaded %d files", len(full))
		}
		return libDoneMsg{text: text + note, reload: true, usage: true}
	}
}

// --- download ----------------------------------------------------------------------

// downloadDir is where d saves: the test's, $XDG_DOWNLOAD_DIR, ~/Downloads.
func (s *librarySection) downloadDir() string {
	if s.dlDir != "" {
		return s.dlDir
	}
	if d := strings.TrimSpace(os.ExpandEnv(os.Getenv("XDG_DOWNLOAD_DIR"))); d != "" {
		return d
	}
	return expandPath("~/Downloads")
}

// safeFileName is a name that stays inside the folder it is saved to.
func safeFileName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	name = strings.ReplaceAll(name, "\\", "_")
	name = filepath.Base(strings.TrimSpace(name))
	if name == "." || name == ".." || name == "/" || name == "" {
		return "download"
	}
	return name
}

// writeNew saves data as dir/name, or as "name (1).ext" and so on when the
// name is taken. It never overwrites: the file is created exclusively.
func writeNew(dir, name string, data []byte) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name = safeFileName(name)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem, ext = name, ""
	}
	for i := 0; i < 1000; i++ {
		try := name
		if i > 0 {
			try = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		p := filepath.Join(dir, try)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, werr := f.Write(data)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			os.Remove(p)
			return "", werr
		}
		return p, nil
	}
	return "", errors.New("too many files with this name")
}

// download saves the selected (or marked) files. to is empty for the
// downloads folder, a folder, or (for one file) the new file's path.
func (s *librarySection) download(to string) tea.Cmd {
	files := filesOf(s.targets())
	if len(files) == 0 {
		return s.m.say("Select a file to download; folders cannot be downloaded", true)
	}
	dir, name := s.downloadDir(), ""
	if to != "" {
		p := expandPath(to)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			dir = p
		} else if len(files) > 1 {
			return s.m.say("With several files, download PATH must be an existing folder", true)
		} else {
			dir, name = filepath.Dir(p), filepath.Base(p)
			if st, err := os.Stat(dir); err != nil || !st.IsDir() {
				return s.m.say("The folder "+dir+" does not exist", true)
			}
		}
	}
	lb := s.lib()
	return func() tea.Msg {
		var last string
		for i, it := range files {
			if it.FileID == "" {
				return libDoneMsg{err: fmt.Errorf("%s has no file to download (open it from the All view)", it.Name)}
			}
			data, err := lb.DownloadLibraryFile(it.FileID)
			if err != nil {
				return libDoneMsg{err: fmt.Errorf("%s: %s (%d of %d saved)", it.Name, plainError(err), i, len(files))}
			}
			p, err := writeNew(dir, firstOf(name, it.Name), data)
			if err != nil {
				return libDoneMsg{err: fmt.Errorf("could not save %s: %s", it.Name, plainError(err))}
			}
			last = p
		}
		if len(files) == 1 {
			return libDoneMsg{text: "Saved to " + last}
		}
		return libDoneMsg{text: fmt.Sprintf("Saved %d files to %s", len(files), dir)}
	}
}

// --- the ":library" command --------------------------------------------------------

func resolveSub(name string) (string, error) {
	var hits []string
	for _, c := range libSubs {
		if c.name == name {
			return name, nil
		}
		if strings.HasPrefix(c.name, name) {
			hits = append(hits, c.name)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return "", fmt.Errorf("there is no :library %s; tab lists them", name)
	}
	return "", fmt.Errorf("which one: %s?", strings.Join(hits, ", "))
}

func (s *librarySection) command(args []string, rest string) tea.Cmd {
	if len(args) == 0 {
		return s.m.say(":library takes a subcommand; tab lists them", true)
	}
	sub, err := resolveSub(args[0])
	if err != nil {
		return s.m.fail(err)
	}
	arg := strings.Join(args[1:], " ")
	switch sub {
	case "search":
		return s.setSearch(arg)
	case "view":
		for i, v := range libViews {
			if v.name == fold(arg) || (arg != "" && strings.HasPrefix(v.name, fold(arg)) && !strings.Contains(arg, " ")) {
				if i == s.view {
					return nil
				}
				return s.setView(i)
			}
		}
		return s.m.say("The views are: "+viewNames(), true)
	case "cd":
		return s.cd(arg)
	case "mkdir":
		return s.mkdir(arg)
	case "rename":
		return s.rename(arg)
	case "move":
		return s.move(arg)
	case "favorite", "unfavorite":
		it, ok := s.current()
		if !ok {
			return nil
		}
		if it.IsFolder() {
			return s.m.say("Only files can be favorites", true)
		}
		if sub == "favorite" {
			if it.Favorite || s.view == viewFavorites {
				return s.m.say(it.Name+" is a favorite already", true)
			}
			return s.favorite(it)
		}
		return s.unfavorite(it)
	case "trash":
		return s.askTrash()
	case "restore":
		return s.restore()
	case "forever":
		return s.askForever()
	case "upload":
		return s.upload(args[1:])
	case "download":
		return s.download(arg)
	case "usage":
		s.sayUsage = true
		return s.loadUsage()
	case "refresh":
		return tea.Batch(s.reload(), s.loadUsage(), s.loadDirs())
	}
	return nil
}

func viewNames() string {
	var n []string
	for _, v := range libViews {
		n = append(n, v.name)
	}
	return strings.Join(n, ", ")
}

func (s *librarySection) cd(name string) tea.Cmd {
	switch name {
	case "", "/":
		return s.top0()
	case "..":
		if s.view != viewAll || len(s.path) == 0 {
			return s.m.say("Already at the top", true)
		}
		return s.up()
	}
	for _, it := range s.items {
		if it.IsFolder() && fold(it.Name) == fold(name) {
			return s.openFolder(it)
		}
	}
	var starts []LibraryItem
	for _, it := range s.items {
		if it.IsFolder() && strings.HasPrefix(fold(it.Name), fold(name)) {
			starts = append(starts, it)
		}
	}
	switch len(starts) {
	case 1:
		return s.openFolder(starts[0])
	case 0:
		return s.m.say(fmt.Sprintf("There is no folder named %q here", name), true)
	}
	return s.m.say(fmt.Sprintf("%d folders start with %q; type more of the name", len(starts), name), true)
}

func dequote(word string) string {
	if v, err := cmdline.SplitArgs(word); err == nil && len(v) == 1 {
		return v[0]
	}
	return strings.Trim(word, `"'`)
}

func (s *librarySection) complete(args []string, word string) []cmdline.Suggestion {
	if len(args) == 0 {
		var opts []cmdline.Suggestion
		for _, c := range libSubs {
			opts = append(opts, cmdline.Suggestion{Insert: c.name, Label: c.name, Detail: c.help})
		}
		return cmdline.Match(opts, word)
	}
	sub, err := resolveSub(args[0])
	if err != nil {
		return nil
	}
	var opts []cmdline.Suggestion
	switch sub {
	case "view":
		for _, v := range libViews {
			opts = append(opts, cmdline.Suggestion{Insert: v.name, Label: v.name})
		}
	case "cd":
		opts = append(opts, cmdline.Suggestion{Insert: "..", Label: "..", Detail: "up"})
		for _, it := range s.items {
			if it.IsFolder() {
				opts = append(opts, cmdline.Suggestion{Insert: escapePath(it.Name), Label: it.Name, Detail: "folder"})
			}
		}
	case "move":
		opts = append(opts, cmdline.Suggestion{Insert: "/", Label: "/", Detail: "the top"})
		if s.view == viewAll && len(s.path) > 0 {
			opts = append(opts, cmdline.Suggestion{Insert: "..", Label: "..", Detail: "the parent"})
		}
		for _, f := range s.folderChoices() {
			opts = append(opts, cmdline.Suggestion{Insert: escapePath(f.name), Label: f.name, Detail: "folder"})
		}
	case "rename":
		if it, ok := s.current(); ok && !it.IsFolder() {
			opts = append(opts, cmdline.Suggestion{Insert: escapePath(it.Name), Label: it.Name, Detail: "this name"})
		}
	case "upload", "download":
		return completePath(dequote(word))
	}
	return cmdline.Match(opts, word)
}

// --- drawing -----------------------------------------------------------------------

func (s *librarySection) usageText() string {
	if !s.usageOK {
		if s.usageErr {
			return "Storage: unavailable"
		}
		return "Storage: loading..."
	}
	if s.usage.LimitBytes <= 0 {
		return "Storage: " + formatSize(s.usage.UsedBytes) + " used"
	}
	return fmt.Sprintf("Storage: %s of %s", formatSize(s.usage.UsedBytes), formatSize(s.usage.LimitBytes))
}

// usageBar is a bar of w cells filled by the share of the limit used.
func usageBar(u LibraryUsage, w int) (filled int) {
	if u.LimitBytes <= 0 || w <= 0 {
		return 0
	}
	filled = int(float64(w) * float64(u.UsedBytes) / float64(u.LimitBytes))
	if u.UsedBytes > 0 && filled == 0 {
		filled = 1
	}
	return max(0, min(w, filled))
}

func (s *librarySection) draw(cv *tk.Canvas, x, y, w, h int) {
	s.hits = s.hits[:0]
	if w < 20 || h < 4 {
		cv.Text(x+1, y, "Library", tk.Style{Bold: true}, max(0, w-2))
		return
	}
	mx, my, mw, mh := x, y, w, h
	if w < 90 || h < 17 {
		s.drawHeader(cv, x, y, w)
		my, mh = y+1, h-1
	} else {
		const lw = 24
		s.drawViews(cv, x, y, lw, h)
		mx, mw = x+lw, w-lw
	}
	s.drawMain(cv, mx, my, mw, mh)
}

// drawHeader is the views as a cycle, for narrow windows.
func (s *librarySection) drawHeader(cv *tk.Canvas, x, y, w int) {
	m := s.m
	accent := tk.Style{FG: m.theme.Accent(), Bold: true}
	label := fmt.Sprintf("‹ %s ›  %d/%d", libViews[s.view].label, s.view+1, len(libViews))
	n := cv.Text(x+1, y, label, accent, w-2)
	s.hits = append(s.hits, libHit{x: x + 1, y: y, w: n, h: 1, view: true, idx: -1})
	use := s.usageText()
	if uw := runewidth.StringWidth(use); w > n+uw+6 {
		cv.Text(x+w-uw-1, y, use, tk.Style{Faint: true}, uw)
	}
}

func (s *librarySection) drawViews(cv *tk.Canvas, x, y, w, h int) {
	m := s.m
	m.panel(cv, x, y, w, h, "Library", "", false)
	for i, v := range libViews {
		ly := y + 1 + i
		if ly >= y+h-1 {
			break
		}
		st := tk.Style{}
		text := "  " + v.label
		if i == s.view {
			st = tk.Style{FG: m.theme.Accent(), BG: m.theme.Sel(), Bold: true}
			cv.Fill(x+1, ly, w-2, 1, st)
			text = "▌ " + v.label
		}
		cv.Text(x+1, ly, text, st, w-2)
		s.hits = append(s.hits, libHit{x: x + 1, y: ly, w: w - 2, h: 1, view: true, idx: i})
	}
	uy := y + 1 + len(libViews) + 2
	if uy+2 >= y+h-1 {
		return
	}
	cv.Text(x+2, uy-1, "Storage", tk.Style{Bold: true, Faint: true}, w-4)
	cv.Text(x+2, uy, strings.TrimPrefix(s.usageText(), "Storage: "), tk.Style{Faint: true}, w-4)
	bw := w - 4
	filled := usageBar(s.usage, bw)
	if !s.usageOK {
		filled = 0
	}
	cv.Text(x+2, uy+1, strings.Repeat("━", filled), tk.Style{FG: m.theme.Accent()}, bw)
	cv.Text(x+2+filled, uy+1, strings.Repeat("─", bw-filled), tk.Style{Faint: true}, bw-filled)
}

func (s *librarySection) breadcrumb(w int) string {
	parts := []string{"Library"}
	if s.view == viewAll {
		for _, f := range s.path {
			parts = append(parts, f.name)
		}
	} else {
		parts = []string{libViews[s.view].label}
	}
	text := strings.Join(parts, " › ")
	if s.search != "" {
		text += "   search: " + s.search
	}
	if runewidth.StringWidth(text) > w {
		text = "…" + runewidth.TruncateLeft(text, runewidth.StringWidth(text)-w+1, "")
	}
	return text
}

func (s *librarySection) count() string {
	if len(s.items) == 0 {
		return ""
	}
	if s.more {
		return fmt.Sprintf("%d+", len(s.items))
	}
	return fmt.Sprintf("%d", len(s.items))
}

func (s *librarySection) drawMain(cv *tk.Canvas, x, y, w, h int) {
	m := s.m
	title := libViews[s.view].label
	if len(s.marked) > 0 {
		title += fmt.Sprintf(" · %d marked", len(s.marked))
	}
	m.panel(cv, x, y, w, h, title, s.count(), true)
	ix, iw := x+1, w-2
	inner := h - 2
	if iw < 10 || inner < 3 {
		return
	}
	cv.Text(ix+1, y+1, s.breadcrumb(iw-2), tk.Style{FG: m.theme.Accent()}, iw-2)
	dh := 0
	if inner >= 7 {
		dh = 2
		if s.expanded && inner >= 11 {
			dh = 4
		}
	}
	listY := y + 2
	listH := inner - 1 - dh
	if dh > 0 {
		listH--
	}
	s.rows = max(1, listH)
	s.drawRows(cv, ix, listY, iw, listH)
	if dh > 0 {
		cv.Text(ix, listY+listH, strings.Repeat("─", iw), tk.Style{FG: m.theme.Line()}, iw)
		s.drawDetails(cv, ix+1, listY+listH+1, iw-2, dh)
	}
}

func (s *librarySection) emptyText() string {
	switch {
	case s.loading:
		return "Loading..."
	case s.errText != "":
		return s.errText
	case s.search != "":
		return fmt.Sprintf("Nothing matches %q.", s.search)
	case s.view == viewTrash:
		return "Nothing in the Trash."
	case s.view == viewAll:
		return "This folder is empty."
	}
	return "Nothing here."
}

// libIcon is a simple glyph for what the item is.
func libIcon(it LibraryItem) string {
	switch {
	case it.IsFolder():
		return "▸"
	case it.Category == "image" || strings.HasPrefix(it.MIME, "image/"):
		return "▣"
	case it.Category == "pdf" || it.MIME == "application/pdf":
		return "▤"
	case it.Category == "text" || it.Category == "document" || strings.HasPrefix(it.MIME, "text/"):
		return "≡"
	}
	return "·"
}

func libType(it LibraryItem) string {
	switch {
	case it.IsFolder():
		return "Folder"
	case it.Ext != "":
		return strings.ToUpper(strings.TrimPrefix(it.Ext, "."))
	case it.Category != "":
		return it.Category
	}
	return "File"
}

func (s *librarySection) drawRows(cv *tk.Canvas, x, y, w, h int) {
	m := s.m
	if len(s.items) == 0 {
		msg := s.emptyText()
		cv.Text(x+max(0, (w-runewidth.StringWidth(msg))/2), y+h/2, msg, tk.Style{Faint: true}, w)
		return
	}
	s.sel = max(0, min(s.sel, len(s.items)-1))
	if s.sel < s.top {
		s.top = s.sel
	}
	if s.sel >= s.top+h {
		s.top = s.sel - h + 1
	}
	s.top = max(0, min(s.top, len(s.items)-h))
	const dateW = 7
	typeW, sizeW := 0, 0
	if w >= 60 {
		typeW = 9
	}
	if w >= 44 {
		sizeW = 8
	}
	dateX := x + w - 1 - dateW
	sizeX := dateX - 1 - sizeW
	typeX := sizeX - 1 - typeW
	nameEnd := typeX
	if sizeW == 0 {
		nameEnd = dateX
	} else if typeW == 0 {
		nameEnd = sizeX
	}
	nameX := x + 4
	nameW := max(1, nameEnd-nameX-1)
	right := func(st tk.Style, col, cw int, s string, y int) {
		cv.Text(col+max(0, cw-runewidth.StringWidth(s)), y, s, st, cw)
	}
	for row := 0; row < h && s.top+row < len(s.items); row++ {
		i := s.top + row
		it := s.items[i]
		ly := y + row
		st, faint := tk.Style{}, tk.Style{Faint: true}
		if i == s.sel {
			st = tk.Style{BG: m.theme.Accent(), FG: tk.ReadableOn(m.theme.Accent())}
			faint = st
			cv.Fill(x, ly, w, 1, st)
		}
		if s.marked[it.ID] {
			mk := tk.Style{FG: m.theme.Orange(), BG: st.BG}
			if i == s.sel {
				mk.FG = st.FG
			}
			cv.Text(x+1, ly, "●", mk, 1)
		}
		icon := st
		if it.IsFolder() && i != s.sel {
			icon = tk.Style{FG: m.theme.Accent()}
		}
		cv.Text(x+2, ly, libIcon(it), icon, 1)
		nst := st
		if it.IsFolder() {
			nst.Bold = true
		}
		drawn, _ := visualFit(strings.TrimSpace(it.Name), nameW)
		drawRunes(cv, nameX, ly, drawn, nst)
		if typeW > 0 {
			cv.Text(typeX, ly, libType(it), faint, typeW)
		}
		if sizeW > 0 && !it.IsFolder() {
			right(faint, sizeX, sizeW, formatSize(it.Size), ly)
		}
		right(faint, dateX, dateW, dateLabel(it.Updated), ly)
		s.hits = append(s.hits, libHit{x: x, y: ly, w: w, h: 1, idx: i})
	}
	if s.more && s.top+h >= len(s.items) {
		cv.TextRight(x, y+h-1, w-1, "↓ more", tk.Style{Faint: true})
	}
}

func (s *librarySection) chatTitle(id string) string {
	for _, c := range s.m.convs {
		if c.ID == id && strings.TrimSpace(c.Title) != "" {
			return fmt.Sprintf("%q", c.Title)
		}
	}
	return "a chat (c opens it)"
}

// details are the lines for the selected item: name, then facts, then (when
// expanded) dates and state.
func (s *librarySection) details(it LibraryItem) []string {
	var facts []string
	if it.IsFolder() {
		facts = append(facts, "Folder")
	} else {
		facts = append(facts, formatSize(it.Size))
		if it.MIME != "" {
			facts = append(facts, it.MIME)
		}
		if it.Category != "" {
			facts = append(facts, it.Category)
		}
	}
	if !it.Updated.IsZero() {
		facts = append(facts, "updated "+it.Updated.Local().Format("2 Jan 2006 15:04"))
	}
	lines := []string{it.Name, strings.Join(facts, " · ")}
	var more []string
	if !it.Created.IsZero() {
		more = append(more, "created "+it.Created.Local().Format("2 Jan 2006 15:04"))
	}
	if it.Favorite {
		more = append(more, "favorite")
	}
	if it.Trashed {
		more = append(more, "in the Trash")
	}
	lines = append(lines, strings.Join(more, " · "))
	if it.ChatID != "" {
		lines = append(lines, "from chat "+s.chatTitle(it.ChatID))
	} else {
		lines = append(lines, "")
	}
	return lines
}

func (s *librarySection) drawDetails(cv *tk.Canvas, x, y, w, h int) {
	it, ok := s.current()
	if !ok {
		return
	}
	lines := s.details(it)
	// the short form shows the chat on the facts line, when there is room
	if h < 4 && it.ChatID != "" {
		lines[1] += " · from chat " + s.chatTitle(it.ChatID)
	}
	for i := 0; i < h && i < len(lines); i++ {
		st := tk.Style{Faint: i > 0}
		if i == 0 {
			st.Bold = true
		}
		drawn, _ := visualFit(lines[i], w)
		drawRunes(cv, x, y+i, drawn, st)
	}
}

// --- the mouse ---------------------------------------------------------------------

func (s *librarySection) mouse(msg tea.MouseMsg) tea.Cmd {
	switch {
	case msg.Button == tea.MouseButtonWheelDown:
		return s.moveSel(3)
	case msg.Button == tea.MouseButtonWheelUp:
		return s.moveSel(-3)
	case msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft:
		return nil
	}
	for _, h := range s.hits {
		if msg.X < h.x || msg.X >= h.x+h.w || msg.Y < h.y || msg.Y >= h.y+h.h {
			continue
		}
		switch {
		case h.view && h.idx < 0:
			return s.setView(s.view + 1)
		case h.view:
			return s.setView(h.idx)
		case h.idx == s.sel:
			if it, ok := s.current(); ok && it.IsFolder() {
				return s.openFolder(it)
			}
			s.expanded = !s.expanded
		default:
			s.sel, s.expanded = h.idx, false
			return s.pageIfNeeded()
		}
		return nil
	}
	return nil
}

// --- help --------------------------------------------------------------------------

func (s *librarySection) helpRows() [][2]string {
	return [][2]string{
		{"#", "Library"},
		{"j k  gg  G", "move; ctrl+d and ctrl+u by half a page; more files load as you near the end"},
		{"[ ]  tab", "previous or next view: All, Favorites, Images, Documents, Spreadsheets, Presentations, PDFs, Uploaded, Generated, Trash"},
		{"enter  l", "open a folder; on a file, show or hide its details"},
		{"backspace  h", "go up a folder, or leave the search"},
		{"/  esc", "search by name (in this folder); esc leaves the search"},
		{"r", "rename the file (the command line opens with its name)"},
		{"m", "move the file (or the marked ones) to a folder; tab lists the folders"},
		{"F", "make a new folder here"},
		{"*", "add the file to the Favorites, or take it off"},
		{"v  space", "mark a file for a batch; x, m, d and R then work on all the marked"},
		{"x", "move the file (or the marked ones) to the Trash; asks first, kept 30 days"},
		{"R  X", "in the Trash: restore, or delete for good (asks, cannot be undone)"},
		{"D", "delete the selected folder with everything in it, for good (asks)"},
		{"u", "upload files from this computer (the command line opens; tab completes)"},
		{"d", "save the file to your Downloads folder, never over an existing file"},
		{"c", "open the chat the file came from"},
		{"ctrl+r", "load the list again"},
		{":library SUB", "search, view, cd, mkdir, rename, move, favorite, unfavorite, trash, restore, forever, upload, download, usage, refresh"},
	}
}
