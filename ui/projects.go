package ui

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	"gitlab.com/koushamad/tuikit/cmdline"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// The Projects screen: the projects in a rounded panel on the left, the
// selected one on the right in three views (Overview, Sources, Chats). The
// list loads once and is kept across tab switches; a project's detail loads
// when it is opened (never while only moving over the list, to spare
// ChatGPT's request limit). Every backend call is a tea.Cmd returning one of
// the proj*Msg types below.

const (
	viewOverview = iota
	viewSources
	viewChats
	nProjectViews
)

var projectViewNames = [nProjectViews]string{"Overview", "Sources", "Chats"}

// projectsSection is the Projects screen.
type projectsSection struct {
	m *window
	// edit opens text in the editor; the window's own in production, a
	// stand-in in tests.
	edit func(initial, ext string, done func(text string, changed bool, err error) tea.Msg) tea.Cmd

	items    []Project
	loaded   bool
	loading  bool
	loadFail bool
	listGen  int
	wantID   string // a project to select and open when the list arrives

	sel, top  int // selection and first row, in the visible list
	filter    string
	filtering bool

	detailFocus bool
	view        int
	detail      ProjectDetail
	detailID    string // the project being opened or open
	detailBusy  bool
	after       func() tea.Cmd // runs when the open project's detail arrives

	ovTop, ovMax int
	srcSel       int
	srcTop       int

	chats        []Conversation
	chatsNext    string
	chatsLoaded  bool
	chatsLoading bool
	chatsGen     int
	chatSel      int
	chatTop      int

	bodyH int // rows of a panel's inside, from the last draw
}

func newProjectsSection(m *window) section {
	return &projectsSection{m: m, edit: m.editInEditor}
}

// --- messages ---------------------------------------------------------------------

type projListMsg struct {
	gen   int
	items []Project
	err   error
}

type projDetailMsg struct {
	id  string
	d   ProjectDetail
	err error
}

type projChatsMsg struct {
	id    string
	gen   int
	first bool
	chats []Conversation
	next  string
	err   error
}

// projDoneMsg is the end of a change. kind says what to update locally.
type projDoneMsg struct {
	kind string // "update" | "create" | "delete" | "sources"
	id   string
	note string
	edit ProjectEdit
	proj Project
	err  error
}

// projEditMsg is the end of an editor session. kind is "instructions" or "source".
type projEditMsg struct {
	kind, id, title string
	text            string
	changed         bool
	err             error
}

// --- the list ----------------------------------------------------------------------

func (s *projectsSection) backend() Projector {
	p, _ := s.m.b.(Projector)
	return p
}

// visible is the indexes of the projects the filter lets through.
func (s *projectsSection) visible() []int {
	q := fold(s.filter)
	out := make([]int, 0, len(s.items))
	for i, p := range s.items {
		if q == "" || strings.Contains(fold(p.Name), q) {
			out = append(out, i)
		}
	}
	return out
}

// cur is the selected project, as the list knows it, with what the opened
// detail adds when it is the same project.
func (s *projectsSection) cur() (Project, bool) {
	v := s.visible()
	if len(v) == 0 {
		return Project{}, false
	}
	p := s.items[v[max(0, min(s.sel, len(v)-1))]]
	if s.detail.ID == p.ID && s.detail.ID != "" {
		p = s.detail.Project
	}
	return p, true
}

func (s *projectsSection) opened(p Project) bool { return s.detail.ID == p.ID && s.detail.ID != "" }

func (s *projectsSection) selectID(id string) {
	s.filter, s.filtering = "", false
	for i, p := range s.items {
		if p.ID == id {
			s.sel = i
			return
		}
	}
}

func (s *projectsSection) enter() tea.Cmd {
	if s.loaded || s.loading {
		return nil
	}
	return s.reload()
}

// reload loads the list again; an opened project's detail and chats follow.
func (s *projectsSection) reload() tea.Cmd {
	b := s.backend()
	if b == nil {
		return nil
	}
	s.listGen++
	gen := s.listGen
	s.loading = true
	cmds := []tea.Cmd{func() tea.Msg {
		items, err := b.Projects()
		return projListMsg{gen: gen, items: items, err: err}
	}}
	if s.detailID != "" {
		cmds = append(cmds, s.loadDetail(s.detailID))
		if s.chatsLoaded {
			cmds = append(cmds, s.loadChats(true))
		}
	}
	return tea.Batch(cmds...)
}

func (s *projectsSection) loadDetail(id string) tea.Cmd {
	b := s.backend()
	s.detailBusy = true
	return func() tea.Msg {
		d, err := b.Project(id)
		return projDetailMsg{id: id, d: d, err: err}
	}
}

// loadChats fetches the first page (first) or the one after the last.
func (s *projectsSection) loadChats(first bool) tea.Cmd {
	b := s.backend()
	id := s.detailID
	if b == nil || id == "" || s.chatsLoading && !first {
		return nil
	}
	cursor := ""
	if first {
		s.chatsGen++
	} else {
		if s.chatsNext == "" {
			return nil
		}
		cursor = s.chatsNext
	}
	s.chatsLoading = true
	gen := s.chatsGen
	return func() tea.Msg {
		chats, next, err := b.ProjectChats(id, cursor)
		return projChatsMsg{id: id, gen: gen, first: first, chats: chats, next: next, err: err}
	}
}

// open shows the selected project's detail.
func (s *projectsSection) open() tea.Cmd {
	p, ok := s.cur()
	if !ok {
		return nil
	}
	s.detailFocus = true
	if s.detailID == p.ID {
		return s.viewChanged()
	}
	s.detailID = p.ID
	s.detail = ProjectDetail{}
	s.ovTop, s.srcSel, s.srcTop = 0, 0, 0
	s.chats, s.chatsNext, s.chatsLoaded, s.chatsLoading = nil, "", false, false
	s.chatSel, s.chatTop = 0, 0
	s.chatsGen++
	cmds := []tea.Cmd{s.loadDetail(p.ID)}
	if s.view == viewChats {
		cmds = append(cmds, s.loadChats(true))
	}
	return tea.Batch(cmds...)
}

