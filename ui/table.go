package ui

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// Markdown tables are drawn here, not by glamour: a rounded box, a bold
// header row, │ between the columns, a rule under the header, columns as
// wide as their content and no wider than the pane, long cells wrapped.
// markTables puts a marker paragraph where each table is (outside code
// fences); the renderer swaps the marker line for the drawn table.

const (
	tableMarkPrefix = "GPTTUITBL"
	maxCellLines    = 8
	minColumn       = 3
)

var (
	tableMarkRe  = regexp.MustCompile(tableMarkPrefix + `(\d+)`)
	tableDelimRe = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$`)
)

// mdTable is one table of the markdown: align is 'l', 'c' or 'r' per column.
type mdTable struct {
	header []string
	align  []byte
	rows   [][]string
}

// splitRow cuts a table row into its cells: | inside code or after a
// backslash does not cut.
func splitRow(line string) []string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "|")
	var cells []string
	var cur strings.Builder
	code := false
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '\\' && i+1 < len(rs) && rs[i+1] == '|':
			cur.WriteRune('|')
			i++
		case c == '`':
			code = !code
			cur.WriteRune(c)
		case c == '|' && !code:
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteRune(c)
		}
	}
	if last := strings.TrimSpace(cur.String()); last != "" || len(cells) == 0 {
		cells = append(cells, last)
	}
	return cells
}

// delimAlign reads a delimiter row (|:--|--:|): the alignment of each
// column.
func delimAlign(line string) ([]byte, bool) {
	if !strings.Contains(line, "|") || !tableDelimRe.MatchString(line) {
		return nil, false
	}
	var out []byte
	for _, c := range splitRow(line) {
		l, r := strings.HasPrefix(c, ":"), strings.HasSuffix(c, ":")
		switch {
		case l && r:
			out = append(out, 'c')
		case r:
			out = append(out, 'r')
		default:
			out = append(out, 'l')
		}
	}
	return out, true
}

// markTables replaces each table of md by a marker paragraph and returns
// the tables in order. A table still being written (header and delimiter,
// no rows yet; a short last row) is a table; a header alone is text.
func markTables(md string) (string, []mdTable) {
	if !strings.Contains(md, "|") {
		return md, nil
	}
	_, spans := scanFences(md)
	fenced := map[int]bool{}
	for _, s := range spans {
		for i := s.open; i <= s.close; i++ {
			fenced[i] = true
		}
	}
	lines := strings.Split(md, "\n")
	var out []string
	var tables []mdTable
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if fenced[i] || !strings.Contains(l, "|") || i+1 >= len(lines) || fenced[i+1] {
			out = append(out, l)
			continue
		}
		align, ok := delimAlign(lines[i+1])
		header := splitRow(l)
		if !ok || len(header) != len(align) {
			out = append(out, l)
			continue
		}
		t := mdTable{header: header, align: align}
		j := i + 2
		for ; j < len(lines) && !fenced[j] && strings.TrimSpace(lines[j]) != "" && strings.Contains(lines[j], "|"); j++ {
			t.rows = append(t.rows, splitRow(lines[j]))
		}
		out = append(out, "", fmt.Sprintf("%s%d", tableMarkPrefix, len(tables)), "")
		tables = append(tables, t)
		i = j - 1
	}
	return strings.Join(out, "\n"), tables
}

// --- inline text -------------------------------------------------------------

type tstyle struct{ bold, italic, code, strike bool }

type trune struct {
	r rune
	s tstyle
}

var (
	reCellLink = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	reCellBR   = regexp.MustCompile(`(?i)<br\s*/?>`)
)

