package ui

import (
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/tuikit/cmdline"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// The window has three top-level screens, switched like vim tabs: Chats
// (the original window), Projects and Library. A tab bar in the toolbar
// shows them; "gt" and "gT" (or the mouse, or ":chats", ":projects",
// ":library") switch. Projects and Library appear only when the Backend
// implements Projector and Librarian.

type sectionID int

const (
	secChats sectionID = iota
	secProjects
	secLibrary
	nSections
)

var sectionNames = [nSections]string{"Chats", "Projects", "Library"}

// section is a screen other than Chats. All of them run on the window's one
// goroutine (Bubble Tea's), so they need no locks; slow work is a tea.Cmd
// that returns the section's own message type.
type section interface {
	// enter runs when the section is switched to: it loads or refreshes.
	enter() tea.Cmd
	// key takes a normal-mode key. The window keeps ":", "?", ctrl+c, gt
	// and gT for itself unless capturing is true.
	key(k tea.KeyMsg) tea.Cmd
	// handle takes the section's own results; false when msg is not its.
	handle(msg tea.Msg) (tea.Cmd, bool)
	// draw fills the body (x, y, w, h) between the toolbar and the status line.
	draw(cv *tk.Canvas, x, y, w, h int)
	// mouse takes a click or the wheel; the section reads its own hits.
	mouse(msg tea.MouseMsg) tea.Cmd
	// capturing says the section owns the keyboard (a text field is open).
	capturing() bool
	// command is the section's ":" command: ":project ARGS" or ":library ARGS".
	command(args []string, rest string) tea.Cmd
	// complete suggests for the words typed after the command; word is the
	// last, possibly empty, one; args are the words before it.
	complete(args []string, word string) []cmdline.Suggestion
	// helpRows are lines for the help screen: {"#", "Heading"} or {keys, text}.
	helpRows() [][2]string
}

// commandOf is the ":" command each section owns.
var commandOf = map[sectionID]string{secProjects: "project", secLibrary: "library"}

// initSections makes the sections the backend can serve.
func (m *window) initSections() {
	if _, ok := m.b.(Projector); ok {
		m.secs[secProjects] = newProjectsSection(m)
	}
	if _, ok := m.b.(Librarian); ok {
		m.secs[secLibrary] = newLibrarySection(m)
	}
}

func (m *window) available(id sectionID) bool { return id == secChats || m.secs[id] != nil }

func (m *window) sectionAvailableCount() int {
	n := 0
	for id := sectionID(0); id < nSections; id++ {
		if m.available(id) {
			n++
		}
	}
	return n
}

// switchSection shows a section. The chat window's own state is kept.
func (m *window) switchSection(id sectionID) tea.Cmd {
	if !m.available(id) {
		return m.say(sectionNames[id]+" are not available with this backend", true)
	}
	if m.talk.on || m.busy != pageIdle && id != secChats && m.streaming() {
		// an answer or a voice chat in progress stays where it is: the
		// window does not leave it by accident
		if id != secChats {
			return m.say("Wait for the answer to end (s stops it) before leaving the chat", true)
		}
	}
	m.pendG = false
	m.sec = id
	m.hits = m.hits[:0]
	if id == secChats {
		return nil
	}
	return m.secs[id].enter()
}

// stepSection moves to the next (d=1) or previous (d=-1) available section.
func (m *window) stepSection(d int) tea.Cmd {
	for i := 1; i <= int(nSections); i++ {
		id := sectionID((int(m.sec) + d*i%int(nSections) + int(nSections)*2) % int(nSections))
		if m.available(id) {
			return m.switchSection(id)
		}
	}
	return nil
}

// sectionKey routes a key while a section other than Chats is shown.
func (m *window) sectionKey(k tea.KeyMsg) tea.Cmd {
	s := m.secs[m.sec]
	if s == nil {
		m.sec = secChats
		return nil
	}
	if !s.capturing() {
		if m.pendG {
			m.pendG = false
			switch k.String() {
			case "t":
				return m.stepSection(1)
			case "T":
				return m.stepSection(-1)
			case "g":
				return s.key(k) // "gg": the section gets one g
			}
		}
		switch k.String() {
		case ":":
			m.openCmdline("")
			return nil
		case "?":
			m.popup, m.helpTop = popHelp, 0
			return nil
		case "ctrl+c":
			return m.quit()
		case "g":
			m.pendG = true
			return nil
		}
	}
	return s.key(k)
}

// tabAt is the section whose label is at column x of the toolbar, or -1.
func (m *window) tabLabels() (labels []string, ids []sectionID) {
	for id := sectionID(0); id < nSections; id++ {
		if m.available(id) {
			labels, ids = append(labels, sectionNames[id]), append(ids, id)
		}
	}
	return
}

// drawTabs draws the tab bar from x on row 0 and returns the column after it.
func (m *window) drawTabs(cv *tk.Canvas, x int) int {
	labels, ids := m.tabLabels()
	if len(ids) < 2 {
		return x
	}
	for i, l := range labels {
		st := tk.Style{Faint: true}
		if ids[i] == m.sec {
			st = tk.Style{FG: m.theme.Accent(), Bold: true, BG: m.theme.Sel()}
		}
		n := cv.Text(x, 0, " "+l+" ", st, 14)
		m.hits = append(m.hits, hit{x: x, y: 0, w: n, h: 1, kind: hitTab, index: int(ids[i])})
		x += n
	}
	return x + 1
}

// drawSection draws the whole window for a section: toolbar, body, status.
func (m *window) drawSection(cv *tk.Canvas) {
	s := m.secs[m.sec]
	cv.Text(1, 0, "ChatGPT", tk.Style{Bold: true}, 12)
	m.drawTabs(cv, 10)
	if s != nil {
		s.draw(cv, 0, 1, m.w, m.h-2)
	}
	m.drawStatus(cv)
}

// sectionMsg gives an async result to the sections; true if one took it.
func (m *window) sectionMsg(msg tea.Msg) (tea.Cmd, bool) {
	for id := sectionID(1); id < nSections; id++ {
		if s := m.secs[id]; s != nil {
			if cmd, ok := s.handle(msg); ok {
				return cmd, true
			}
		}
	}
	return nil, false
}

// sectionHelp is the sections' lines for the help screen.
func (m *window) sectionHelp() [][2]string {
	var out [][2]string
	for id := sectionID(1); id < nSections; id++ {
		if s := m.secs[id]; s != nil {
			out = append(out, s.helpRows()...)
		}
	}
	return out
}

// sectionCommand runs ":project ..." and ":library ...".
func (m *window) sectionCommand(name string, args []string, rest string) tea.Cmd {
	for id, c := range commandOf {
		if c == name {
			if m.secs[id] == nil {
				return m.say(sectionNames[id]+" are not available with this backend", true)
			}
			return m.secs[id].command(args, rest)
		}
	}
	return nil
}

// sectionComplete suggests for ":project ..." and ":library ...".
func (m *window) sectionComplete(name string, args []string, word string) []cmdline.Suggestion {
	for id, c := range commandOf {
		if c == name && m.secs[id] != nil {
			return m.secs[id].complete(args, word)
		}
	}
	return nil
}

// openChatFromSection shows the chat window with a conversation open.
func (m *window) openChatFromSection(id string) tea.Cmd {
	m.sec = secChats
	return m.open(id)
}

// newProjectChat shows the chat window with an empty chat that Send starts
// in the project.
func (m *window) newProjectChat(projectID, name string) tea.Cmd {
	p, ok := m.b.(Projector)
	if !ok {
		return nil
	}
	if why := m.pageBusy(); why != "" {
		return m.say(why, true)
	}
	m.sec = secChats
	m.busy = pageNewChat
	return func() tea.Msg { return newChatMsg{false, p.NewInProject(projectID)} }
}

// editInEditor opens text in $EDITOR (vi without it) and gives the result
// to done as a message; the window is suspended meanwhile. A file name
// extension makes editors choose a syntax.
func (m *window) editInEditor(initial, ext string, done func(text string, changed bool, err error) tea.Msg) tea.Cmd {
	f, err := os.CreateTemp("", "gpttui-*"+ext)
	if err != nil {
		return m.fail(err)
	}
	f.WriteString(initial)
	f.Close()
	name := f.Name()
	editor := strings.Fields(os.Getenv("VISUAL"))
	if len(editor) == 0 {
		editor = strings.Fields(os.Getenv("EDITOR"))
	}
	if len(editor) == 0 {
		editor = []string{"vi"}
	}
	c := exec.Command(editor[0], append(editor[1:], name)...)
	return tea.ExecProcess(c, func(err error) tea.Msg {
		defer os.Remove(name)
		if err != nil {
			return done("", false, err)
		}
		b, rerr := os.ReadFile(name)
		return done(string(b), string(b) != initial, rerr)
	})
}