func (s *projectsSection) setView(v int) tea.Cmd {
	s.view = (v%nProjectViews + nProjectViews) % nProjectViews
	if !s.detailFocus {
		return s.open()
	}
	return s.viewChanged()
}

// viewChanged loads what the shown view needs the first time.
func (s *projectsSection) viewChanged() tea.Cmd {
	if s.view == viewChats && !s.chatsLoaded && !s.chatsLoading {
		return s.loadChats(true)
	}
	return nil
}

// --- results -----------------------------------------------------------------------

func (s *projectsSection) handle(msg tea.Msg) (tea.Cmd, bool) {
	m := s.m
	switch v := msg.(type) {
	case projListMsg:
		if v.gen != s.listGen {
			return nil, true
		}
		s.loading = false
		if v.err != nil {
			s.loadFail = !s.loaded
			return m.fail(v.err), true
		}
		s.loadFail, s.loaded = false, true
		keep := ""
		if p, ok := s.curListed(); ok {
			keep = p.ID
		}
		s.items = v.items
		if s.detailID != "" && !s.has(s.detailID) {
			s.closeDetail()
		}
		switch {
		case s.wantID != "":
			id := s.wantID
			s.wantID = ""
			if s.has(id) {
				s.selectID(id)
				return s.open(), true
			}
		case keep != "":
			s.reselect(keep)
		}
		s.clamp()
		return nil, true
	case projDetailMsg:
		if v.id != s.detailID {
			return nil, true
		}
		s.detailBusy = false
		if v.err != nil {
			s.closeDetail()
			return m.fail(v.err), true
		}
		s.detail = v.d
		if v.d.ID == "" {
			s.detail.ID = v.id
		}
		s.srcSel = max(0, min(s.srcSel, len(s.detail.Sources)-1))
		if f := s.after; f != nil {
			s.after = nil
			return f(), true
		}
		return nil, true
	case projChatsMsg:
		if v.id != s.detailID || v.gen != s.chatsGen {
			return nil, true
		}
		s.chatsLoading = false
		if v.err != nil {
			return m.fail(v.err), true
		}
		if v.first {
			s.chats = v.chats
			s.chatSel, s.chatTop = 0, 0
		} else {
			s.chats = append(s.chats, v.chats...)
		}
		s.chatsLoaded, s.chatsNext = true, v.next
		return s.pageChats(), true
	case projDoneMsg:
		return s.done(v), true
	case projEditMsg:
		return s.edited(v), true
	}
	return nil, false
}

// curListed is the selected project of the list itself.
func (s *projectsSection) curListed() (Project, bool) {
	v := s.visible()
	if len(v) == 0 {
		return Project{}, false
	}
	return s.items[v[max(0, min(s.sel, len(v)-1))]], true
}

func (s *projectsSection) has(id string) bool {
	for _, p := range s.items {
		if p.ID == id {
			return true
		}
	}
	return false
}

// reselect keeps the selection on a project after the list changed.
func (s *projectsSection) reselect(id string) {
	for n, i := range s.visible() {
		if s.items[i].ID == id {
			s.sel = n
			return
		}
	}
}

func (s *projectsSection) clamp() {
	v := s.visible()
	s.sel = max(0, min(s.sel, len(v)-1))
	if s.sel < s.top {
		s.top = s.sel
	}
	s.top = max(0, s.top)
}

func (s *projectsSection) closeDetail() {
	s.detail, s.detailID, s.detailFocus, s.detailBusy = ProjectDetail{}, "", false, false
	s.chats, s.chatsNext, s.chatsLoaded, s.chatsLoading = nil, "", false, false
	s.after = nil
	s.chatsGen++
}

// done applies a finished change.
func (s *projectsSection) done(v projDoneMsg) tea.Cmd {
	m := s.m
	if v.err != nil {
		return m.fail(v.err)
	}
	switch v.kind {
	case "update":
		for i := range s.items {
			if s.items[i].ID == v.id {
				applyProjectEdit(&s.items[i], v.edit, v.proj)
			}
		}
		if s.detail.ID == v.id {
			applyProjectEdit(&s.detail.Project, v.edit, v.proj)
		}
	case "create":
		s.wantID = v.proj.ID
		return tea.Batch(m.say(v.note, false), s.reload())
	case "delete":
		for i, p := range s.items {
			if p.ID == v.id {
				s.items = append(s.items[:i:i], s.items[i+1:]...)
				break
			}
		}
		if s.detailID == v.id {
			s.closeDetail()
		}
		s.clamp()
	case "sources":
		if s.detailID == v.id {
			return tea.Batch(m.say(v.note, false), s.loadDetail(v.id))
		}
	}
	return m.say(v.note, false)
}

func applyProjectEdit(p *Project, e ProjectEdit, got Project) {
	if e.Name != nil {
		p.Name = *e.Name
	}
	if e.Instructions != nil {
		p.Instructions = *e.Instructions
	}
	if e.ProjectOnlyMemory != nil {
		p.ProjectOnlyMemory = *e.ProjectOnlyMemory
	}
	if !got.Updated.IsZero() {
		p.Updated = got.Updated
	}
}

// edited takes what the editor returned.
func (s *projectsSection) edited(v projEditMsg) tea.Cmd {
	m := s.m
	if v.err != nil {
		return m.fail(v.err)
	}
	switch v.kind {
	case "instructions":
		if !v.changed {
			return m.say("No changes", false)
		}
		return s.update(v.id, ProjectEdit{Instructions: &v.text}, "Instructions saved")
	case "source":
		if strings.TrimSpace(v.text) == "" {
			return m.say("Nothing was added: the text was empty.", true)
		}
		return s.addText(v.id, v.title, v.text)
	}
	return nil
}

