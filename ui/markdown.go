package ui

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"

	"github.com/charmbracelet/glamour"
	gansi "github.com/charmbracelet/glamour/ansi"
	"github.com/charmbracelet/glamour/styles"
	"github.com/muesli/termenv"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// codeBlock is one fenced block of an answer.
type codeBlock struct {
	Lang, Body string
}

// fence is an opening or closing ``` / ~~~ line: its indent, the fence
// character, the run length and what follows the run.
func fence(line string) (indent int, ch byte, n int, rest string, ok bool) {
	t := strings.TrimLeft(line, " \t")
	indent = len(line) - len(t)
	if len(t) < 3 || (t[0] != '`' && t[0] != '~') {
		return 0, 0, 0, "", false
	}
	ch = t[0]
	for n < len(t) && t[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, 0, "", false
	}
	rest = strings.TrimSpace(t[n:])
	if ch == '`' && strings.Contains(rest, "`") {
		return 0, 0, 0, "", false
	}
	return indent, ch, n, rest, true
}

// fenceSpan is where one fenced block sits in md: the line of its opening
// fence, the line of its closing one (the last line when the block is
// unclosed), and the fence itself.
type fenceSpan struct {
	n, open, close int
	closed         bool
	indent, fence  string
}

// scanFences walks md's lines. An unclosed block (an answer still
// streaming) counts with what it has so far.
func scanFences(md string) ([]codeBlock, []fenceSpan) {
	var out []codeBlock
	var spans []fenceSpan
	var body []string
	in, ind, fch, flen, lang := false, 0, byte(0), 0, ""
	lines := strings.Split(md, "\n")
	for i, line := range lines {
		if !in {
			indent, ch, n, rest, ok := fence(line)
			if !ok {
				continue
			}
			in, ind, fch, flen, lang, body = true, indent, ch, n, "", nil
			if f := strings.Fields(rest); len(f) > 0 {
				lang = f[0]
			}
			spans = append(spans, fenceSpan{n: len(out) + 1, open: i, indent: line[:indent], fence: strings.Repeat(string(ch), n)})
			continue
		}
		if _, ch, n, rest, ok := fence(line); ok && ch == fch && n >= flen && rest == "" {
			out = append(out, codeBlock{Lang: lang, Body: strings.Join(body, "\n")})
			spans[len(spans)-1].close, spans[len(spans)-1].closed = i, true
			in = false
			continue
		}
		cut := 0
		for cut < ind && cut < len(line) && (line[cut] == ' ' || line[cut] == '\t') {
			cut++
		}
		body = append(body, line[cut:])
	}
	if in {
		out = append(out, codeBlock{Lang: lang, Body: strings.Join(body, "\n")})
		spans[len(spans)-1].close = len(lines) - 1
	}
	return out, spans
}

// codeBlocks are the fenced blocks of md, numbered from 1 in order.
func codeBlocks(md string) []codeBlock {
	blocks, _ := scanFences(md)
	return blocks
}

// The markers stand alone in a paragraph before and after block N, so the
// rendered view knows which lines are code and can draw the box.
const (
	codeMarkPrefix = "GPTTUICODEMARK"
	codeEndPrefix  = "GPTTUICODEEND"
)

var (
	codeMarkRe = regexp.MustCompile(codeMarkPrefix + `(\d+)`)
	codeEndRe  = regexp.MustCompile(codeEndPrefix + `(\d+)`)
)

