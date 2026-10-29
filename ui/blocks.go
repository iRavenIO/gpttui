package ui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// ChatGPT's web page puts a copy button on every block of an answer;
// gpttui had one only on code, so a table, a list or a quote could be
// copied just by dragging over it. blocksOf takes an answer apart into the
// blocks a person would want whole.
//
// What goes on the clipboard is always the markdown of the block, never the
// drawn row: a table pastes as a table, a list as a list, and a Persian
// line the right way round. The drawn rows only have to know which block
// they belong to, so a block can be framed and labelled.

type blockKind int

const (
	blkParagraph blockKind = iota
	blkHeading
	blkList
	blkQuote
	blkTable
	blkCode
	blkRule // not copyable: a rule is a line, not something to paste
)

func (k blockKind) String() string {
	switch k {
	case blkHeading:
		return "heading"
	case blkList:
		return "list"
	case blkQuote:
		return "quote"
	case blkTable:
		return "table"
	case blkCode:
		return "code"
	case blkRule:
		return "rule"
	}
	return "text"
}

// mdBlock is one block of an answer.
type mdBlock struct {
	n     int       // 1-based, over the copyable blocks of the message
	kind  blockKind //
	lang  string    // the language of a code block
	src   string    // the markdown to copy
	code  int       // 1-based among the code blocks only, 0 for the rest
	words string    // its words, folded, to tell which rows came from it
}

// label is what the action row, the box edge and the ":" line call the
// block.
func (b mdBlock) label() string {
	switch b.kind {
	case blkCode:
		return firstOf(b.lang, "code")
	case blkHeading:
		if h := strings.TrimSpace(reHeading.ReplaceAllString(firstLine(b.src), "")); h != "" {
			return h
		}
		return "Heading"
	case blkTable:
		return "Table"
	case blkList:
		return "List"
	case blkQuote:
		return "Quote"
	}
	return "Text"
}

// kindName is the word ":copy" takes for this block ("table", "code", ...).
func (b mdBlock) kindName() string { return b.kind.String() }

func firstLine(s string) string { return strings.SplitN(s, "\n", 2)[0] }

// clipLabel is s cut so that it draws in at most w cells. A heading's own
// words make the best label for its block, and some headings are long; the
// row under the answer has one line for all of them.
func clipLabel(s string, w int) string {
	if tk.Layout(s).Width <= w {
		return s
	}
	rs := []rune(s)
	for n := len(rs) - 1; n > 0; n-- {
		if tk.Layout(string(rs[:n])).Width+1 <= w {
			return strings.TrimRight(string(rs[:n]), " ") + "…"
		}
	}
	return "…"
}

var (
	reOrdered = regexp.MustCompile(`^[ \t]*\d+[.)][ \t]+`)
	reSetext  = regexp.MustCompile(`^[ \t]*(=+|-+)[ \t]*$`)
	reWords   = regexp.MustCompile(`[^\p{L}\p{N}]+`)
)

// kindOf reads what a block is from its first lines.
func kindOf(lines []string) blockKind {
	if len(lines) == 0 {
		return blkParagraph
	}
	first := lines[0]
	switch {
	case reRule.MatchString(first):
		return blkRule
	case reHeading.MatchString(first):
		return blkHeading
	case reQuote.MatchString(first):
		return blkQuote
	case reBullet.MatchString(first), reOrdered.MatchString(first):
		return blkList
	case len(lines) > 1 && reSetext.MatchString(lines[1]) && strings.TrimSpace(first) != "":
		return blkHeading
	}
	if len(lines) > 1 && strings.Contains(first, "|") {
		if align, ok := delimAlign(lines[1]); ok && len(splitRow(first)) == len(align) {
			return blkTable
		}
	}
	return blkParagraph
}

// folded is s as the words it holds, lower case and without punctuation, so
// a drawn row can be matched against the block it came from however the
// renderer dressed it up.
func folded(s string) string {
	return " " + strings.Trim(fold(reWords.ReplaceAllString(s, " ")), " ") + " "
}

// blocksOf takes md apart into its blocks, numbered from 1 in the order
// they are written. A whole list is one block: ChatGPT's own page does not
// let you copy a single bullet either.
func blocksOf(md string) []mdBlock {
	bodies, spans := scanFences(md)
	opens := map[int]fenceSpan{}
	for _, s := range spans {
		opens[s.open] = s
	}
	lines := strings.Split(md, "\n")
	var out []mdBlock
	for i := 0; i < len(lines); {
		if s, ok := opens[i]; ok {
			b := mdBlock{kind: blkCode, code: s.n}
			if s.n >= 1 && s.n <= len(bodies) {
				b.lang, b.src = bodies[s.n-1].Lang, bodies[s.n-1].Body
			}
			out = append(out, b)
			i = max(s.close+1, i+1)
			continue
		}
		if strings.TrimSpace(lines[i]) == "" {
			i++
			continue
		}
		j := i
		for j < len(lines) && strings.TrimSpace(lines[j]) != "" {
			if _, ok := opens[j]; ok && j > i {
				break
			}
			j++
		}
		run := lines[i:j]
		out = append(out, mdBlock{kind: kindOf(run), src: strings.Join(run, "\n")})
		i = j
	}
	out = mergeLists(out)
	n := 0
	for i := range out {
		out[i].words = folded(out[i].src)
		if out[i].kind == blkRule {
			continue
		}
		n++
		out[i].n = n
	}
	return out
}

