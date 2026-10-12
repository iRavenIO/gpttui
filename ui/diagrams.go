package ui

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/mattn/go-runewidth"
)

// Drawings for the terminal: a line chart as a plot, a pie as one stacked
// bar, a mermaid flowchart as a tree. Each is a fenced text block, so the
// layout is kept as drawn.

func textBlock(s string) string { return "\n\n```text\n" + strings.TrimRight(s, "\n") + "\n```\n" }

// linePlot draws the series as markers on a grid, joined by dots, with the
// value range on the left and the labels under the points.
func linePlot(labels []string, names []string, series [][]float64) string {
	const rows = 9
	n := len(labels)
	if n == 0 || len(series) == 0 {
		return ""
	}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, s := range series {
		for _, v := range s {
			lo, hi = math.Min(lo, v), math.Max(hi, v)
		}
	}
	if lo > 0 && lo < hi*0.5 {
		lo = 0 // a chart that starts near zero keeps its zero
	}
	if hi == lo {
		hi = lo + 1
	}
	cw := 4
	for _, l := range labels {
		cw = max(cw, runewidth.StringWidth(l)+2)
	}
	width := n * cw
	grid := make([][]rune, rows)
	for r := range grid {
		grid[r] = []rune(strings.Repeat(" ", width))
	}
	marks := []rune("●◆■▲")
	rowOf := func(v float64) int { return int(math.Round((hi - v) / (hi - lo) * float64(rows-1))) }
	for si, s := range series {
		mk := marks[si%len(marks)]
		for i := 0; i < n && i < len(s); i++ {
			x := i*cw + cw/2
			if i+1 < n && i+1 < len(s) {
				x2 := (i+1)*cw + cw/2
				for c := x + 1; c < x2; c++ {
					f := float64(c-x) / float64(x2-x)
					r := rowOf(s[i] + (s[i+1]-s[i])*f)
					if grid[r][c] == ' ' {
						grid[r][c] = '·'
					}
				}
			}
			grid[rowOf(s[i])][x] = mk
		}
	}
	top, bottom := formatNumber(hi), formatNumber(lo)
	mid := formatNumber((hi + lo) / 2)
	lw := max(len(top), len(bottom), len(mid))
	var b strings.Builder
	for r := 0; r < rows; r++ {
		lab := ""
		switch r {
		case 0:
			lab = top
		case rows / 2:
			lab = mid
		case rows - 1:
			lab = bottom
		}
		fmt.Fprintf(&b, "%*s ┤%s\n", lw, lab, strings.TrimRight(string(grid[r]), " "))
	}
	fmt.Fprintf(&b, "%*s └%s\n", lw, "", strings.Repeat("─", width))
	b.WriteString(strings.Repeat(" ", lw+2))
	for _, l := range labels {
		pad := cw - runewidth.StringWidth(l)
		b.WriteString(strings.Repeat(" ", pad/2) + l + strings.Repeat(" ", pad-pad/2))
	}
	b.WriteString("\n")
	if len(series) > 1 {
		var lg []string
		for i, nme := range names {
			lg = append(lg, string(marks[i%len(marks)])+" "+nme)
		}
		b.WriteString("\n" + strings.Join(lg, "   ") + "\n")
	}
	return textBlock(b.String())
}

// pieBar is the shares as one bar, each slice in its own pattern, with a
// legend line per slice.
func pieBar(names []string, vals []float64) string {
	const total = 48
	var sum float64
	for _, v := range vals {
		sum += v
	}
	if sum <= 0 {
		return ""
	}
	glyphs := []rune("█▓▒░▚▞▌▐")
	type part struct {
		i    int
		n    int
		frac float64
	}
	parts := make([]part, len(vals))
	used := 0
	for i, v := range vals {
		x := v / sum * total
		parts[i] = part{i: i, n: int(x), frac: x - math.Floor(x)}
		used += parts[i].n
	}
	order := make([]int, len(parts))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return parts[order[a]].frac > parts[order[b]].frac })
	for k := 0; used < total && k < len(order); k++ {
		parts[order[k]].n++
		used++
	}
	var bar, legend strings.Builder
	w := 0
	for _, n := range names {
		w = max(w, runewidth.StringWidth(n))
	}
	for i, p := range parts {
		g := glyphs[i%len(glyphs)]
		bar.WriteString(strings.Repeat(string(g), p.n))
		pad := w - runewidth.StringWidth(names[i])
		fmt.Fprintf(&legend, "%c %s%s  %s  %s%%\n", g, names[i], strings.Repeat(" ", pad), formatNumber(vals[i]), trimFloat(vals[i]/sum*100, 1))
	}
	return textBlock("╭" + strings.Repeat("─", total) + "╮\n│" + bar.String() + "│\n╰" + strings.Repeat("─", total) + "╯\n" + legend.String())
}

// --- mermaid flowcharts -------------------------------------------------------

var (
	reMermaidHead = regexp.MustCompile(`(?i)^\s*(flowchart|graph)\b`)
	reMermaidNode = regexp.MustCompile(`^\s*([A-Za-z0-9_]+)\s*(?:\[\[?"?([^\]"]*)"?\]?\]|\(\(?\[?"?([^)"\]]*)"?\]?\)?\)|\{"?([^}"]*)"?\}|>"?([^\]"]*)"?\])?\s*$`)
	reMermaidLink = regexp.MustCompile(`\s*(?:<?(?:-{2,}|={2,}|-\.+-?)>?)\s*(?:\|([^|]*)\|)?\s*`)
	reMermaidBR   = regexp.MustCompile(`(?i)<br\s*/?>`)
)

