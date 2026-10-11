package ui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// Dictation: ChatGPT's page records and writes down what you say; the text
// goes into the composer at the cursor, to edit and send. It holds the
// page while it listens, so nothing is sent meanwhile.

type dictateStartedMsg struct{ err error }

type dictatedMsg struct {
	text string
	err  error
}

// dictate starts listening, or stops and takes the words.
func (m *window) dictate() tea.Cmd {
	d, ok := m.b.(Dictator)
	if !ok {
		return m.say("Dictation is not available", true)
	}
	if m.busy == pageDictating {
		switch {
		case m.dictStarting:
			return m.say("Wait: the microphone is starting", false)
		case m.dictStopping:
			return m.say("Wait: your words are being written down", false)
		}
		m.dictStopping = true
		return func() tea.Msg {
			text, err := d.DictateStop()
			return dictatedMsg{text, err}
		}
	}
	if why := m.pageBusy(); why != "" {
		return m.say(why, true)
	}
	m.busy, m.dictStarting = pageDictating, true
	return func() tea.Msg { return dictateStartedMsg{d.DictateStart()} }
}

func (m *window) dictateStarted(msg dictateStartedMsg) tea.Cmd {
	if m.busy != pageDictating {
		return nil
	}
	m.dictStarting = false
	if msg.err != nil {
		m.busy = pageIdle
		return m.fail(msg.err)
	}
	// the listening line shows in the status line from now on
	m.status, m.bad = "", false
	m.statusSeq++
	return nil
}

func (m *window) dictated(msg dictatedMsg) tea.Cmd {
	if m.busy != pageDictating {
		return nil
	}
	m.busy, m.dictStopping = pageIdle, false
	if msg.err != nil {
		return m.fail(msg.err)
	}
	m.focusComposer()
	text := strings.TrimSpace(msg.text)
	if text == "" {
		return m.say("Nothing was heard", false)
	}
	m.ta.InsertString(text)
	return m.say("Dictated: edit it and press enter to send", false)
}

// dictationLabel is what the status line shows while dictation is on.
func (m *window) dictationLabel() string {
	if m.busy != pageDictating {
		return ""
	}
	switch {
	case m.dictStarting:
		return "◌ starting the microphone"
	case m.dictStopping:
		return "◌ writing down what you said"
	case m.focus == paneComposer:
		return "● listening · ctrl+d stops"
	}
	return "● listening · d stops"
}