// --- changes -----------------------------------------------------------------------

func (s *projectsSection) update(id string, e ProjectEdit, note string) tea.Cmd {
	b := s.backend()
	return tea.Batch(s.m.say("Saving...", false), func() tea.Msg {
		p, err := b.UpdateProject(id, e)
		return projDoneMsg{kind: "update", id: id, note: note, edit: e, proj: p, err: err}
	})
}

func (s *projectsSection) create(name string) tea.Cmd {
	b := s.backend()
	name = strings.TrimSpace(name)
	if name == "" {
		return s.m.say("Project names cannot be empty.", true)
	}
	return tea.Batch(s.m.say("Making the project...", false), func() tea.Msg {
		p, err := b.CreateProject(name, "", false)
		return projDoneMsg{kind: "create", id: p.ID, note: "Project " + quoteName(name) + " made", proj: p, err: err}
	})
}

func (s *projectsSection) addText(id, title, text string) tea.Cmd {
	b := s.backend()
	return tea.Batch(s.m.say("Adding the text...", false), func() tea.Msg {
		err := b.AddProjectText(id, title, text)
		return projDoneMsg{kind: "sources", id: id, note: "Added the text " + quoteName(title) + " as a source", err: err}
	})
}

func (s *projectsSection) addFiles(id string, paths []string) tea.Cmd {
	b := s.backend()
	return tea.Batch(s.m.say("Adding to the sources...", false), func() tea.Msg {
		n := 0
		for _, p := range paths {
			if err := b.AddProjectFile(id, p); err != nil {
				note := ""
				if n > 0 {
					note = fmt.Sprintf("Added %d, then it stopped", n)
				}
				return projDoneMsg{kind: "sources", id: id, note: note, err: err}
			}
			n++
		}
		note := "Added 1 source"
		if n != 1 {
			note = fmt.Sprintf("Added %d sources", n)
		}
		return projDoneMsg{kind: "sources", id: id, note: note}
	})
}

func (s *projectsSection) removeSource(id string, f ProjectFile) tea.Cmd {
	b := s.backend()
	return func() tea.Msg {
		err := b.RemoveProjectSource(id, f.ID)
		return projDoneMsg{kind: "sources", id: id, note: "Removed " + quoteName(f.Name), err: err}
	}
}

func (s *projectsSection) deleteProject(p Project) tea.Cmd {
	b := s.backend()
	return func() tea.Msg {
		err := b.DeleteProject(p.ID)
		return projDoneMsg{kind: "delete", id: p.ID, note: "Deleted project " + quoteName(p.Name), err: err}
	}
}

// askDelete asks, in the strongest words, before deleting.
func (s *projectsSection) askDelete() tea.Cmd {
	p, ok := s.cur()
	if !ok {
		return s.m.say("There is no project to delete.", true)
	}
	s.m.ask = &confirm{
		text: "Delete " + quoteName(p.Name) + " and ALL its chats for good? This cannot be undone. y/n",
		no:   "Nothing was deleted",
		yes:  func() tea.Cmd { return s.deleteProject(p) },
	}
	return nil
}

// toggleMemory asks, then switches between shared and project-only memory.
func (s *projectsSection) toggleMemory() tea.Cmd {
	p, ok := s.cur()
	if !ok {
		return s.m.say("There is no project selected.", true)
	}
	return s.askMemory(p, !p.ProjectOnlyMemory)
}

func (s *projectsSection) askMemory(p Project, only bool) tea.Cmd {
	text, no := "Share this project's memory with your other chats again? y/n", "Memory stays project-only"
	if only {
		text, no = "Make the memory project-only? Chats outside it will no longer see what it remembers, and it will not see theirs. y/n", "Memory stays shared"
	}
	s.m.ask = &confirm{
		text: text, no: no,
		yes: func() tea.Cmd {
			note := "Memory is now shared with your other chats"
			if only {
				note = "Memory is now project-only"
			}
			return s.update(p.ID, ProjectEdit{ProjectOnlyMemory: &only}, note)
		},
	}
	return nil
}

// editInstructions opens the instructions in the editor. They come with the
// project's detail, so an unopened project is opened first.
func (s *projectsSection) editInstructions() tea.Cmd {
	p, ok := s.cur()
	if !ok {
		return s.m.say("There is no project selected.", true)
	}
	if !s.opened(p) {
		cmd := s.open()
		s.after = s.editInstructions
		return cmd
	}
	return s.edit(p.Instructions, ".md", func(text string, changed bool, err error) tea.Msg {
		text = strings.TrimRight(text, " \t\r\n")
		return projEditMsg{kind: "instructions", id: p.ID, text: text,
			changed: err == nil && changed && text != strings.TrimRight(p.Instructions, " \t\r\n"), err: err}
	})
}

// editSourceText opens the editor for a pasted text source called title.
func (s *projectsSection) editSourceText(p Project, title string) tea.Cmd {
	return s.edit("", ".txt", func(text string, changed bool, err error) tea.Msg {
		return projEditMsg{kind: "source", id: p.ID, title: title, text: text, changed: changed, err: err}
	})
}

func (s *projectsSection) askRemoveSource(f ProjectFile) tea.Cmd {
	p, _ := s.cur()
	s.m.ask = &confirm{
		text: "Remove the source " + quoteName(f.Name) + " from this project? y/n",
		no:   "The source stays",
		yes:  func() tea.Cmd { return s.removeSource(p.ID, f) },
	}
	return nil
}

// --- keys --------------------------------------------------------------------------

func (s *projectsSection) capturing() bool { return s.filtering }

