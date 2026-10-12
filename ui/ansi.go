package ui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// Rendered markdown and the composer come as terminal text with colour
// codes; the window is a Canvas of cells. put copies such a line onto the
// Canvas, turning the codes into cell Styles.

var basic16 = []string{
	"#000000", "#CD3131", "#0DBC79", "#E5E510", "#2472C8", "#BC3FBC", "#11A8CD", "#E5E5E5",
	"#666666", "#F14C4C", "#23D18B", "#F5F543", "#3B8EEA", "#D670D6", "#29B8DB", "#FFFFFF",
}

// xterm256 is the hex colour of an xterm palette index.
func xterm256(n int) string {
	switch {
	case n < 0 || n > 255:
		return ""
	case n < 16:
		return basic16[n]
	case n < 232:
		n -= 16
		lv := []int{0, 95, 135, 175, 215, 255}
		return fmt.Sprintf("#%02X%02X%02X", lv[n/36], lv[(n/6)%6], lv[n%6])
	}
	g := 8 + (n-232)*10
	return fmt.Sprintf("#%02X%02X%02X", g, g, g)
}

// sgrState is the Style the codes so far describe, over a base.
type sgrState struct {
	st      tk.Style
	reverse bool
}

func (s *sgrState) apply(params string, base tk.Style) {
	if params == "" {
		params = "0"
	}
	p := strings.Split(params, ";")
	num := func(i int) int {
		if i >= len(p) {
			return -1
		}
		v, err := strconv.Atoi(p[i])
		if err != nil {
			return -1
		}
		return v
	}
	color := func(i int) (string, int) { // after 38/48: 5;n or 2;r;g;b
		switch num(i) {
		case 5:
			return xterm256(num(i + 1)), i + 2
		case 2:
			r, g, b := num(i+1), num(i+2), num(i+3)
			if r < 0 || g < 0 || b < 0 {
				return "", i + 4
			}
			return fmt.Sprintf("#%02X%02X%02X", r, g, b), i + 4
		}
		return "", i + 1
	}
	for i := 0; i < len(p); {
		v := num(i)
		switch {
		case v == 0:
			s.st, s.reverse = base, false
		case v == 1:
			s.st.Bold = true
		case v == 2:
			s.st.Faint = true
		case v == 3:
			s.st.Italic = true
		case v == 4:
			s.st.Under = true
		case v == 7:
			s.reverse = true
		case v == 22:
			s.st.Bold, s.st.Faint = false, false
		case v == 23:
			s.st.Italic = false
		case v == 24:
			s.st.Under = false
		case v == 27:
			s.reverse = false
		case v >= 30 && v <= 37:
			s.st.FG = basic16[v-30]
		case v >= 90 && v <= 97:
			s.st.FG = basic16[v-90+8]
		case v == 39:
			s.st.FG = base.FG
		case v >= 40 && v <= 47:
			s.st.BG = basic16[v-40]
		case v >= 100 && v <= 107:
			s.st.BG = basic16[v-100+8]
		case v == 49:
			s.st.BG = base.BG
		case v == 38 || v == 48:
			c, next := color(i + 1)
			if v == 38 {
				s.st.FG = c
			} else {
				s.st.BG = c
			}
			i = next
			continue
		}
		i++
	}
}

func (s *sgrState) style(base tk.Style) tk.Style {
	if !s.reverse {
		return s.st
	}
	st := s.st
	fg, bg := st.FG, st.BG
	if fg == "" {
		fg = "#C7C7CC"
	}
	if bg == "" || bg == base.BG {
		bg = "#000000"
	}
	st.FG, st.BG = bg, fg
	return st
}

// put draws the coloured line s at x, y, at most w cells, over base, and
// returns the cells used.
func put(cv *tk.Canvas, x, y, w int, s string, base tk.Style) int {
	st := sgrState{st: base}
	used := 0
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
		rw := runewidth.RuneWidth(r)
		if rw == 0 {
			continue
		}
		if used+rw > w {
			break
		}
		cv.Set(x+used, y, r, st.style(base))
		used += rw
	}
	return used
}

// stripANSI is s without its colour codes.
func stripANSI(s string) string {
	if !strings.ContainsRune(s, 0x1b) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) {
			switch s[i+1] {
			case '[':
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				i = j + 1
				continue
			case ']':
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
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// codeVisual lays out the right-to-left stretches of a code line (with
// colour codes) in place: code runs left to right, so its columns, box
// drawings and indents stay where they are, and each stretch from a
// right-to-left letter to the last one before a left-to-right letter is
// shaped and turned into display order. A stretch takes the colour it
// starts with.
func codeVisual(s string) string {
	if !tk.HasRTL(s) {
		return s
	}
	type tok struct {
		esc string // a colour or link code, or "" for a rune
		r   rune
	}
	var toks []tok
	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) {
			j := i + 2
			switch s[i+1] {
			case '[':
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				j++
			case ']':
				for j < len(s) && s[j] != 0x07 && !(s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\') {
					j++
				}
				if j < len(s) && s[j] == 0x1b {
					j++
				}
				j++
			}
			j = min(j, len(s))
			toks = append(toks, tok{esc: s[i:j]})
			i = j
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		toks = append(toks, tok{r: r})
		i += size
	}
	rtl := func(t tok) bool { return t.esc == "" && tk.HasRTL(string(t.r)) }
	ltr := func(t tok) bool { return t.esc == "" && unicode.IsLetter(t.r) && !tk.HasRTL(string(t.r)) }
	var b strings.Builder
	for i := 0; i < len(toks); i++ {
		if !rtl(toks[i]) {
			if toks[i].esc != "" {
				b.WriteString(toks[i].esc)
			} else {
				b.WriteRune(toks[i].r)
			}
			continue
		}
		last := i
		for j := i + 1; j < len(toks) && !ltr(toks[j]); j++ {
			if rtl(toks[j]) {
				last = j
			}
		}
		var run []rune
		var codes strings.Builder
		for _, t := range toks[i : last+1] {
			if t.esc != "" {
				codes.WriteString(t.esc)
			} else {
				run = append(run, t.r)
			}
		}
		b.WriteString(tk.Visual(string(run)))
		b.WriteString(codes.String()) // the colour after the stretch stays right
		i = last
	}
	return b.String()
}

// rtlFirst says whether the first strong letter of s is right-to-left.
func rtlFirst(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return tk.HasRTL(string(r))
		}
	}
	return false
}
