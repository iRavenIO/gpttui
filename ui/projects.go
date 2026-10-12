package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/tuikit/cmdline"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// projectsSection is the Projects screen (a skeleton: see docs/projects-library.md).
type projectsSection struct{ m *window }

func newProjectsSection(m *window) section { return &projectsSection{m: m} }

func (s *projectsSection) enter() tea.Cmd                     { return nil }
func (s *projectsSection) key(k tea.KeyMsg) tea.Cmd           { return nil }
func (s *projectsSection) handle(msg tea.Msg) (tea.Cmd, bool) { return nil, false }
func (s *projectsSection) draw(cv *tk.Canvas, x, y, w, h int) {
	cv.Text(x+2, y+1, "Projects", tk.Style{Bold: true}, w-4)
}
func (s *projectsSection) mouse(msg tea.MouseMsg) tea.Cmd             { return nil }
func (s *projectsSection) capturing() bool                            { return false }
func (s *projectsSection) command(args []string, rest string) tea.Cmd { return nil }
func (s *projectsSection) complete(args []string, word string) []cmdline.Suggestion {
	return nil
}
func (s *projectsSection) helpRows() [][2]string { return nil }