type flowNode struct {
	id, label string
	kids      []flowEdge
}
type flowEdge struct {
	to    string
	label string
}

// flowTree reads a mermaid flowchart and draws it as a tree; "" when the
// diagram is of another kind or cannot be read.
func flowTree(src string) string {
	lines := strings.Split(src, "\n")
	if len(lines) == 0 || !reMermaidHead.MatchString(lines[0]) {
		return ""
	}
	nodes := map[string]*flowNode{}
	var order []string
	indeg := map[string]int{}
	node := func(tok string) (string, bool) {
		m := reMermaidNode.FindStringSubmatch(tok)
		if m == nil {
			return "", false
		}
		n := nodes[m[1]]
		if n == nil {
			n = &flowNode{id: m[1], label: m[1]}
			nodes[m[1]] = n
			order = append(order, m[1])
		}
		for _, l := range m[2:] {
			if l != "" {
				n.label = strings.TrimSpace(reMermaidBR.ReplaceAllString(l, " "))
				break
			}
		}
		return m[1], true
	}
	edges := 0
	for _, raw := range lines[1:] {
		l := strings.TrimSpace(raw)
		if l == "" || strings.HasPrefix(l, "%%") || regexp.MustCompile(`^(subgraph|end|classDef|class|style|linkStyle|click|direction)\b`).MatchString(l) {
			continue
		}
		l = strings.TrimSuffix(l, ";")
		locs := reMermaidLink.FindAllStringSubmatchIndex(l, -1)
		if len(locs) == 0 {
			node(l)
			continue
		}
		prev, last := "", 0
		parts := make([]string, 0, len(locs)+1)
		labels := []string{""}
		for _, loc := range locs {
			parts = append(parts, l[last:loc[0]])
			lab := ""
			if loc[2] >= 0 {
				lab = strings.TrimSpace(l[loc[2]:loc[3]])
			}
			labels = append(labels, lab)
			last = loc[1]
		}
		parts = append(parts, l[last:])
		for i, p := range parts {
			id, ok := node(p)
			if !ok {
				return ""
			}
			if prev != "" {
				nodes[prev].kids = append(nodes[prev].kids, flowEdge{to: id, label: labels[i]})
				indeg[id]++
				edges++
			}
			prev = id
		}
	}
	if edges == 0 || len(order) == 0 {
		return ""
	}
	var b strings.Builder
	seen := map[string]bool{}
	var walk func(id, prefix, edgeLabel string, top bool, last bool)
	walk = func(id, prefix, edgeLabel string, top bool, last bool) {
		n := nodes[id]
		text := n.label
		if edgeLabel != "" {
			text = "(" + edgeLabel + ") " + text
		}
		switch {
		case top:
			b.WriteString(text)
		case last:
			b.WriteString(prefix + "└─▶ " + text)
		default:
			b.WriteString(prefix + "├─▶ " + text)
		}
		if seen[id] {
			if len(n.kids) > 0 {
				b.WriteString("  ↩")
			}
			b.WriteString("\n")
			return
		}
		seen[id] = true
		b.WriteString("\n")
		childPrefix := prefix
		if !top {
			if last {
				childPrefix += "    "
			} else {
				childPrefix += "│   "
			}
		}
		for i, e := range n.kids {
			walk(e.to, childPrefix, e.label, false, i == len(n.kids)-1)
		}
	}
	rootsDone := 0
	for _, id := range order {
		if indeg[id] == 0 && !seen[id] {
			if rootsDone > 0 {
				b.WriteString("\n")
			}
			walk(id, "", "", true, true)
			rootsDone++
		}
	}
	for _, id := range order { // a cycle with no entry point
		if !seen[id] {
			walk(id, "", "", true, true)
		}
	}
	return textBlock(b.String())
}

// renderMermaid adds a drawing after each mermaid flowchart block of md,
// which stays as the source.
func renderMermaid(md string) string {
	if !strings.Contains(md, "mermaid") {
		return md
	}
	lines := strings.Split(md, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		_, ch, n, info, ok := fence(lines[i])
		out = append(out, lines[i])
		if !ok || !strings.EqualFold(strings.Fields(info + " x")[0], "mermaid") {
			if ok { // copy a code block of another language as it is
				for i+1 < len(lines) {
					i++
					out = append(out, lines[i])
					if _, c2, n2, rest, ok2 := fence(lines[i]); ok2 && c2 == ch && n2 >= n && rest == "" {
						break
					}
				}
			}
			continue
		}
		var body []string
		for i+1 < len(lines) {
			i++
			out = append(out, lines[i])
			if _, c2, n2, rest, ok2 := fence(lines[i]); ok2 && c2 == ch && n2 >= n && rest == "" {
				break
			}
			body = append(body, lines[i])
		}
		if d := flowTree(strings.Join(body, "\n")); d != "" {
			out = append(out, strings.Split(strings.TrimRight(d, "\n"), "\n")...)
		}
	}
	return strings.Join(out, "\n")
}
