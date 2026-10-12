package ui

import (
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// Link previews and pictures from the web. Under a finished answer, its
// first links (maxCards) get a card: the site, the page's title and a few
// words of its description, and the page's own picture below it. Pictures
// written as ![alt](address) are drawn the same way. Both load by
// themselves for the messages on screen, one at a time; the setting
// "previews = off" turns both off. Everything is fetched by the Backend
// (see the web package, which keeps to the public internet).

const (
	maxCards    = 3
	cardMaxCols = 72
	cardPicCols = 40 // a card's picture is a thumbnail, not the whole width
	cardTries   = 2
	cardRetry   = 20 * time.Second
)

const (
	prevLoading = iota + 1
	prevReady
	prevRetry
	prevFailed
)

type prevState struct {
	status  int
	p       WebPreview
	tries   int
	retryAt time.Time
}

type previewMsg struct {
	addr string
	p    WebPreview
	err  error
}

type prevRetryMsg struct{}

// previewsOn is the setting "previews": on unless it says off.
func (m *window) previewsOn() bool {
	switch strings.ToLower(strings.TrimSpace(m.opts.Previews)) {
	case "off", "no", "false", "0":
		return false
	}
	return true
}

// linksIn are the links of this text, kept because layout asks every frame.
func (m *window) linksIn(text string) []link {
	if v, ok := m.linkMemo[text]; ok {
		return v
	}
	if len(m.linkMemo) > 300 {
		m.linkMemo = nil
	}
	if m.linkMemo == nil {
		m.linkMemo = map[string][]link{}
	}
	_, links := linkify(prepare(m.display(text)))
	m.linkMemo[text] = links
	return links
}

// msgDone says message i is not being written.
func (m *window) msgDone(i int) bool {
	return !(m.streaming() && i == len(m.thread.Messages)-1)
}

// cardLinks are the links of message i that get a card: the first
// maxCards that are not pictures.
func (m *window) cardLinks(i int) []int {
	if !m.previewsOn() || i < 0 || i >= len(m.thread.Messages) || m.thread.Messages[i].Role != "assistant" || !m.msgDone(i) {
		return nil
	}
	if _, ok := m.b.(Previewer); !ok {
		return nil
	}
	var out []int
	for n, l := range m.linksIn(m.thread.Messages[i].Text) {
		if !l.Image && len(out) < maxCards {
			out = append(out, n)
		}
	}
	return out
}

// readyCard is the preview of link n of message i, once it is here.
func (m *window) readyCard(i, n int) (WebPreview, bool) {
	links := m.linksIn(m.thread.Messages[i].Text)
	if n >= len(links) {
		return WebPreview{}, false
	}
	st := m.prev[links[n].URL]
	if st == nil || st.status != prevReady {
		return WebPreview{}, false
	}
	return st.p, true
}

// webImages are the ![pictures] of message i.
func (m *window) webImages(i int) []Image {
	if !m.previewsOn() || i < 0 || i >= len(m.thread.Messages) || !m.msgDone(i) {
		return nil
	}
	var out []Image
	for _, l := range m.linksIn(m.thread.Messages[i].Text) {
		if l.Image {
			out = append(out, Image{FileID: WebImagePrefix + l.URL})
		}
	}
	return out
}

// cardImage is the picture of a ready card, or none.
func cardImage(p WebPreview) (Image, bool) {
	if p.Image == "" {
		return Image{}, false
	}
	return Image{FileID: WebImagePrefix + p.Image}, true
}

// picList are the pictures of message i in the order they are drawn: the
// ones ChatGPT made, those written into the text, then the cards' own.
func (m *window) picList(i int) []Image {
	if i < 0 || i >= len(m.thread.Messages) {
		return nil
	}
	out := append([]Image{}, m.thread.Messages[i].Images...)
	out = append(out, m.webImages(i)...)
	for _, n := range m.cardLinks(i) {
		if p, ok := m.readyCard(i, n); ok {
			if im, ok := cardImage(p); ok {
				out = append(out, im)
			}
		}
	}
	return out
}

// cardRows are the rows of a card's box.
const (
	cardTop = iota
	cardTitle
	cardDesc
	cardBottom
)

// cardLines are the rows of the card for link n of message i, and the
// picture that goes under it. imgAt is the number of the card's picture in
// picList.
func (m *window) cardLines(i, n, imgAt int, p WebPreview, aw int) []chatLine {
	cols := max(24, min(aw-2, cardMaxCols))
	inner := cols - 4
	title := firstOf(p.Title, p.Site)
	var out []chatLine
	add := func(row int, text string) {
		out = append(out, chatLine{kind: lineCard, msg: i, row: row, cols: cols, text: text, img: n})
	}
	add(cardTop, p.Site)
	t, _ := visualFit(title, inner)
	add(cardTitle, string(t))
	for _, l := range wrapWords(p.Desc, inner, 2) {
		add(cardDesc, l)
	}
	add(cardBottom, "")
	if im, ok := cardImage(p); ok {
		out = append(out, m.imageLines(i, imgAt, im, min(aw, cardPicCols))...)
	}
	return out
}

// wrapWords wraps s to width cells, at most max lines; the last is cut
// with an ellipsis when there is more.
func wrapWords(s string, width, max int) []string {
	words := strings.Fields(s)
	var out []string
	line := ""
	for k := 0; k < len(words); k++ {
		w := words[k]
		if line == "" {
			line = w
		} else if runewidth.StringWidth(line)+1+runewidth.StringWidth(w) <= width {
			line += " " + w
		} else {
			out = append(out, line)
			line = w
		}
		if len(out) == max {
			break
		}
	}
	if len(out) < max && line != "" {
		out = append(out, line)
	}
	if len(out) == max && (len(words) > 0 && strings.Join(out, " ") != strings.Join(words, " ")) {
		out[max-1] = runewidth.Truncate(out[max-1], width-1, "") + "…"
	}
	for k := range out {
		if runewidth.StringWidth(out[k]) > width {
			out[k] = runewidth.Truncate(out[k], width, "…")
		}
	}
	return out
}

func (m *window) drawCard(cv *tk.Canvas, x, y, w int, l chatLine) {
	cols := min(l.cols, w)
	frame := tk.Style{FG: m.theme.Line()}
	if l.msg == m.msgSel {
		frame = tk.Style{FG: m.theme.Accent()}
	}
	switch l.row {
	case cardTop:
		cv.Set(x, y, '╭', frame)
		for k := 1; k < cols-1; k++ {
			cv.Set(x+k, y, '─', frame)
		}
		cv.Set(x+cols-1, y, '╮', frame)
		if l.text != "" {
			cv.Text(x+2, y, " "+l.text+" ", tk.Style{FG: m.theme.Accent(), Bold: true}, cols-4)
		}
	case cardBottom:
		cv.Set(x, y, '╰', frame)
		for k := 1; k < cols-1; k++ {
			cv.Set(x+k, y, '─', frame)
		}
		cv.Set(x+cols-1, y, '╯', frame)
	default:
		cv.Set(x, y, '│', frame)
		cv.Set(x+cols-1, y, '│', frame)
		st := tk.Style{Bold: true}
		if l.row == cardDesc {
			st = tk.Style{Faint: true}
		}
		cv.Text(x+2, y, l.text, st, cols-4)
	}
}

// --- fetching ----------------------------------------------------------------------

// wantPreviews fetches the next card on screen that is not here yet, one
// at a time.
func (m *window) wantPreviews() tea.Cmd {
	if m.prevBusy || !m.previewsOn() || m.talk.on || len(m.thread.Messages) == 0 || m.w < 50 || m.h < 12 {
		return nil
	}
	if _, ok := m.b.(Previewer); !ok || (m.narrow() && m.focus == paneList) {
		return nil
	}
	_, _, w, h, _, _ := m.chatBox()
	area := h - 2
	lines := m.layout(w - 4)
	m.settleScroll(lines, area)
	seen := map[int]bool{}
	for k := m.scroll; k < min(len(lines), m.scroll+area); k++ {
		if l := lines[k]; l.msg >= 0 && !seen[l.msg] {
			seen[l.msg] = true
		}
	}
	now := m.now()
	var wait time.Duration
	for i := range m.thread.Messages {
		if !seen[i] {
			continue
		}
		links := m.linksIn(m.thread.Messages[i].Text)
		for _, n := range m.cardLinks(i) {
			u := links[n].URL
			st := m.prev[u]
			switch {
			case st == nil:
				return m.fetchPreview(u)
			case st.status == prevRetry && !now.Before(st.retryAt):
				return m.fetchPreview(u)
			case st.status == prevRetry:
				if d := st.retryAt.Sub(now); wait == 0 || d < wait {
					wait = d
				}
			}
		}
	}
	if wait > 0 && !m.prevArmed {
		m.prevArmed = true
		return tea.Tick(wait, func(time.Time) tea.Msg { return prevRetryMsg{} })
	}
	return nil
}

func (m *window) fetchPreview(addr string) tea.Cmd {
	if m.prev == nil {
		m.prev = map[string]*prevState{}
	}
	st := m.prev[addr]
	if st == nil {
		st = &prevState{}
		m.prev[addr] = st
	}
	st.status = prevLoading
	m.prevBusy = true
	pv, _ := m.b.(Previewer)
	return func() tea.Msg {
		p, err := pv.Preview(addr)
		return previewMsg{addr: addr, p: p, err: err}
	}
}

func (m *window) previewLoaded(msg previewMsg) {
	m.prevBusy = false
	st := m.prev[msg.addr]
	if st == nil {
		return
	}
	if msg.err != nil || (strings.TrimSpace(msg.p.Title) == "" && msg.p.Image == "") {
		st.tries++
		if msg.err != nil && m.opts.Log != nil {
			m.opts.Log("no preview for a link: %v", msg.err)
		}
		if st.tries < cardTries && msg.err != nil {
			st.status, st.retryAt = prevRetry, m.now().Add(cardRetry)
			return
		}
		st.status = prevFailed
		return
	}
	st.status, st.p = prevReady, msg.p
}