// markCode puts a marker paragraph before and after each fenced block. A
// block still open gets its closing fence, so it renders as a block.
func markCode(md string) string {
	_, spans := scanFences(md)
	if len(spans) == 0 {
		return md
	}
	before, after := map[int]fenceSpan{}, map[int]fenceSpan{}
	for _, s := range spans {
		before[s.open] = s
		after[s.close] = s
	}
	lines := strings.Split(md, "\n")
	var b strings.Builder
	for i, l := range lines {
		if s, ok := before[i]; ok {
			fmt.Fprintf(&b, "\n%s%s%d\n\n", s.indent, codeMarkPrefix, s.n)
		}
		b.WriteString(l)
		if s, ok := after[i]; ok {
			if !s.closed {
				fmt.Fprintf(&b, "\n%s%s", s.indent, s.fence)
			}
			fmt.Fprintf(&b, "\n\n%s%s%d\n", s.indent, codeEndPrefix, s.n)
		}
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

var (
	reLink     = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	reHeading  = regexp.MustCompile(`(?m)^[ \t]{0,3}#{1,6}[ \t]+`)
	reQuote    = regexp.MustCompile(`(?m)^[ \t]*>[ \t]?`)
	reBullet   = regexp.MustCompile(`(?m)^[ \t]*[-*+][ \t]+`)
	reRule     = regexp.MustCompile(`(?m)^[ \t]*([-*_][ \t]*){3,}$`)
	reEmphasis = regexp.MustCompile("(\\*\\*|__|\\*|_|~~|`)")
	reTableSep = regexp.MustCompile(`(?m)^[ \t]*\|?[ \t:|-]+\|[ \t:|-]*$`)
	reBlank    = regexp.MustCompile(`\n{3,}`)
)

// plainText is md as words to read aloud: code blocks, marks and links'
// targets go; the words stay.
func plainText(md string) string {
	md = prepare(md)
	var keep []string
	in, fch, flen := false, byte(0), 0
	for _, l := range strings.Split(md, "\n") {
		if !in {
			if _, ch, n, _, ok := fence(l); ok {
				in, fch, flen = true, ch, n
				continue
			}
			keep = append(keep, l)
			continue
		}
		if _, ch, n, rest, ok := fence(l); ok && ch == fch && n >= flen && rest == "" {
			in = false
		}
	}
	s := strings.Join(keep, "\n")
	s = reLink.ReplaceAllString(s, "$1")
	s = reTableSep.ReplaceAllString(s, "")
	s = reRule.ReplaceAllString(s, "")
	s = reHeading.ReplaceAllString(s, "")
	s = reQuote.ReplaceAllString(s, "")
	s = reBullet.ReplaceAllString(s, "")
	s = reEmphasis.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "|", " ")
	s = reBlank.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// renderer turns markdown into terminal lines at a width, with the code
// blocks highlighted, and keeps what it rendered.
type renderer struct {
	mode  tk.ColorMode
	dark  bool
	tr    map[int]*glamour.TermRenderer
	cache map[uint64]rendered
}

// rendered is markdown as terminal lines, with the cells each line's links
// cover and the links of the whole text.
type rendered struct {
	lines []string
	spans [][]linkSpan
	links []link
}

func newRenderer(mode tk.ColorMode, dark bool) *renderer {
	return &renderer{mode: mode, dark: dark, tr: map[int]*glamour.TermRenderer{}, cache: map[uint64]rendered{}}
}

// codeMargin is the indent glamour gives code; the box takes it off.
const codeMargin = 2

func uintPtr(u uint) *uint { return &u }

func (r *renderer) term(width int) *glamour.TermRenderer {
	if t := r.tr[width]; t != nil {
		return t
	}
	var st gansi.StyleConfig
	profile := termenv.TrueColor
	switch {
	case r.mode == tk.ColorsOff:
		st, profile = styles.NoTTYStyleConfig, termenv.Ascii
	case r.dark:
		st = styles.DarkStyleConfig
	default:
		st = styles.LightStyleConfig
	}
	if r.mode == tk.Colors256 {
		profile = termenv.ANSI256
	}
	st.Document.Margin = uintPtr(0)
	st.CodeBlock.Margin = uintPtr(codeMargin)
	st.Document.BlockPrefix, st.Document.BlockSuffix = "", ""
	t, err := glamour.NewTermRenderer(glamour.WithStyles(st), glamour.WithColorProfile(profile), glamour.WithWordWrap(width))
	if err != nil {
		return nil
	}
	r.tr[width] = t
	return t
}

// lines is md rendered at width, one terminal line each, with the code
// block markers in place.
func (r *renderer) lines(md string, width int) []string { return r.render(md, width).lines }

// render is lines with the links: each is underlined, and its cells are
// listed per line.
func (r *renderer) render(md string, width int) rendered {
	width = max(width, 10)
	h := fnv.New64a()
	fmt.Fprintf(h, "%d\x00%s", width, md)
	key := h.Sum64()
	if res, ok := r.cache[key]; ok {
		return res
	}
	var out string
	marked, links := linkify(prepare(md))
	src, tables := markTables(marked)
	if t := r.term(width); t != nil {
		if s, err := t.Render(markCode(src)); err == nil {
			out = s
		}
	}
	if out == "" {
		out = strings.Join(tk.Wrap(md, width), "\n")
	}
	lines := r.placeTables(strings.Split(strings.TrimRight(out, "\n "), "\n"), tables, width)
	for len(lines) > 0 && strings.TrimSpace(stripANSI(lines[0])) == "" {
		lines = lines[1:]
	}
	lines, spans := readMarks(lines)
	if len(r.cache) > 400 {
		r.cache = map[uint64]rendered{}
	}
	res := rendered{lines: lines, spans: spans, links: links}
	r.cache[key] = res
	return res
}