// mergeLists joins the parts of a list that blank lines broke up, so a
// loose list copies as one list.
func mergeLists(in []mdBlock) []mdBlock {
	var out []mdBlock
	for _, b := range in {
		if len(out) > 0 && b.kind == blkList && out[len(out)-1].kind == blkList {
			out[len(out)-1].src += "\n\n" + b.src
			continue
		}
		out = append(out, b)
	}
	return out
}

// worthPills says whether the row under the answer should list its blocks.
// An answer that is one paragraph has nothing to offer there: copying its
// only block is what y already does.
func worthPills(blocks []mdBlock) bool {
	if len(blocks) == 0 {
		return false
	}
	if len(blocks) == 1 {
		switch blocks[0].kind {
		case blkParagraph, blkHeading:
			return false
		}
	}
	return true
}

// matchBlock is the block the drawn row text came from, looked for from
// block at onward. A row is a wrapped piece of its block, so one of its
// longer words is enough to find it; looking only forward keeps the rows in
// step with the answer, and a row no block claims stays with the one
// before. Code is not matched here: its rows are placed exactly, by the
// markers the renderer leaves around them.
func matchBlock(blocks []mdBlock, at int, text string) int {
	w := longWord(text)
	if w == "" {
		return at
	}
	for j := at; j < len(blocks); j++ {
		if blocks[j].kind == blkCode {
			break
		}
		if strings.Contains(blocks[j].words, " "+w+" ") {
			return j
		}
	}
	return at
}

// blockNum is the copy number of block at, or 0.
func blockNum(blocks []mdBlock, at int) int {
	if at < 0 || at >= len(blocks) {
		return 0
	}
	return blocks[at].n
}

// longWord is the longest word of a drawn row, folded the way a block's
// words are, so the two can be compared.
func longWord(text string) string {
	best := ""
	for _, w := range strings.Fields(folded(text)) {
		if len([]rune(w)) > len([]rune(best)) {
			best = w
		}
	}
	if len([]rune(best)) < 2 {
		return ""
	}
	return best
}

// copyable are the blocks of md that can be copied, in order.
func copyableBlocks(md string) []mdBlock {
	var out []mdBlock
	for _, b := range blocksOf(md) {
		if b.n > 0 {
			out = append(out, b)
		}
	}
	return out
}

// payload is what block b puts on the clipboard. A table can also be
// asked for as tab-separated cells, which is what a spreadsheet wants.
func (b mdBlock) payload(form string) (string, error) {
	switch form {
	case "":
		return b.src, nil
	case "tsv", "cells":
		if b.kind != blkTable {
			return "", fmt.Errorf("only a table can be copied as %s; block %d is a %s", form, b.n, b.kindName())
		}
		return tsvOf(b.src), nil
	case "md", "markdown":
		return b.src, nil
	}
	return "", fmt.Errorf("a block is copied as markdown, or a table as tsv, not as %q", form)
}

// copyCommand is ":copy": alone the whole answer, a number one block of
// it, a kind the first block of that kind ("table", "code 2"), and a form
// after either asks for another shape of it (":copy table 1 tsv").
func (m *window) copyCommand(args []string) tea.Cmd {
	if len(args) == 0 {
		return m.copyAnswer()
	}
	msg, ok := m.selected()
	if !ok {
		return m.say("Nothing to copy: choose a message first", true)
	}
	blocks := copyableBlocks(m.display(msg.Text))
	rest := args[1:]
	if n, err := strconv.Atoi(args[0]); err == nil {
		return m.copyBlock(n, strings.ToLower(strings.Join(rest, " ")))
	}
	kind := strings.ToLower(args[0])
	var of []mdBlock
	for _, b := range blocks {
		if b.kindName() == kind || (kind == "text" && b.kind == blkParagraph) {
			of = append(of, b)
		}
	}
	if len(of) == 0 {
		return m.say(fmt.Sprintf("This answer has no %s; :copy N copies block N, tab lists them", kind), true)
	}
	which := 1
	if len(rest) > 0 {
		if n, err := strconv.Atoi(rest[0]); err == nil {
			which, rest = n, rest[1:]
		}
	}
	if which < 1 || which > len(of) {
		return m.say(fmt.Sprintf("This answer has %s, not %d", plural(len(of), kind), which), true)
	}
	return m.copyBlock(of[which-1].n, strings.ToLower(strings.Join(rest, " ")))
}

// tsvOf is a markdown table as tab-separated cells, its delimiter row left
// out.
func tsvOf(src string) string {
	var out []string
	for i, l := range strings.Split(src, "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if i == 1 {
			if _, ok := delimAlign(l); ok {
				continue
			}
		}
		cells := splitRow(l)
		for k, c := range cells {
			cells[k] = strings.TrimSpace(reCellLink.ReplaceAllString(c, "$1"))
		}
		out = append(out, strings.Join(cells, "\t"))
	}
	return strings.Join(out, "\n")
}
