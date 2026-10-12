package ui

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	"gitlab.com/koushamad/gpttui/web"
	"gitlab.com/koushamad/tuikit/cmdline"
)

// Links in an answer. Before the markdown is rendered each link is wrapped
// in zero-width marks that carry its number; the renderer wraps and styles
// the text as it likes, and afterwards the marks are read back: they give
// the cells each link covers (for clicks) and are taken out. Links in code
// are left alone.

const (
	markOpen  = '⁠' // starts a link; bits follow, then markEnd
	markBit0  = '⁢'
	markBit1  = '⁣'
	markEnd   = '⁡'
	markClose = '⁤' // ends a link
)

// link is one web address of an answer, in order of first appearance.
type link struct {
	URL   string
	Text  string // what the answer called it ("" for a bare address)
	Image bool   // an ![image](url)
}

// linkSpan is the cells [x0,x1) of a rendered line that belong to link n.
type linkSpan struct{ x0, x1, link int }

func encodeMark(n int) string {
	var b strings.Builder
	b.WriteRune(markOpen)
	for bit := 15; bit >= 0; bit-- {
		if n>>bit&1 == 1 {
			b.WriteRune(markBit1)
		} else {
			b.WriteRune(markBit0)
		}
	}
	b.WriteRune(markEnd)
	return b.String()
}

var (
	reLinkAny  = regexp.MustCompile("(!?)\\[([^\\]\\n]*)\\]\\(\\s*<?((?:[^\\s()>]|\\([^\\s()]*\\))+)>?(?:\\s+\"[^\"]*\")?\\s*\\)|<(https?://[^\\s<>]+)>|(https?://[^\\s<>\"'`\\]\\[)(]+(?:\\([^\\s<>)]*\\)[^\\s<>\"'`\\]\\[)(]*)*)")
	reInlineCd = regexp.MustCompile("`[^`\\n]*`")
)

// linkify marks the links of md and lists them. Code, fenced or inline,
// stays as it was.
func linkify(md string) (string, []link) {
	var links []link
	index := map[string]int{}
	add := func(l link) int {
		if i, ok := index[l.URL]; ok {
			if links[i].Text == "" {
				links[i].Text = l.Text
			}
			links[i].Image = links[i].Image && l.Image
			return i
		}
		index[l.URL] = len(links)
		links = append(links, l)
		return len(links) - 1
	}
	chunk := func(s string) string {
		return reLinkAny.ReplaceAllStringFunc(s, func(m string) string {
			sub := reLinkAny.FindStringSubmatch(m)
			var text, raw string
			bang := false
			switch {
			case sub[3] != "":
				bang, text, raw = sub[1] == "!", sub[2], sub[3]
			case sub[4] != "":
				raw = sub[4]
			default:
				raw = sub[5]
			}
			tail := ""
			if sub[3] == "" && sub[4] == "" { // a bare address: not its closing punctuation
				trimmed := strings.TrimRight(raw, ".,;:!?")
				tail, raw = raw[len(trimmed):], trimmed
			}
			if _, err := web.CheckURL(raw); err != nil {
				if bang {
					return "▣ " + text
				}
				if text != "" {
					return text
				}
				return m
			}
			if bang {
				add(link{URL: raw, Text: text, Image: true})
				if text == "" {
					text = "picture"
				}
				return "▣ " + text + tail
			}
			shown := text
			if shown == "" {
				shown = shortURL(raw)
			}
			n := add(link{URL: raw, Text: text})
			return encodeMark(n) + shown + string(markClose) + tail
		})
	}
	var out []string
	inFence, ch, flen := false, byte(0), 0
	for _, line := range strings.Split(md, "\n") {
		if _, c, n, rest, ok := fence(line); ok && (!inFence || (c == ch && n >= flen && rest == "")) {
			if inFence {
				inFence = false
			} else {
				inFence, ch, flen = true, c, n
			}
			out = append(out, line)
			continue
		}
		if inFence {
			out = append(out, line)
			continue
		}
		// inline code stays as it is
		var b strings.Builder
		last := 0
		for _, loc := range reInlineCd.FindAllStringIndex(line, -1) {
			b.WriteString(chunk(line[last:loc[0]]))
			b.WriteString(line[loc[0]:loc[1]])
			last = loc[1]
		}
		b.WriteString(chunk(line[last:]))
		out = append(out, b.String())
	}
	return strings.Join(out, "\n"), links
}

// shortURL is an address as it is shown when the answer gave no words.
func shortURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	s := strings.TrimPrefix(u.Host, "www.") + strings.TrimRight(u.EscapedPath(), "/")
	if u.RawQuery != "" {
		s += "?…"
	}
	if utf8.RuneCountInString(s) > 56 {
		r := []rune(s)
		s = string(r[:55]) + "…"
	}
	return s
}

