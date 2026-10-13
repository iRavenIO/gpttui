package ui

import (
	"os"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"gitlab.com/koushamad/gpttui/control"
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
	m.sweepPaste()
	if m.imagesOn() {
		m.pics = detectPictures()
	}
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseAllMotion())
	m.pics.notify = func(msg any) { p.Send(msg) }
	finished := make(chan struct{})
	defer close(finished)
	if opts.Quit != nil {
		go func() {
			select {
			case <-opts.Quit:
				m.pics.cleanup()
				p.Quit()
			case <-finished:
			}
		}()
	}
	if opts.ControlPath != "" {
		closeControl, err := control.Listen(opts.ControlPath, func(cmd string) control.Reply {
			reply := make(chan control.Reply, 1)
			go p.Send(controlMsg{cmd, reply})
			select {
			case r := <-reply:
				return r
			case <-time.After(3 * time.Second):
				return control.Reply{Error: "the window did not answer"}
			}
		})
		if err != nil {
			if opts.Log != nil {
				opts.Log("control socket: %v", err)
			}
		} else {
			defer closeControl()
		}
	}
	_, err := p.Run()
	m.stopSpeaking()
	m.cleanupAttachments()
	return err
}