// parseInline reads the inline markdown of a cell: **bold**, *italic*,
// `code`, ~~strike~~, links (their text), escapes.
func parseInline(s string, base tstyle) []trune {
	s = reCellBR.ReplaceAllString(s, " ")
	s = reCellLink.ReplaceAllString(s, "$1")
	rs := []rune(s)
	cur := base
	var out []trune
	has := func(from int, mark string) bool { return strings.Contains(string(rs[from:]), mark) }
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		two := ""
		if i+1 < len(rs) {
			two = string(rs[i : i+2])
		}
		switch {
		case c == '\\' && i+1 < len(rs) && strings.ContainsRune("\\`*_{}[]()#+-.!|~<>", rs[i+1]):
			out = append(out, trune{rs[i+1], cur})
			i++
		case c == '`':
			end := -1
			for k := i + 1; k < len(rs); k++ {
				if rs[k] == '`' {
					end = k
					break
				}
			}
			if end < 0 {
				out = append(out, trune{c, cur})
				continue
			}
			st := cur
			st.code = true
			for _, r := range rs[i+1 : end] {
				out = append(out, trune{r, st})
			}
			i = end
		case (two == "**" || two == "__") && (cur.bold || has(i+2, two)):
			cur.bold = !cur.bold
			i++
		case two == "~~" && (cur.strike || has(i+2, "~~")):
			cur.strike = !cur.strike
			i++
		case c == '*' && (cur.italic || (i+1 < len(rs) && rs[i+1] != ' ' && has(i+1, "*"))):
			cur.italic = !cur.italic
		case c == '_' && (cur.italic || (i+1 < len(rs) && rs[i+1] != ' ' && (i == 0 || rs[i-1] == ' ') && has(i+1, "_"))):
			cur.italic = !cur.italic
		default:
			out = append(out, trune{c, cur})
		}
	}
	return out
}

func runesWidth(rs []trune) int {
	w := 0
	for _, r := range rs {
		w += runewidth.RuneWidth(r.r)
	}
	return w
}

// wrapRunes breaks a cell into lines at most w cells wide, at spaces
// where it can; the last line is cut with … after maxCellLines.
func wrapRunes(rs []trune, w int) [][]trune {
	var lines [][]trune
	var cur []trune
	cw := 0
	flush := func() {
		for len(cur) > 0 && cur[len(cur)-1].r == ' ' {
			cur = cur[:len(cur)-1]
		}
		lines = append(lines, cur)
		cur, cw = nil, 0
	}
	// words, each with the spaces before it
	i := 0
	for i < len(rs) {
		j := i
		for j < len(rs) && rs[j].r == ' ' {
			j++
		}
		for j < len(rs) && rs[j].r != ' ' {
			j++
		}
		word := rs[i:j]
		i = j
		ww := runesWidth(word)
		if cw+ww > w && cw > 0 {
			flush()
			for len(word) > 0 && word[0].r == ' ' {
				word = word[1:]
			}
			ww = runesWidth(word)
		}
		for ww > w { // a word longer than the column
			k, kw := 0, 0
			for k < len(word) && kw+runewidth.RuneWidth(word[k].r) <= w {
				kw += runewidth.RuneWidth(word[k].r)
				k++
			}
			if k == 0 {
				k = 1
			}
			cur = append(cur, word[:k]...)
			flush()
			word = word[k:]
			ww = runesWidth(word)
		}
		cur = append(cur, word...)
		cw += ww
	}
	if len(cur) > 0 || len(lines) == 0 {
		flush()
	}
	if len(lines) > maxCellLines {
		lines = lines[:maxCellLines]
		last := lines[maxCellLines-1]
		for len(last) > 0 && runesWidth(last)+1 > w {
			last = last[:len(last)-1]
		}
		lines[maxCellLines-1] = append(append([]trune{}, last...), trune{'…', tstyle{}})
	}
	return lines
}

// --- drawing -----------------------------------------------------------------

// sgr is the colour codes of a style; "" when colours are off.
func (r *renderer) sgr(s tstyle) string {
	if r.mode == tk.ColorsOff {
		return ""
	}
	var p []string
	if s.bold {
		p = append(p, "1")
	}
	if s.italic {
		p = append(p, "3")
	}
	if s.strike {
		p = append(p, "9")
	}
	if s.code {
		if r.dark {
			p = append(p, "38;5;203", "48;5;236")
		} else {
			p = append(p, "38;5;161", "48;5;254")
		}
	}
	if len(p) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(p, ";") + "m"
}