func (s *projectsSection) key(k tea.KeyMsg) tea.Cmd {
	m := s.m
	if s.filtering {
		return s.filterKey(k)
	}
	key := k.String()
	switch key {
	case "q":
		return m.say(quitHint, false)
	case "r":
		return tea.Batch(m.say("Loading the projects...", false), s.reload())
	case "n":
		m.openCmdline("project new ")
		return nil
	case "/":
		s.detailFocus, s.filtering = false, true
		s.sel, s.top = 0, 0
		return nil
	case "e":
		if p, ok := s.cur(); ok {
			m.openCmdline("project rename " + p.Name)
		}
		return nil
	case "i":
		return s.editInstructions()
	case "m":
		return s.toggleMemory()
	case "c":
		return s.newChat()
	case "a":
		if _, ok := s.cur(); !ok {
			return m.say("There is no project selected.", true)
		}
		m.openCmdline("project source add ")
		return nil
	case "t":
		if _, ok := s.cur(); !ok {
			return m.say("There is no project selected.", true)
		}
		m.openCmdline("project source text ")
		return m.say("Type a title (in quotes if it has spaces) and press Enter; the editor opens for the text", false)
	case "x":
		return s.removeKey()
	case "D":
		return s.askDelete()
	case "1", "2", "3":
		return s.setView(int(key[0] - '1'))
	}
	if s.detailFocus {
		switch key {
		case "esc", "backspace":
			s.detailFocus = false
			return nil
		case "h", "left", "shift+tab":
			return s.setView(s.view - 1)
		case "l", "right", "tab":
			return s.setView(s.view + 1)
		case "enter":
			if s.view == viewChats && s.chatSel < len(s.chats) {
				return m.openChatFromSection(s.chats[s.chatSel].ID)
			}
			return nil
		}
	} else {
		switch key {
		case "esc":
			if s.filter != "" {
				s.filter, s.sel, s.top = "", 0, 0
			}
			return nil
		case "enter", "l", "right":
			return s.open()
		}
	}
	return s.moveKey(key)
}

// moveKey is the vim movement keys over whatever is shown.
func (s *projectsSection) moveKey(key string) tea.Cmd {
	half := max(1, s.rows()/2)
	switch key {
	case "j", "down", "ctrl+n":
		return s.move(1)
	case "k", "up", "ctrl+p":
		return s.move(-1)
	case "ctrl+d", "pgdown":
		return s.move(half)
	case "ctrl+u", "pgup":
		return s.move(-half)
	case "g", "home":
		return s.move(-1 << 20)
	case "G", "end":
		return s.move(1 << 20)
	}
	return nil
}

func (s *projectsSection) rows() int {
	if s.bodyH > 0 {
		return s.bodyH
	}
	return max(1, s.m.h-4)
}

// move goes d rows in the pane in use; the chats page in as the end nears.
func (s *projectsSection) move(d int) tea.Cmd {
	switch {
	case !s.detailFocus:
		s.sel += d
		s.clamp()
	case s.view == viewOverview:
		s.ovTop = max(0, min(s.ovTop+d, s.ovMax))
	case s.view == viewSources:
		s.srcSel = max(0, min(s.srcSel+d, len(s.detail.Sources)-1))
	case s.view == viewChats:
		s.chatSel = max(0, min(s.chatSel+d, len(s.chats)-1))
		return s.pageChats()
	}
	return nil
}

// pageChats asks for the next page of chats when the selection is near the end.
func (s *projectsSection) pageChats() tea.Cmd {
	if s.chatsNext != "" && !s.chatsLoading && s.chatSel >= len(s.chats)-3 {
		return s.loadChats(false)
	}
	return nil
}

func (s *projectsSection) filterKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc", "ctrl+c":
		s.filtering, s.filter, s.sel, s.top = false, "", 0, 0
	case "enter":
		s.filtering = false
		return s.open()
	case "down", "ctrl+n":
		s.sel++
		s.clamp()
	case "up", "ctrl+p":
		s.sel--
		s.clamp()
	case "backspace":
		if r := []rune(s.filter); len(r) > 0 {
			s.filter = string(r[:len(r)-1])
		} else {
			s.filtering = false
		}
		s.sel, s.top = 0, 0
	case "ctrl+u":
		s.filter, s.sel, s.top = "", 0, 0
	default:
		switch k.Type {
		case tea.KeySpace:
			s.filter += " "
		case tea.KeyRunes:
			s.filter += string(k.Runes)
		default:
			return nil
		}
		s.sel, s.top = 0, 0
	}
	return nil
}

func (s *projectsSection) newChat() tea.Cmd {
	p, ok := s.cur()
	if !ok {
		return s.m.say("There is no project selected.", true)
	}
	return s.m.newProjectChat(p.ID, p.Name)
}

// removeKey is x: it removes the selected source, after a question.
func (s *projectsSection) removeKey() tea.Cmd {
	p, ok := s.cur()
	if !ok {
		return nil
	}
	if !s.detailFocus || s.view != viewSources || !s.opened(p) {
		return s.m.say("Open a project and press 2 for its sources, then x removes the selected one.", true)
	}
	if s.srcSel >= len(s.detail.Sources) {
		return s.m.say("There is no source to remove.", true)
	}
	return s.askRemoveSource(s.detail.Sources[s.srcSel])
}

// --- the mouse ---------------------------------------------------------------------

func (s *projectsSection) mouse(msg tea.MouseMsg) tea.Cmd {
	m := s.m
	at := m.hitAt(msg.X, msg.Y)
	if at == nil {
		return nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelDown, tea.MouseButtonWheelUp:
		d := 3
		if msg.Button == tea.MouseButtonWheelUp {
			d = -3
		}
		overList := at.kind == hitConv || at.kind == hitList
		if !m.narrow() && overList == s.detailFocus {
			return nil // the wheel moves the pane in use, when the pointer is over it
		}
		return s.move(d)
	}
	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft || m.ask != nil {
		return nil
	}
	s.filtering = false
	switch at.kind {
	case hitConv:
		s.sel = at.index
		s.clamp()
		return s.open()
	case hitAction:
		return s.setView(at.index)
	case hitMessage:
		switch s.view {
		case viewSources:
			s.srcSel = at.index
		case viewChats:
			s.chatSel = at.index
			if at.index < len(s.chats) {
				return m.openChatFromSection(s.chats[at.index].ID)
			}
		}
	}
	return nil
}

