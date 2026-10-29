package ui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// A mouse report (ESC [ < 65 ; 40 ; 12 M) that reaches the program in two
// reads is not read as one: it comes as alt+[ and then a key for each of
// "<65;40;12M". Those keys would do things (< seeks back, the digits are a
// count), so they are gathered and put together into the mouse event they
// were.

type mouseJunk struct {
	on  bool // alt+[ came: what follows may be the rest of a report
	buf strings.Builder
}

// feed takes key k. eat says it was part of a report; when the report is
// whole, mm is its mouse event and ok is true.
func (j *mouseJunk) feed(k tea.KeyMsg) (mm tea.MouseMsg, ok, eat bool) {
	if k.Type == tea.KeyRunes && k.Alt && string(k.Runes) == "[" {
		j.on = true
		j.buf.Reset()
		return mm, false, true
	}
	if !j.on || k.Type != tea.KeyRunes || k.Alt || k.Paste {
		j.on = false
		return mm, false, false
	}
	for _, r := range k.Runes {
		switch {
		case r == '<' && j.buf.Len() == 0, r == ';' && j.buf.Len() > 0, r >= '0' && r <= '9' && j.buf.Len() > 0:
			j.buf.WriteRune(r)
		case (r == 'M' || r == 'm') && j.buf.Len() > 0:
			j.on = false
			mm, ok = sgrMouse(j.buf.String()[1:], r == 'm')
			return mm, ok, true
		default:
			j.on = false
			return mm, false, false
		}
	}
	return mm, false, true
}

// sgrMouse is the event of the SGR report "b;x;y", ended by m (a release)
// or M.
func sgrMouse(s string, release bool) (tea.MouseMsg, bool) {
	p := strings.Split(s, ";")
	if len(p) != 3 {
		return tea.MouseMsg{}, false
	}
	var n [3]int
	for i, f := range p {
		v, err := strconv.Atoi(f)
		if err != nil {
			return tea.MouseMsg{}, false
		}
		n[i] = v
	}
	b := n[0]
	e := tea.MouseEvent{X: n[1] - 1, Y: n[2] - 1, Shift: b&4 != 0, Alt: b&8 != 0, Ctrl: b&16 != 0}
	buttons := map[int]tea.MouseButton{
		0: tea.MouseButtonLeft, 1: tea.MouseButtonMiddle, 2: tea.MouseButtonRight, 3: tea.MouseButtonNone,
		64: tea.MouseButtonWheelUp, 65: tea.MouseButtonWheelDown, 66: tea.MouseButtonWheelLeft, 67: tea.MouseButtonWheelRight,
		128: tea.MouseButtonBackward, 129: tea.MouseButtonForward,
	}
	btn, known := buttons[b&^(4|8|16|32)]
	if !known {
		return tea.MouseMsg{}, false
	}
	e.Button = btn
	switch {
	case b&32 != 0:
		e.Action = tea.MouseActionMotion
	case release:
		e.Action = tea.MouseActionRelease
	default:
		e.Action = tea.MouseActionPress
	}
	return tea.MouseMsg(e), true
}