// styled writes runes with their colour codes.
func (r *renderer) styled(rs []trune) string {
	var b strings.Builder
	var last tstyle
	for _, c := range rs {
		if c.s != last {
			if r.mode != tk.ColorsOff {
				b.WriteString("\x1b[0m")
			}
			b.WriteString(r.sgr(c.s))
			last = c.s
		}
		b.WriteRune(c.r)
	}
	if last != (tstyle{}) && r.mode != tk.ColorsOff {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}

func (r *renderer) faint(s string) string {
	if r.mode == tk.ColorsOff {
		return s
	}
	return "\x1b[2m" + s + "\x1b[0m"
}

// drawTable is the table as terminal lines, at most w cells wide.
func (r *renderer) drawTable(t mdTable, w int) []string {
	n := len(t.header)
	cell := func(row []string, i int, bold bool) []trune {
		s := ""
		if i < len(row) {
			s = row[i]
		}
		return parseInline(s, tstyle{bold: bold})
	}
	var grid [][][]trune // rows of cells
	grid = append(grid, make([][]trune, n))
	for i := 0; i < n; i++ {
		grid[0][i] = cell(t.header, i, true)
	}
	for _, row := range t.rows {
		cells := make([][]trune, n)
		for i := range cells {
			cells[i] = cell(row, i, false)
		}
		grid = append(grid, cells)
	}
	avail := w - (3*n + 1)
	if avail < n {
		return r.plainTable(t, w)
	}
	nat := make([]int, n)
	for _, row := range grid {
		for i, c := range row {
			nat[i] = max(nat[i], runesWidth(c), 1)
		}
	}
	widths := append([]int{}, nat...)
	for floor := minColumn; ; floor-- {
		for sum(widths) > avail {
			wi := -1
			for i, cw := range widths {
				if cw > floor && (wi < 0 || cw > widths[wi]) {
					wi = i
				}
			}
			if wi < 0 {
				break
			}
			widths[wi]--
		}
		if sum(widths) <= avail || floor == 1 {
			break
		}
	}

	rule := func(l, m, rr string) string {
		var b strings.Builder
		b.WriteString(l)
		for i, cw := range widths {
			b.WriteString(strings.Repeat("─", cw+2))
			if i < n-1 {
				b.WriteString(m)
			}
		}
		b.WriteString(rr)
		return r.faint(b.String())
	}
	bar := r.faint("│")
	out := []string{rule("╭", "┬", "╮")}
	for ri, row := range grid {
		wrapped := make([][][]trune, n)
		height := 1
		for i, c := range row {
			wrapped[i] = wrapRunes(c, widths[i])
			height = max(height, len(wrapped[i]))
		}
		for k := 0; k < height; k++ {
			var b strings.Builder
			b.WriteString(bar)
			for i := 0; i < n; i++ {
				var part []trune
				if k < len(wrapped[i]) {
					part = wrapped[i][k]
				}
				pad := widths[i] - runesWidth(part)
				left := 0
				switch t.align[i] {
				case 'r':
					left = pad
				case 'c':
					left = pad / 2
				}
				b.WriteString(" " + strings.Repeat(" ", left) + r.styled(part) + strings.Repeat(" ", pad-left) + " ")
				b.WriteString(bar)
			}
			out = append(out, b.String())
		}
		if ri == 0 {
			out = append(out, rule("├", "┼", "┤"))
		}
	}
	return append(out, rule("╰", "┴", "╯"))
}

// plainTable is the fallback when the window is too narrow for a box:
// each row on a line, cells apart by " | ", cut at w.
func (r *renderer) plainTable(t mdTable, w int) []string {
	var out []string
	for i, row := range append([][]string{t.header}, t.rows...) {
		line := runewidth.Truncate(strings.Join(row, " | "), max(1, w), "…")
		if i == 0 && r.mode != tk.ColorsOff {
			line = "\x1b[1m" + line + "\x1b[0m"
		}
		out = append(out, line)
	}
	return out
}

func sum(v []int) int {
	t := 0
	for _, x := range v {
		t += x
	}
	return t
}

// placeTables swaps each marker line of the rendered lines for its table.
func (r *renderer) placeTables(lines []string, tables []mdTable, width int) []string {
	if len(tables) == 0 {
		return lines
	}
	var out []string
	for _, l := range lines {
		plain := stripANSI(l)
		loc := tableMarkRe.FindStringSubmatchIndex(plain)
		if loc == nil {
			out = append(out, l)
			continue
		}
		var n int
		fmt.Sscanf(plain[loc[2]:loc[3]], "%d", &n)
		if n < 0 || n >= len(tables) {
			continue
		}
		indent := min(runewidth.StringWidth(plain[:loc[0]]), width/4)
		pad := strings.Repeat(" ", indent)
		for _, tl := range r.drawTable(tables[n], width-indent) {
			out = append(out, pad+tl)
		}
	}
	return out
}