// --- the ":project" command -----------------------------------------------------------

var projectSubs = []struct{ name, args, help string }{
	{"new", "NAME", "make a project"},
	{"open", "NAME", "open a project"},
	{"rename", "NAME", "give the selected project a new name"},
	{"instructions", "[TEXT]", "set the instructions; alone, edit them in your editor"},
	{"memory", "shared|project", "share the memory with other chats, or keep it in the project"},
	{"delete", "", "delete the selected project with all its chats; asks first"},
	{"chat", "", "start a new chat in the selected project"},
	{"source", "add|text|rm ...", "add files or text to the sources, or remove one"},
	{"refresh", "", "load the projects again"},
}

func (s *projectsSection) subName(word string) string {
	word = strings.ToLower(word)
	var hits []string
	for _, c := range projectSubs {
		if c.name == word {
			return word
		}
		if strings.HasPrefix(c.name, word) {
			hits = append(hits, c.name)
		}
	}
	if len(hits) == 1 {
		return hits[0]
	}
	return word
}

// restAfter is rest without its first n words.
func restAfter(rest string, n int) string {
	rest = strings.TrimSpace(rest)
	for i := 0; i < n; i++ {
		j := strings.IndexAny(rest, " \t")
		if j < 0 {
			return ""
		}
		rest = strings.TrimSpace(rest[j:])
	}
	return rest
}

func (s *projectsSection) command(args []string, rest string) tea.Cmd {
	m := s.m
	if len(args) == 0 {
		return m.say(":project needs a subcommand: new, open, rename, instructions, memory, delete, chat, source, refresh", true)
	}
	arg := strings.Trim(restAfter(rest, 1), `"'`)
	switch s.subName(args[0]) {
	case "new":
		return s.create(arg)
	case "open":
		if arg == "" {
			return m.say(":project open needs a project name; tab lists them", true)
		}
		p, err := s.find(arg)
		if err != nil {
			return m.fail(err)
		}
		s.selectID(p.ID)
		return s.open()
	case "rename":
		p, ok := s.cur()
		if !ok {
			return m.say("There is no project selected.", true)
		}
		if arg == "" {
			return m.say("Project names cannot be empty.", true)
		}
		return s.update(p.ID, ProjectEdit{Name: &arg}, "Renamed to "+quoteName(arg))
	case "instructions":
		if text := restAfter(rest, 1); text != "" {
			p, ok := s.cur()
			if !ok {
				return m.say("There is no project selected.", true)
			}
			return s.update(p.ID, ProjectEdit{Instructions: &text}, "Instructions saved")
		}
		return s.editInstructions()
	case "memory":
		p, ok := s.cur()
		if !ok {
			return m.say("There is no project selected.", true)
		}
		var only bool
		switch strings.ToLower(arg) {
		case "shared", "default", "global":
			only = false
		case "project", "project-only", "only":
			only = true
		default:
			return m.say(":project memory takes shared or project", true)
		}
		if p.ProjectOnlyMemory == only {
			return m.say("Memory is already "+memoryWord(only), false)
		}
		return s.askMemory(p, only)
	case "delete":
		return s.askDelete()
	case "chat":
		return s.newChat()
	case "refresh":
		return tea.Batch(m.say("Loading the projects...", false), s.reload())
	case "source":
		return s.sourceCommand(args[1:])
	}
	return m.say(fmt.Sprintf("Unknown project command %q; tab lists them", args[0]), true)
}

func memoryWord(only bool) string {
	if only {
		return "project-only"
	}
	return "shared"
}

func (s *projectsSection) sourceCommand(args []string) tea.Cmd {
	m := s.m
	p, ok := s.cur()
	if !ok {
		return m.say("There is no project selected.", true)
	}
	if len(args) == 0 {
		return m.say(":project source takes add PATH..., text TITLE [TEXT] or rm N|NAME", true)
	}
	switch strings.ToLower(args[0]) {
	case "add":
		if len(args) < 2 {
			return m.say(":project source add needs the path of a file; tab completes it", true)
		}
		var paths []string
		for _, a := range args[1:] {
			path := expandPath(a)
			info, err := os.Stat(path)
			switch {
			case err != nil:
				return m.say("There is no file "+quoteName(a)+".", true)
			case info.IsDir():
				return m.say(quoteName(a)+" is a folder; add the files in it one by one.", true)
			}
			paths = append(paths, path)
		}
		return s.addFiles(p.ID, paths)
	case "text":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return m.say(":project source text needs a title, as :project source text notes", true)
		}
		title := strings.TrimSpace(args[1])
		if text := strings.Join(args[2:], " "); strings.TrimSpace(text) != "" {
			return s.addText(p.ID, title, text)
		}
		return s.editSourceText(p, title)
	case "rm", "remove":
		if !s.opened(p) {
			return m.say("Open the project first (Enter), then remove one of its sources.", true)
		}
		if len(args) < 2 {
			return m.say(":project source rm needs the number or the name of a source; tab lists them", true)
		}
		f, err := s.findSource(strings.Join(args[1:], " "))
		if err != nil {
			return m.fail(err)
		}
		return s.askRemoveSource(f)
	}
	return m.say(fmt.Sprintf("Unknown source command %q: use add, text or rm", args[0]), true)
}

// find is the project with this name: the same name first, then the only
// one that contains it.
func (s *projectsSection) find(name string) (Project, error) {
	q := fold(name)
	for _, p := range s.items {
		if fold(p.Name) == q {
			return p, nil
		}
	}
	var hits []Project
	for _, p := range s.items {
		if strings.Contains(fold(p.Name), q) {
			hits = append(hits, p)
		}
	}
	switch len(hits) {
	case 0:
		return Project{}, fmt.Errorf("no project named %q", name)
	case 1:
		return hits[0], nil
	}
	return Project{}, fmt.Errorf("%d projects match %q: type more of the name", len(hits), name)
}

