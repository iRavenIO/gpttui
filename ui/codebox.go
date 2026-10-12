package ui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// Code blocks are drawn in a rounded box of their own: the block's number
// and language on the left of the top edge, "⧉ Copy" on the right, the
// highlighted lines between the side edges. The mouse copies a block from
// its label; the keys ] and [ walk the blocks of the chat, y or enter
// copies the one walked to, esc leaves.

const copiedFor = 2 * time.Second

// walkState is the code block the keys walked to.
type walkState struct {
	on         bool
	msg, block int
}

// copiedState is the block whose label shows "✓ Copied".
type copiedState struct {
	on         bool
	msg, block int
	seq        int
}

type copiedClearMsg struct{ seq int }

// flashCopied shows "✓ Copied" on block n of the selected message for a
// moment.
func (m *window) flashCopied(n int) tea.Cmd {
	m.copied.seq++
	m.copied.on, m.copied.msg, m.copied.block = true, m.msgSel, n
	seq := m.copied.seq
	return tea.Tick(copiedFor, func(time.Time) tea.Msg { return copiedClearMsg{seq} })
}

// copyLabel is the text on the right of a box's top edge.
func (m *window) copyLabel(l chatLine, w int) string {
	if m.copied.on && m.copied.msg == l.msg && m.copied.block == l.block {
		return "✓ Copied"
	}
	if w < 18 {
		return "⧉"
	}
	return "⧉ Copy"
}

// copyLabelAt is where the label sits on the top edge of a box that starts
// at x and is w cells wide: the cell it begins at and its width, with a
// space on each side.
func (m *window) copyLabelAt(x, w int, l chatLine) (int, int, bool) {
	if w < 8 {
		return 0, 0, false
	}
	lw := runewidth.StringWidth(m.copyLabel(l, w)) + 2
	return x + w - 2 - lw, lw, true
}

func (m *window) drawCode(cv *tk.Canvas, x, y, w int, l chatLine) {
	walked := m.walk.on && m.walk.msg == l.msg && m.walk.block == l.block
	accent := m.theme.Accent()
	frame := tk.Style{FG: m.theme.Line()}
	if walked {
		frame = tk.Style{FG: accent, Bold: true}
	}
	inside := tk.Style{BG: m.theme.Bubble()}
	edge := func(left, right rune) {
		cv.Set(x, y, left, frame)
		for i := x + 1; i < x+w-1; i++ {
			cv.Set(i, y, '─', frame)
		}
		cv.Set(x+w-1, y, right, frame)
	}
	switch l.kind {
	case lineCodeBottom:
		edge('╰', '╯')
	case lineCodeBody:
		cv.Set(x, y, '│', frame)
		cv.Fill(x+1, y, w-2, 1, inside)
		cv.Set(x+w-1, y, '│', frame)
		put(cv, x+2, y, w-4, codeVisual(l.text), inside)
	case lineCodeTop:
		edge('╭', '╮')
		lx, lw, ok := m.copyLabelAt(x, w, l)
		right := lx
		if ok {
			st := tk.Style{Faint: true}
			switch {
			case m.copied.on && m.copied.msg == l.msg && m.copied.block == l.block:
				st = tk.Style{FG: accent, Bold: true}
			case m.hover.kind == hitCopy && m.hover.index == l.msg && m.hover.act == l.block:
				st = tk.Style{BG: accent, FG: tk.ReadableOn(accent), Bold: true}
			}
			cv.Fill(lx, y, lw, 1, st)
			cv.Text(lx+1, y, m.copyLabel(l, w), st, lw-2)
		} else {
			right = x + w - 1
		}
		name := firstOf(l.lang, "code")
		for _, left := range []string{fmt.Sprintf(" %d · %s ", l.block, name), fmt.Sprintf(" %d ", l.block)} {
			if x+2+runewidth.StringWidth(left) < right {
				st := tk.Style{Bold: true}
				if walked {
					st.FG = accent
				}
				cv.Text(x+2, y, left, st, right-x-3)
				break
			}
		}
	}
}

// dropIndent is s (with colour codes) without its first n blank cells.
func dropIndent(s string, n int) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			j := i + 1
			if j < len(s) && s[j] == '[' {
				j++
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
			}
			b.WriteString(s[i:min(j+1, len(s))])
			i = j + 1
			continue
		}
		if n > 0 && s[i] == ' ' {
			n--
			i++
			continue
		}
		b.WriteString(s[i:])
		break
	}
	return b.String()
}

// --- walking the blocks ---------------------------------------------------------

type codePos struct{ msg, block int }

// codePositions are the code blocks of the chat, in order.
func (m *window) codePositions() []codePos {
	var out []codePos
	for i, msg := range m.thread.Messages {
		if msg.Role != "assistant" {
			continue
		}
		for b := range codeBlocks(m.display(msg.Text)) {
			out = append(out, codePos{i, b + 1})
		}
	}
	return out
}

// walkCode goes to the next (d 1) or previous (d -1) code block of the
// chat and shows it.
func (m *window) walkCode(d int) tea.Cmd {
	all := m.codePositions()
	if len(all) == 0 {
		return m.say("There are no code blocks in this chat", true)
	}
	at := -1
	switch {
	case m.walk.on:
		for i, p := range all {
			if p.msg == m.walk.msg && p.block == m.walk.block {
				at = i + d
			}
		}
	case d > 0:
		at = len(all)
		for i, p := range all {
			if p.msg >= max(m.msgSel, 0) {
				at = i
				break
			}
		}
	default:
		for i, p := range all {
			if m.msgSel < 0 || p.msg <= m.msgSel {
				at = i
			}
		}
	}
	if at < 0 || at >= len(all) {
		if d > 0 {
			return m.say("That was the last code block", false)
		}
		return m.say("That was the first code block", false)
	}
	p := all[at]
	m.walk = walkState{on: true, msg: p.msg, block: p.block}
	if m.focus == paneList {
		m.focus = paneChat
	}
	m.msgSel, m.follow, m.reveal = p.msg, false, true
	return m.say(fmt.Sprintf("Code block %d of %d: y or enter copies it, ] [ move, esc leaves", at+1, len(all)), false)
}

// copyWalked copies the block the keys walked to.
func (m *window) copyWalked() tea.Cmd {
	m.msgSel = m.walk.msg
	return m.copyCode(m.walk.block)
}