// readMarks takes the marks out of the rendered lines. open carries a link
// that runs on from the line before. It returns the lines, underlined
// where a link is, and for each line the cells the links cover.
func readMarks(lines []string) ([]string, [][]linkSpan) {
	out := make([]string, len(lines))
	spans := make([][]linkSpan, len(lines))
	cur := -1 // the link being read
	for li, line := range lines {
		if !strings.ContainsAny(line, string([]rune{markOpen, markClose})) && cur < 0 {
			out[li] = line
			continue
		}
		var b strings.Builder
		x, start := 0, -1
		begin := func(n int) {
			cur, start = n, x
			b.WriteString("\x1b[4m")
		}
		end := func() {
			if cur >= 0 && start >= 0 && x > start {
				spans[li] = append(spans[li], linkSpan{x0: start, x1: x, link: cur})
			}
			b.WriteString("\x1b[24m")
			start = -1
		}
		if cur >= 0 {
			b.WriteString("\x1b[4m")
			start = -2 // set at the first word
		}
		rs := []rune(line)
		for i := 0; i < len(rs); i++ {
			r := rs[i]
			switch {
			case r == markOpen:
				n, j := 0, i+1
				for ; j < len(rs) && rs[j] != markEnd; j++ {
					n <<= 1
					if rs[j] == markBit1 {
						n |= 1
					}
				}
				begin(n)
				i = j
			case r == markClose:
				end()
				cur = -1
			case r == 0x1b: // an escape sequence: copied, zero width
				j := i + 1
				if j < len(rs) && rs[j] == '[' {
					j++
					for j < len(rs) && (rs[j] < 0x40 || rs[j] > 0x7e) {
						j++
					}
				} else if j < len(rs) && rs[j] == ']' {
					for j < len(rs) && rs[j] != 0x07 && !(rs[j] == 0x1b && j+1 < len(rs) && rs[j+1] == '\\') {
						j++
					}
					if j < len(rs) && rs[j] == 0x1b {
						j++
					}
				}
				if j >= len(rs) {
					j = len(rs) - 1
				}
				b.WriteString(string(rs[i : j+1]))
				if cur >= 0 && rs[j] == 'm' {
					b.WriteString("\x1b[4m") // a reset inside a link must not end the underline
				}
				i = j
			default:
				if start == -2 && r != ' ' {
					start = x
				}
				b.WriteRune(r)
				x += runewidth.RuneWidth(r)
			}
		}
		if cur >= 0 {
			if start == -2 {
				start = x
			}
			end() // the link goes on in the next line; cur stays
		}
		out[li] = b.String()
	}
	return out, spans
}

// linksOf are the links of message i, in the order the markers number them.
func (m *window) linksOf(i int) []link {
	if i < 0 || i >= len(m.thread.Messages) {
		return nil
	}
	_, links := linkify(prepare(m.thread.Messages[i].Text))
	return links
}

// openLink opens link n of message i in the system browser.
func (m *window) openLink(i, n int) tea.Cmd {
	links := m.linksOf(i)
	if n < 0 || n >= len(links) {
		return m.say("That link is no longer there", true)
	}
	raw := links[n].URL
	if _, err := web.CheckURL(raw); err != nil {
		return m.say("Not opened: "+plainError(err), true)
	}
	name := viewer()
	if _, err := m.sys.LookPath(name); err != nil {
		return m.say(fmt.Sprintf("No browser opener found (%s); the link is %s", name, raw), true)
	}
	sys := m.sys
	return func() tea.Msg {
		p, err := sys.Start(name, raw)
		if err != nil {
			return statusMsg{plainError(err), true}
		}
		go p.Wait()
		return statusMsg{"Opened " + shortURL(raw), false}
	}
}

// linkCommand is ":link [N]": open link N of the selected answer, or list
// them.
func (m *window) linkCommand(args []string) tea.Cmd {
	msg := m.msgSel
	if msg < 0 || msg >= len(m.thread.Messages) {
		return m.say("Select an answer first", true)
	}
	links := m.linksOf(msg)
	var openable []int
	for n, l := range links {
		if !l.Image {
			openable = append(openable, n)
		}
	}
	if len(openable) == 0 {
		return m.say("This answer has no links", true)
	}
	if len(args) == 0 {
		if len(openable) == 1 {
			return m.openLink(msg, openable[0])
		}
		return m.say(fmt.Sprintf("%d links: :link N opens one, tab lists them", len(openable)), false)
	}
	n, err := strconv.Atoi(args[0])
	if err != nil || n < 1 || n > len(openable) {
		return m.say(fmt.Sprintf(":link takes a number from 1 to %d", len(openable)), true)
	}
	return m.openLink(msg, openable[n-1])
}

// suggestLinks are the links of the selected answer for the ":" line.
func (m *window) suggestLinks(word string) []cmdline.Suggestion {
	msg := m.msgSel
	var opts []cmdline.Suggestion
	k := 0
	for _, l := range m.linksOf(msg) {
		if l.Image {
			continue
		}
		k++
		opts = append(opts, cmdline.Suggestion{Insert: strconv.Itoa(k), Label: fmt.Sprintf("%d  %s", k, shortURL(l.URL)), Detail: l.Text})
	}
	return opts
}