func (s *projectsSection) findSource(q string) (ProjectFile, error) {
	files := s.detail.Sources
	if n, err := strconv.Atoi(q); err == nil {
		if n < 1 || n > len(files) {
			return ProjectFile{}, fmt.Errorf("there is no source number %d: this project has %d", n, len(files))
		}
		return files[n-1], nil
	}
	f := fold(q)
	for _, x := range files {
		if fold(x.Name) == f {
			return x, nil
		}
	}
	var hits []ProjectFile
	for _, x := range files {
		if strings.Contains(fold(x.Name), f) {
			hits = append(hits, x)
		}
	}
	switch len(hits) {
	case 0:
		return ProjectFile{}, fmt.Errorf("no source named %q", q)
	case 1:
		return hits[0], nil
	}
	return ProjectFile{}, fmt.Errorf("%d sources match %q: type more of the name", len(hits), q)
}

// quoteName is a name in quotes for a sentence.
func quoteName(n string) string { return "\"" + n + "\"" }

// quoteArg is a name as one word of the command line.
func quoteArg(n string) string {
	if !strings.ContainsAny(n, " \t\"'\\") {
		return n
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(n) + `"`
}

func (s *projectsSection) complete(args []string, word string) []cmdline.Suggestion {
	if len(args) == 0 {
		var opts []cmdline.Suggestion
		for _, c := range projectSubs {
			opts = append(opts, cmdline.Suggestion{Insert: c.name, Label: c.name, Detail: c.help})
		}
		return cmdline.Match(opts, word)
	}
	q := strings.Trim(word, `"'`)
	switch s.subName(args[0]) {
	case "open":
		var opts []cmdline.Suggestion
		for _, p := range s.items {
			if q == "" || strings.Contains(fold(p.Name), fold(q)) {
				opts = append(opts, cmdline.Suggestion{Insert: quoteArg(p.Name), Label: p.Name, Detail: dateLabel(p.Updated), ID: p.ID})
			}
			if len(opts) == 50 {
				break
			}
		}
		return opts
	case "memory":
		return cmdline.Match([]cmdline.Suggestion{
			{Insert: "shared", Label: "shared", Detail: "other chats can use its memory"},
			{Insert: "project", Label: "project", Detail: "its memory stays in the project"},
		}, word)
	case "source":
		if len(args) == 1 {
			return cmdline.Match([]cmdline.Suggestion{
				{Insert: "add", Label: "add", Detail: "add files from your computer"},
				{Insert: "text", Label: "text", Detail: "add a text you write"},
				{Insert: "rm", Label: "rm", Detail: "remove a source"},
			}, word)
		}
		switch strings.ToLower(args[1]) {
		case "add":
			_, value := pathToken(word)
			return completePath(value)
		case "rm", "remove":
			var opts []cmdline.Suggestion
			for i, f := range s.detail.Sources {
				if q == "" || strings.Contains(fold(f.Name), fold(q)) {
					opts = append(opts, cmdline.Suggestion{Insert: quoteArg(f.Name), Label: fmt.Sprintf("%d  %s", i+1, f.Name), Detail: formatSize(f.Size)})
				}
			}
			return opts
		}
	}
	return nil
}

func (s *projectsSection) helpRows() [][2]string {
	return [][2]string{
		{"#", "Projects"},
		{"j k  ctrl+d ctrl+u  gg G", "move over the projects, or over what the right side shows"},
		{"/", "filter the projects by name; Enter opens the first match, Esc clears"},
		{"enter  l", "open the project; in its Chats, open the chat in the chat window"},
		{"esc", "back from a project to the list; clears the filter"},
		{"1 2 3  h l  tab", "Overview, Sources and Chats of the open project"},
		{"r", "load the projects again"},
		{"n", "new project (asks for the name on the command line)"},
		{"e", "rename the project"},
		{"i", "edit the instructions in your editor ($EDITOR)"},
		{"m", "switch memory between shared and project-only; asks first"},
		{"c", "start a new chat in the project"},
		{"a", "add a file to the sources (the command line, tab completes the path)"},
		{"t", "add a text to the sources: a title, then the editor"},
		{"x", "remove the selected source; asks first"},
		{"D", "delete the project and ALL its chats for good; asks first"},
		{":project new|open|rename|instructions|memory|delete|chat|source|refresh", "the same on the command line"},
		{":project source add|text|rm", "add files, add text, remove a source (by number or name)"},
		{"◈", "marks a project whose memory is project-only"},
	}
}

// --- drawing -----------------------------------------------------------------------

func (s *projectsSection) draw(cv *tk.Canvas, x, y, w, h int) {
	m := s.m
	if w < 8 || h < 4 {
		return
	}
	s.bodyH = max(1, h-2)
	lx, lw, dx, dw := x, w, x, w
	showList, showDetail := true, true
	switch {
	case m.narrow():
		showList, showDetail = !s.detailFocus, s.detailFocus
	default:
		lw = min(42, max(30, w/4))
		dx, dw = x+lw, w-lw
	}
	if showList {
		count := ""
		switch {
		case s.filter != "":
			count = fmt.Sprintf("%d found", len(s.visible()))
		case len(s.items) > 0:
			count = strconv.Itoa(len(s.items))
		}
		m.panel(cv, lx, y, lw, h, "Projects", count, !s.detailFocus)
		s.drawList(cv, lx+1, y+1, lw-2, h-2)
		m.hits = append(m.hits, hit{x: lx, y: y, w: lw, h: h, kind: hitList})
	}
	if showDetail {
		s.drawDetail(cv, dx, y, dw, h)
		m.hits = append(m.hits, hit{x: dx, y: y, w: dw, h: h, kind: hitChat})
	}
}

// note draws a faint message in the middle of an area.
func (s *projectsSection) note(cv *tk.Canvas, x, y, w, h int, msg string) {
	lines := wrapWords(msg, max(1, w-2), 6)
	top := y + max(0, (h-len(lines))/2)
	for i, l := range lines {
		cv.Text(x+max(0, (w-runewidth.StringWidth(l))/2), top+i, l, tk.Style{Faint: true}, w)
	}
}

// rowCol is a column drawn from the right edge of a row.
type rowCol struct {
	text string
	w    int
}

// drawRow draws one row: a lead mark, the title and columns on the right.
// active is the pane having the focus, which colours the selection.
func (s *projectsSection) drawRow(cv *tk.Canvas, x, y, w int, lead, title string, cols []rowCol, selected, active, bold bool) {
	m := s.m
	st, faint := tk.Style{Bold: bold}, tk.Style{Faint: true}
	if selected {
		if active {
			st = tk.Style{BG: m.theme.Accent(), FG: tk.ReadableOn(m.theme.Accent()), Bold: bold}
			faint = tk.Style{BG: st.BG, FG: st.FG}
		} else {
			st = tk.Style{BG: m.theme.Sel(), Bold: bold}
			faint = tk.Style{BG: st.BG, Faint: true}
		}
		cv.Fill(x, y, w, 1, st)
	}
	cx := x + w - 1
	for _, c := range cols {
		if c.w <= 0 || cx-c.w < x+8 {
			continue
		}
		cx -= c.w
		cv.Text(cx, y, c.text, faint, c.w)
		cx--
	}
	tx := x + 1
	if lead != "" {
		lst := st
		if !selected {
			lst = tk.Style{FG: m.theme.Orange()}
		}
		tx += cv.Text(tx, y, lead, lst, 2) + 1
	}
	drawn, _ := visualFit(title, max(1, cx-tx))
	drawRunes(cv, tx, y, drawn, st)
}

func (s *projectsSection) drawList(cv *tk.Canvas, x, y, w, h int) {
	m := s.m
	vis := s.visible()
	rows := h
	if s.filtering || s.filter != "" {
		rows--
		st := tk.Style{Faint: true}
		text := "/ " + s.filter
		if s.filtering {
			st = tk.Style{BG: m.theme.Sel()}
			text += "▏"
			cv.Fill(x, y+h-1, w, 1, st)
		}
		cv.Text(x+1, y+h-1, text, st, w-2)
	}
	if len(vis) == 0 {
		switch {
		case s.loading:
			s.note(cv, x, y, w, rows, "Loading...")
		case s.loadFail:
			s.note(cv, x, y, w, rows, "The projects could not be loaded. Press r to try again.")
		case s.filter != "":
			s.note(cv, x, y, w, rows, "No project matches")
		default:
			s.note(cv, x, y, w, rows, "No projects yet. Press n to make one.")
		}
		return
	}
	rows = max(1, rows)
	s.sel = max(0, min(s.sel, len(vis)-1))
	if s.sel < s.top {
		s.top = s.sel
	}
	if s.sel >= s.top+rows {
		s.top = s.sel - rows + 1
	}
	s.top = max(0, min(s.top, len(vis)-rows))
	for r := 0; r < rows && s.top+r < len(vis); r++ {
		i := s.top + r
		p := s.items[vis[i]]
		var cols []rowCol
		if d := dateLabel(p.Updated); d != "" && w > 24 {
			cols = append(cols, rowCol{d, runewidth.StringWidth(d)})
		}
		if p.ProjectOnlyMemory {
			cols = append(cols, rowCol{"◈", 1})
		}
		name := firstOf(strings.TrimSpace(p.Name), "Untitled project")
		s.drawRow(cv, x, y+r, w, projectIcon(p), name, cols, i == s.sel, !s.detailFocus, s.detailID == p.ID)
		m.hits = append(m.hits, hit{x: x, y: y + r, w: w, h: 1, kind: hitConv, index: i})
	}
}

// projectIcon is the project's emoji when it is one cell or two wide, else a dot.
func projectIcon(p Project) string {
	if w := runewidth.StringWidth(p.Emoji); p.Emoji != "" && w >= 1 && w <= 2 {
		return p.Emoji
	}
	return "●"
}

func (s *projectsSection) drawDetail(cv *tk.Canvas, x, y, w, h int) {
	m := s.m
	p, ok := s.cur()
	title := "Project"
	if ok {
		title = firstOf(strings.TrimSpace(p.Name), "Untitled project")
	}
	m.panel(cv, x, y, w, h, title, "", s.detailFocus)
	ix, iw := x+2, w-4
	if iw < 4 {
		return
	}
	if !ok {
		s.note(cv, ix, y+1, iw, h-2, "Nothing selected")
		return
	}
	// the views, as pills
	px := ix
	for v := 0; v < nProjectViews; v++ {
		label := fmt.Sprintf(" %d %s ", v+1, projectViewNames[v])
		st := tk.Style{Faint: true}
		if v == s.view {
			st = tk.Style{FG: m.theme.Accent(), Bold: true, BG: m.theme.Sel()}
		}
		n := cv.Text(px, y+1, label, st, ix+iw-px)
		m.hits = append(m.hits, hit{x: px, y: y + 1, w: n, h: 1, kind: hitAction, index: v})
		px += n + 1
	}
	by, bh := y+3, h-4
	if bh < 1 {
		return
	}
	s.bodyH = bh
	loaded := s.opened(p)
	switch s.view {
	case viewOverview:
		s.drawOverview(cv, ix, by, iw, bh, p, loaded)
	case viewSources:
		s.drawSources(cv, ix, by, iw, bh, loaded)
	case viewChats:
		s.drawChats(cv, ix, by, iw, bh, p, loaded)
	}
}

type styledLine struct {
	text string
	st   tk.Style
}

func (s *projectsSection) drawOverview(cv *tk.Canvas, x, y, w, h int, p Project, loaded bool) {
	faint, head := tk.Style{Faint: true}, tk.Style{Bold: true}
	lines := []styledLine{{firstOf(strings.TrimSpace(p.Name), "Untitled project"), tk.Style{Bold: true, FG: s.m.theme.Accent()}}, {}}
	lines = append(lines, styledLine{"Instructions", head})
	switch {
	case strings.TrimSpace(p.Instructions) != "":
		for _, l := range wrapParagraphs(p.Instructions, w) {
			lines = append(lines, styledLine{l, tk.Style{}})
		}
	case loaded:
		lines = append(lines, styledLine{"None yet. Press i to write some.", faint})
	default:
		lines = append(lines, styledLine{"Press Enter to open the project and read them.", faint})
	}
	lines = append(lines, styledLine{}, styledLine{"Memory", head})
	if p.ProjectOnlyMemory {
		lines = append(lines, styledLine{"◈ Project-only: kept apart from your other chats", tk.Style{}})
	} else {
		lines = append(lines, styledLine{"Shared with your other chats", tk.Style{}})
	}
	if p.Description != "" {
		lines = append(lines, styledLine{}, styledLine{"Description", head})
		for _, l := range wrapParagraphs(p.Description, w) {
			lines = append(lines, styledLine{l, tk.Style{}})
		}
	}
	lines = append(lines, styledLine{}, styledLine{"Dates", head})
	for _, d := range []struct {
		label string
		t     time.Time
	}{{"Created   ", p.Created}, {"Updated   ", p.Updated}, {"Last used ", p.LastUsed}} {
		if !d.t.IsZero() {
			lines = append(lines, styledLine{d.label + d.t.Local().Format("2 Jan 2006, 15:04"), faint})
		}
	}
	if !loaded && s.detailBusy {
		lines = append(lines, styledLine{}, styledLine{"Loading...", faint})
	}
	s.ovMax = max(0, len(lines)-h)
	s.ovTop = max(0, min(s.ovTop, s.ovMax))
	for r := 0; r < h && s.ovTop+r < len(lines); r++ {
		l := lines[s.ovTop+r]
		cv.Text(x, y+r, l.text, l.st, w)
	}
	if s.ovTop < s.ovMax {
		cv.TextRight(x, y+h-1, w, "↓ more", faint)
	}
}

// wrapParagraphs wraps text to w cells, keeping its line breaks.
func wrapParagraphs(text string, w int) []string {
	var out []string
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")
			continue
		}
		out = append(out, wrapWords(para, max(1, w), 1000)...)
	}
	return out
}

