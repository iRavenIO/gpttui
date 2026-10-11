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

// scanFences walks md's lines and calls open (when set) at each opening
// fence with the block number (from 1) and the line index. An unclosed
// block (an answer still streaming) counts with what it has so far.
func scanFences(md string, open func(n, line int)) []codeBlock {
	var out []codeBlock
	var body []string
	in, ind, fch, flen, lang := false, 0, byte(0), 0, ""
	for i, line := range strings.Split(md, "\n") {
		if !in {
			indent, ch, n, rest, ok := fence(line)
			if !ok {
				continue
			}
			in, ind, fch, flen, lang, body = true, indent, ch, n, "", nil
			if f := strings.Fields(rest); len(f) > 0 {
				lang = f[0]
			}
			if open != nil {
				open(len(out)+1, i)
			}
			continue
		}
		if _, ch, n, rest, ok := fence(line); ok && ch == fch && n >= flen && rest == "" {
			out = append(out, codeBlock{Lang: lang, Body: strings.Join(body, "\n")})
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
	}
	return out
}

// codeBlocks are the fenced blocks of md, numbered from 1 in order.
func codeBlocks(md string) []codeBlock { return scanFences(md, nil) }

// codeMarkPrefix stands alone in a paragraph before block N, so the
// rendered view can put the block's label in its place.
const codeMarkPrefix = "GPTTUICODEMARK"

var codeMarkRe = regexp.MustCompile(codeMarkPrefix + `(\d+)`)

// markCode puts a marker paragraph before each fenced block.
func markCode(md string) string {
	at := map[int]int{} // line -> block number
	scanFences(md, func(n, line int) { at[line] = n })
	if len(at) == 0 {
		return md
	}
	lines := strings.Split(md, "\n")
	var b strings.Builder
	for i, l := range lines {
		if n, ok := at[i]; ok {
			indent := l[:len(l)-len(strings.TrimLeft(l, " \t"))]
			fmt.Fprintf(&b, "\n%s%s%d\n\n", indent, codeMarkPrefix, n)
		}
		b.WriteString(l)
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
	cache map[uint64][]string
}

func newRenderer(mode tk.ColorMode, dark bool) *renderer {
	return &renderer{mode: mode, dark: dark, tr: map[int]*glamour.TermRenderer{}, cache: map[uint64][]string{}}
}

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
func (r *renderer) lines(md string, width int) []string {
	width = max(width, 10)
	h := fnv.New64a()
	fmt.Fprintf(h, "%d\x00%s", width, md)
	key := h.Sum64()
	if l, ok := r.cache[key]; ok {
		return l
	}
	var out string
	if t := r.term(width); t != nil {
		if s, err := t.Render(markCode(md)); err == nil {
			out = s
		}
	}
	if out == "" {
		out = strings.Join(tk.Wrap(md, width), "\n")
	}
	lines := strings.Split(strings.TrimRight(out, "\n "), "\n")
	for len(lines) > 0 && strings.TrimSpace(stripANSI(lines[0])) == "" {
		lines = lines[1:]
	}
	if len(r.cache) > 400 {
		r.cache = map[uint64][]string{}
	}
	r.cache[key] = lines
	return lines
}
