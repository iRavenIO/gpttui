package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
)

// screenAt is the column and row of the first s on the screen.
func screenAt(t *testing.T, m *window, s string) (int, int) {
	t.Helper()
	for y, line := range strings.Split(m.View(), "\n") {
		if i := strings.Index(line, s); i >= 0 {
			return runewidth.StringWidth(line[:i]), y
		}
	}
	t.Fatalf("%q is not on the screen:\n%s", s, m.View())
	return 0, 0
}

func mouseAt(m *window, x, y int, a tea.MouseAction) {
	m.Update(tea.MouseMsg{X: x, Y: y, Action: a, Button: tea.MouseButtonLeft})
	m.View()
}

func TestDraggingOverTheChatCopiesTheText(t *testing.T) {
	m, _, copied := newTest(t, &fakeBackend{})
	showChat(t, m, "Hello brave new world\n\nSecond line here")
	x0, y0 := screenAt(t, m, "brave")
	x1, y1 := screenAt(t, m, "Second")
	mouseAt(m, x0, y0, tea.MouseActionPress)
	mouseAt(m, x0+3, y0, tea.MouseActionMotion)
	mouseAt(m, x1+len("Second")-1, y1, tea.MouseActionMotion)
	mouseAt(m, x1+5, y1, tea.MouseActionRelease)
	if len(*copied) != 1 || (*copied)[0] != "brave new world\n\nSecond" {
		t.Fatalf("copied %q", *copied)
	}
	if !strings.Contains(m.status, "Copied") {
		t.Errorf("status %q", m.status)
	}
}

func TestAClickInTheChatCopiesNothing(t *testing.T) {
	m, _, copied := newTest(t, &fakeBackend{})
	showChat(t, m, "Hello brave new world")
	x, y := screenAt(t, m, "brave")
	mouseAt(m, x, y, tea.MouseActionPress)
	mouseAt(m, x, y, tea.MouseActionRelease)
	if len(*copied) != 0 {
		t.Fatalf("copied %q", *copied)
	}
}