func (s *projectsSection) drawSources(cv *tk.Canvas, x, y, w, h int, loaded bool) {
	files := s.detail.Sources
	switch {
	case !loaded:
		s.note(cv, x, y, w, h, "Loading...")
		return
	case len(files) == 0:
		s.note(cv, x, y, w, h, "No sources yet. Press a to add a file, or t to add a text.")
		return
	}
	s.srcSel = max(0, min(s.srcSel, len(files)-1))
	s.srcTop = scrollTo(s.srcSel, s.srcTop, h, len(files))
	for r := 0; r < h && s.srcTop+r < len(files); r++ {
		i := s.srcTop + r
		f := files[i]
		var cols []rowCol
		if w > 30 {
			cols = append(cols, rowCol{dateLabel(f.Created), 6})
		}
		cols = append(cols, rowCol{formatSize(f.Size), 8})
		if w > 50 {
			cols = append(cols, rowCol{shortType(f.Type), 12})
		}
		s.drawRow(cv, x-1, y+r, w+2, "", f.Name, cols, i == s.srcSel, s.detailFocus, false)
		s.m.hits = append(s.m.hits, hit{x: x, y: y + r, w: w, h: 1, kind: hitMessage, index: i})
	}
}

// shortType is a file type without its group: "text/plain" is "plain".
func shortType(t string) string {
	if i := strings.LastIndex(t, "/"); i >= 0 {
		t = t[i+1:]
	}
	return t
}

