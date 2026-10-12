package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/tuikit/cmdline"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// librarySection is the Library screen (a skeleton: see docs/projects-library.md).
type librarySection struct{ m *window }

func newLibrarySection(m *window) section { return &librarySection{m: m} }

func (s *librarySection) enter() tea.Cmd                     { return nil }
func (s *librarySection) key(k tea.KeyMsg) tea.Cmd           { return nil }
func (s *librarySection) handle(msg tea.Msg) (tea.Cmd, bool) { return nil, false }
func (s *librarySection) draw(cv *tk.Canvas, x, y, w, h int) {
	cv.Text(x+2, y+1, "Library", tk.Style{Bold: true}, w-4)
}
func (s *librarySection) mouse(msg tea.MouseMsg) tea.Cmd             { return nil }
func (s *librarySection) capturing() bool                            { return false }
func (s *librarySection) command(args []string, rest string) tea.Cmd { return nil }
func (s *librarySection) complete(args []string, word string) []cmdline.Suggestion {
	return nil
}
func (s *librarySection) helpRows() [][2]string { return nil }
