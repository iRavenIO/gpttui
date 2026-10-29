package ui

import (
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// A rendered answer arrives as terminal text with colour codes in it. To
// hang such a line from the right margin we have to take it apart first:
// the codes are not letters and cannot travel with them, and the colour,
// the bold and the underline of a letter have to end up wherever the layout
// puts that letter. Drawing the stripped text instead — which is what used
// to happen — gave Persian answers no headings, no links and no indent.

// styled is a coloured line taken apart: its text, and the style each rune
// of it carries.
type styled struct {
	text   []rune
	styles []tk.Style
	base   tk.Style
}

// takeApart reads a line with colour codes into its runes and their styles.
func takeApart(s string, base tk.Style) styled {
	out := styled{base: base}
	st := sgrState{st: base}
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) {
			switch s[i+1] {
			case '[': // CSI ... final byte
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j < len(s) && s[j] == 'm' {
					st.apply(s[i+2:j], base)
				}
				i = j + 1
				continue
			case ']': // OSC ... BEL or ESC \
				j := i + 2
				for j < len(s) && s[j] != 0x07 && !(s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\') {
					j++
				}
				if j < len(s) && s[j] == 0x1b {
					j++
				}
				i = j + 1
				continue
			}
			i += 2
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		if r == '\t' {
			r = ' '
		}
		if unicode.IsControl(r) {
			continue
		}
		out.text = append(out.text, r)
		out.styles = append(out.styles, st.style(base))
	}
	return out
}

func (sl styled) String() string { return string(sl.text) }

// trimRight is the line without the blanks at its end, which would
// otherwise hold a right-aligned line away from the margin. A blank that
// carries a style of its own stays: that is where the composer draws its
// caret.
//
// The blanks at the *start* stay as they are. They are how the renderer
// marks a list item or a quote, and in a right-to-left line they belong on
// the right: laying the line out puts them there, so the nesting still
// shows and the text still reaches the margin.
func (sl styled) trimRight() styled {
	// The renderer pads every line out to the full width, and that padding
	// carries the document's colour, so "has a style of its own" is not
	// enough to tell a blank apart: only a background or an underline
	// draws anything in a blank cell.
	blank := func(i int) bool {
		st := sl.styles[i]
		return sl.text[i] == ' ' && st.BG == sl.base.BG && !st.Under
	}
	b := len(sl.text)
	for b > 0 && blank(b-1) {
		b--
	}
	return styled{text: sl.text[:b], styles: sl.styles[:b], base: sl.base}
}

// drawn is a line as it was put on the screen: where it starts and the map
// from its columns to the runes of its text.
type drawn struct {
	line tk.Line
	sl   styled
	x0   int // the screen column the line starts at
}

// at is the rune of the text drawn in screen column x, or -1.
func (d drawn) at(x int) int { return d.line.Logical(x - d.x0) }

// runeAt turns a cell of the rendered line, as the link marks counted
// them, into the rune of the text that sits there.
func (d drawn) runeAt(cell int) int {
	n := 0
	for i, r := range d.sl.text {
		if n >= cell {
			return i
		}
		n += runewidth.RuneWidth(r)
	}
	return len(d.sl.text)
}

// span is the screen columns [x0, x1) of the runes [from, to) of the text.
// A stretch of text need not be one stretch of columns in a line that
// changes direction, so every stretch it covers is returned.
func (d drawn) span(from, to int) [][2]int {
	var out [][2]int
	for c := 0; c < len(d.line.At); c++ {
		i := d.line.At[c]
		if i < from || i >= to {
			continue
		}
		end := c
		for end < len(d.line.At) && d.line.At[end] >= from && d.line.At[end] < to {
			end++
		}
		out = append(out, [2]int{d.x0 + c, d.x0 + end})
		c = end
	}
	return out
}

// cut is the text of the line in screen columns [from, to), in the order it
// is written, not the order it is drawn: what is copied has to paste the
// right way round.
func (d drawn) cut(from, to int) string {
	var b strings.Builder
	for i, c := range d.line.Cols {
		if c < 0 || i >= len(d.sl.text) {
			continue
		}
		if c += d.x0; c >= from && c < to {
			b.WriteRune(d.sl.text[i])
		}
	}
	return b.String()
}

// drawStyled puts a laid-out line on the canvas from x, giving every drawn
// rune the style of the rune of the text it came from.
func drawStyled(cv *tk.Canvas, x, y, w int, l tk.Line, sl styled) {
	used := 0
	for j, r := range []rune(l.Drawn) {
		st := sl.base
		if j < len(l.From) {
			if i := l.From[j]; i >= 0 && i < len(sl.styles) {
				st = sl.styles[i]
			}
		}
		rw := runewidth.RuneWidth(r)
		if rw == 0 {
			if used > 0 {
				cv.Comb(x+used-1, y, r)
			}
			continue
		}
		if used+rw > w {
			break
		}
		cv.Set(x+used, y, r, st)
		used += rw
	}
}

// layOut lays a coloured line out in w cells reading in direction d, and
// returns it with where it should be drawn inside [x, x+w). A line that
// reads right to left hangs from the right margin, keeping its indent as a
// margin on that side so a nested list still looks nested.
func layOut(text string, x, w int, d tk.Dir, base tk.Style) drawn {
	sl := takeApart(text, base)
	if d != tk.DirRTL {
		return drawn{line: tk.FitDir(sl.String(), w, d), sl: sl, x0: x}
	}
	sl = sl.trimRight()
	l := tk.FitDir(sl.String(), w, tk.DirRTL)
	return drawn{line: l, sl: sl, x0: x + w - l.Width}
}

// --- the mode ---------------------------------------------------------------------

// rtlModes are what GPTTUI_RTL and ":rtl" take.
var rtlModes = []struct {
	name, help string
	mode       tk.Mode
}{
	{"shape", "join the letters and lay the line out here (every terminal we know)", tk.ModeShape},
	{"off", "hand the text to the terminal untouched, if it lays Arabic out itself", tk.ModeOff},
}

// setRTLFromEnv reads GPTTUI_RTL. No terminal we run in joins Arabic-script
// letters or puts a right-to-left line in reading order, so shaping stays
// the default; the setting is here to turn ours off for one that does.
func setRTLFromEnv() {
	want := strings.ToLower(strings.TrimSpace(os.Getenv("GPTTUI_RTL")))
	for _, m := range rtlModes {
		if want == m.name {
			tk.SetMode(m.mode)
			return
		}
	}
	tk.SetMode(tk.ModeShape)
}

// rtlName is the name of the mode in use.
func rtlName() string {
	for _, m := range rtlModes {
		if m.mode == tk.CurrentMode() {
			return m.name
		}
	}
	return "shape"
}

// setRTL is ":rtl [MODE]": choose how right-to-left text is drawn, or say
// which way it is being drawn now. It takes effect on the next frame, so
// both can be compared on the same answer.
func (m *window) setRTL(args []string) tea.Cmd {
	if len(args) == 0 {
		return m.say("Right-to-left text: "+rtlName()+" (:rtl shape or :rtl off)", false)
	}
	want := strings.ToLower(args[0])
	for _, r := range rtlModes {
		if r.name == want {
			tk.SetMode(r.mode)
			return m.say("Right-to-left text: "+r.name+" — "+r.help, false)
		}
	}
	return m.say("Right-to-left text is drawn shape or off, not "+want, true)
}