func (s *projectsSection) drawChats(cv *tk.Canvas, x, y, w, h int, p Project, loaded bool) {
	switch {
	case !loaded && s.chatsLoading || s.chatsLoading && len(s.chats) == 0:
		s.note(cv, x, y, w, h, "Loading...")
		return
	case !loaded && !s.detailFocus:
		s.note(cv, x, y, w, h, "Press Enter to open the project and see its chats.")
		return
	case len(s.chats) == 0:
		s.note(cv, x, y, w, h, "No chats in this project yet. Press c to start one.")
		return
	}
	s.chatSel = max(0, min(s.chatSel, len(s.chats)-1))
	s.chatTop = scrollTo(s.chatSel, s.chatTop, h, len(s.chats))
	for r := 0; r < h && s.chatTop+r < len(s.chats); r++ {
		i := s.chatTop + r
		c := s.chats[i]
		var cols []rowCol
		if d := dateLabel(c.Updated); d != "" {
			cols = append(cols, rowCol{d, runewidth.StringWidth(d)})
		}
		s.drawRow(cv, x-1, y+r, w+2, "", firstOf(strings.TrimSpace(c.Title), "New chat"), cols, i == s.chatSel, s.detailFocus, false)
		s.m.hits = append(s.m.hits, hit{x: x, y: y + r, w: w, h: 1, kind: hitMessage, index: i})
	}
	switch {
	case s.chatsLoading:
		cv.TextRight(x, y+h-1, w, "Loading...", tk.Style{Faint: true})
	case s.chatsNext != "" && s.chatTop+h >= len(s.chats):
		cv.TextRight(x, y+h-1, w, "↓ more", tk.Style{Faint: true})
	}
}

// scrollTo is the first row to show so that sel is on screen.
func scrollTo(sel, top, rows, n int) int {
	if sel < top {
		top = sel
	}
	if sel >= top+rows {
		top = sel - rows + 1
	}
	return max(0, min(top, n-rows))
}
