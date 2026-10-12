package ui

import (
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// Run opens the window and returns when it is closed.
func Run(b Backend, opts Options) error {
	mode := tk.Colors256
	switch {
	case os.Getenv("NO_COLOR") != "":
		mode = tk.ColorsOff
	case strings.Contains(os.Getenv("COLORTERM"), "truecolor") || strings.Contains(os.Getenv("COLORTERM"), "24bit"):
		mode = tk.ColorsTrue
	}
	m := newWindow(b, opts, newPalette(lipgloss.HasDarkBackground()), mode)
	if m.imagesOn() {
		m.pics = detectPictures()
	}
	defer m.pics.cleanup()
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseAllMotion())
	finished := make(chan struct{})
	defer close(finished)
	if opts.Quit != nil {
		go func() {
			select {
			case <-opts.Quit:
				p.Quit()
			case <-finished:
			}
		}()
	}
	_, err := p.Run()
	m.stopSpeaking()
	m.cleanupAttachments()
	return err
}
