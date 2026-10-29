package ui

import (
	"fmt"
	"math"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// Dragging the mouse over the chat selects its text, as in a terminal, and
// letting go copies what is selected. The ends are kept as rows of the
// layout, so the selection stays on its text when the chat scrolls.

type selPoint struct{ line, x int }

type textSel struct {
	down   bool // the button is held after a press in the chat
	on     bool // the mouse moved: there is a selection
	px, py int  // where the press was, on the screen
	a, b   selPoint
}

// chatInner is the text area of the chat panel: its left edge, width, top
// row and rows.
func (m *window) chatInner() (ix, iw, top, area int) {
	x, y, w, h, _, _ := m.chatBox()
	return x + 2, w - 4, y + 1, h - 2
}

// selAt is the layout row and column under the screen place x, y, kept
// inside the chat.
func (m *window) selAt(x, y int, lines []chatLine) selPoint {
	ix, iw, top, area := m.chatInner()
	row := max(0, min(y-top, area-1))
	return selPoint{line: max(0, min(m.scroll+row, len(lines)-1)), x: max(ix, min(x, ix+iw-1))}
}

// pressChat starts a selection at a left press in the chat.
func (m *window) pressChat(x, y int) {
	m.sel = textSel{down: true, px: x, py: y}
}

// dragMouse follows the mouse while the button is held; letting go copies
// the selection. ok says the event was taken.
func (m *window) dragMouse(msg tea.MouseMsg) (tea.Cmd, bool) {
	if !m.sel.down {
		return nil, false
	}
	switch {
	case msg.Action == tea.MouseActionMotion && msg.Button == tea.MouseButtonLeft:
		_, _, top, area := m.chatInner()
		lines := m.layout(m.chatInnerW())
		if !m.sel.on {
			// the press may have changed the layout below it: place the
			// start now, on the rows the press was on
			m.sel.a = m.selAt(m.sel.px, m.sel.py, lines)
		}
		// past the top or bottom, the chat scrolls on
		if msg.Y < top {
			m.scrollChat(-1)
		} else if msg.Y >= top+area {
			m.scrollChat(1)
		}
		m.sel.b = m.selAt(msg.X, msg.Y, lines)
		m.sel.on = m.sel.on || m.sel.b != m.sel.a
		return nil, true
	case msg.Action == tea.MouseActionRelease:
		m.sel.down = false
		if m.sel.on {
			return m.copySelection(), true
		}
		return nil, true
	case msg.Action == tea.MouseActionMotion:
		// the release was missed
		m.sel.down = false
	}
	return nil, false
}

func (m *window) chatInnerW() int {
	_, iw, _, _ := m.chatInner()
	return iw
}

// selRange is the selection in order, and whether there is one.
func (m *window) selRange() (a, b selPoint, ok bool) {
	if !m.sel.on {
		return
	}
	a, b = m.sel.a, m.sel.b
	if b.line < a.line || (b.line == a.line && b.x < a.x) {
		a, b = b, a
	}
	return a, b, true
}

// selCols is the columns [from, to) selected on layout row i.
func selCols(a, b selPoint, i int) (from, to int) {
	from, to = math.MinInt, math.MaxInt
	if i == a.line {
		from = a.x
	}
	if i == b.line {
		to = b.x + 1
	}
	return
}

// selRow is row l of the chat as it was drawn: the same layout the drawing
// used, so the columns a drag covers name the same letters the eye saw. ok
// is false for a row that holds no text to copy.
func (m *window) selRow(l chatLine, ix, iw int) (d drawn, ok bool) {
	switch l.kind {
	case lineAnswer:
		return m.answerDrawn(l, ix+2, iw-2), true
	case lineCodeBody:
		// code keeps its columns where they are; only its right-to-left
		// stretches are laid out, in place
		sl := takeApart(codeVisual(l.text), tk.Style{})
		return drawn{line: tk.LayoutDir(sl.String(), tk.DirLTR), sl: sl, x0: ix + 4}, true
	case lineBubble:
		return layOut(l.text, ix+iw-l.bw+2, l.bw-4, l.dir, tk.Style{}), true
	}
	return drawn{}, false
}

// selectedText is the text the selection covers, a row to a line, with a
// blank line between messages.
func (m *window) selectedText() string {
	a, b, ok := m.selRange()
	if !ok {
		return ""
	}
	ix, iw, _, _ := m.chatInner()
	lines := m.layout(iw)
	var out []string
	last := -1
	for i := a.line; i <= b.line && i < len(lines); i++ {
		d, ok := m.selRow(lines[i], ix, iw)
		if !ok {
			continue
		}
		from, to := selCols(a, b, i)
		// The cut is made on the columns the drag covered, and what comes
		// back is in the order the text is written, not the order it is
		// drawn, so it pastes the right way round.
		text := d.cut(from, to)
		if last >= 0 && lines[i].msg != last {
			out = append(out, "")
		}
		last = lines[i].msg
		out = append(out, strings.TrimRight(text, " "))
	}
	return strings.Trim(strings.Join(out, "\n"), "\n")
}

func (m *window) copySelection() tea.Cmd {
	text := m.selectedText()
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if err := m.copyText(text); err != nil {
		return m.fail(err)
	}
	return m.say(fmt.Sprintf("Copied %s", plural(len([]rune(text)), "character")), false)
}

// drawSelection marks the selected cells of the chat panel at x, w.
func (m *window) drawSelection(cv *tk.Canvas, x, w, top, area int) {
	a, b, ok := m.selRange()
	if !ok {
		return
	}
	for row := 0; row < area; row++ {
		i := m.scroll + row
		if i < a.line || i > b.line {
			continue
		}
		from, to := selCols(a, b, i)
		for cx := max(x+1, from); cx < min(x+w-1, to); cx++ {
			if cv.In(cx, top+row) {
				c := cv.At(cx, top+row)
				c.St.BG, c.St.FG = m.theme.Sel(), ""
			}
		}
	}
}
