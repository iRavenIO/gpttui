package ui

import (
	"fmt"
	"hash/fnv"
	"strings"
	"time"
	"unicode"

	"github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// The look: a toolbar on top, the conversations in a rounded panel on the
// left, the chat in one on the right with the composer under it, and a
// status line. Your messages are bubbles on the right; answers run the
// width of the pane with a thin bar on their left, which turns the accent
// colour when the answer is selected.

func (m *window) narrow() bool { return m.w < 90 }

// onePane: the Chats screen shows the list or the chat, not both side by
// side, in a narrow window or when b hid the list.
func (m *window) onePane() bool { return m.narrow() || m.listOff }

// listW is how wide the sidebar is. A quarter of the window capped at 42
// cut the titles of most chats even on a wide screen, where there was room
// to spare: a third, up to 56, shows a readable title and still leaves the
// chat the larger half.
func (m *window) listW() int {
	if m.narrow() {
		return m.w
	}
	return min(56, max(34, m.w/3))
}

// listCellRows is how many rows one chat takes in the sidebar: its title on
// a row of its own, and under it when it was last used. One row each fitted
// more chats on the screen, but the title shared the row with the date and
// was cut, which is the thing a person reads the list for.
const listCellRows = 2

// listRows is how many conversations the sidebar shows: the panel's height
// less its borders and the search row, in cells of listCellRows rows.
func (m *window) listRows() int { return max(1, (m.h-5)/listCellRows) }

// composerRows is how many rows the text to send takes (1 to 8).
func (m *window) composerRows(width int) int {
	rows := 0
	for _, l := range strings.Split(m.ta.Value(), "\n") {
		rows += max(1, (runewidth.StringWidth(l)+width-1)/max(1, width))
	}
	return max(1, min(8, rows))
}

// chat geometry: x, y, w, h of the chat panel and the composer panel.
func (m *window) chatBox() (x, y, w, h, cy, ch int) {
	x = m.listW()
	if m.onePane() {
		x = 0
	}
	w = m.w - x
	rows := m.composerRows(max(1, w-4))
	ch = rows + 2 + m.chipRows()
	y = 1
	h = m.h - 2 - ch
	cy = y + h
	return
}

func (m *window) chatRows() int {
	_, _, _, h, _, _ := m.chatBox()
	return max(1, h-2)
}

func (m *window) View() string {
	m.hits = m.hits[:0]
	m.place = m.place[:0]
	if m.w == 0 || m.h == 0 {
		return m.pics.overlay("", nil)
	}
	cv := tk.NewCanvas(m.w, m.h)
	if m.w < 50 || m.h < 12 {
		cv.Text(0, 0, "gpttui needs a window of at least 50x12.", tk.Style{}, m.w)
		return m.pics.overlay(cv.Render(m.mode), nil)
	}
	if m.sec != secChats {
		m.drawSection(cv)
	} else {
		m.drawToolbar(cv)
		showList := !m.onePane() || m.focus == paneList
		showChat := !m.onePane() || m.focus != paneList
		if showList {
			lw := m.listW()
			m.panel(cv, 0, 1, lw, m.h-2, "Chats", m.listCount(), m.focus == paneList)
			m.drawSearch(cv, 1, 2, lw-2)
			m.drawList(cv, 1, 3, lw-2, m.h-5)
		}
		if showChat {
			x, y, w, h, cy, ch := m.chatBox()
			if m.talk.on {
				m.drawVoice(cv, x, y, w, h)
			} else {
				m.drawChat(cv, x, y, w, h)
			}
			m.drawComposer(cv, x, cy, w, ch)
		}
		m.drawStatus(cv)
	}
	switch m.popup {
	case popHelp:
		m.drawHelp(cv)
	case popCmdline:
		m.cmd.Draw(cv, m.theme.Pop(), m.theme.Sel())
	}
	return m.pics.overlay(cv.Render(m.mode), m.place)
}

func (m *window) listCount() string {
	if len(m.convs) == 0 {
		return ""
	}
	if m.filter != "" {
		return fmt.Sprintf("%d found", len(m.visible()))
	}
	// the backend's total is not reliable: count what is loaded
	if m.more {
		return fmt.Sprintf("%d+", len(m.convs))
	}
	return fmt.Sprintf("%d", len(m.convs))
}

// panel draws a rounded box with a title in its top border, in the accent
// colour when it has the focus.
func (m *window) panel(cv *tk.Canvas, x, y, w, h int, title, right string, focused bool) {
	frame := tk.Style{FG: m.theme.Line()}
	ts := tk.Style{Faint: true, Bold: true}
	if focused {
		frame = tk.Style{FG: m.theme.Accent()}
		ts = tk.Style{FG: m.theme.Accent(), Bold: true}
	}
	cv.Box(x, y, w, h, frame, tk.Style{})
	used := 0
	if title != "" && w > 8 {
		used = cv.Text(x+2, y, " "+title+" ", ts, w-6)
	}
	if right != "" && w > used+12 {
		rw := runewidth.StringWidth(right) + 2
		cv.Text(x+w-rw-2, y, " "+right+" ", tk.Style{Faint: true}, rw)
	}
}

func (m *window) drawToolbar(cv *tk.Canvas) {
	n := cv.Text(1, 0, "ChatGPT", tk.Style{Bold: true}, 12)
	x := n + 3
	if !m.narrow() {
		x = m.drawTabs(cv, n+2) + 1
	}
	if m.temporary {
		x += cv.Text(x, 0, " Temporary ", tk.Style{BG: m.theme.Orange(), FG: tk.ReadableOn(m.theme.Orange()), Bold: true}, 12) + 2
	}
	switch {
	case m.streaming():
		cv.Text(x, 0, "● writing  s stops", tk.Style{FG: m.theme.Accent()}, 24)
	case m.talk.on:
		cv.Text(x, 0, "● voice mode  v ends", tk.Style{FG: m.theme.Accent()}, 24)
	}
	// what is being read aloud, on the right
	if s := m.speakingLabel(); s != "" {
		cv.TextRight(0, 0, m.w-1, s, tk.Style{FG: m.theme.Accent(), Bold: true})
	}
}

func (m *window) speakingLabel() string {
	place := ""
	if m.speech.state == speechPlaying && !m.speech.susu {
		place = clock(m.position())
		if m.speech.length > 0 {
			place += " / " + clock(m.speech.length)
		}
		place += "  "
	}
	keys := "  "
	if canSeek(m.speech.player) {
		keys = "  < > 5s  "
	}
	switch {
	case m.speech.state == speechIdle:
	case m.speech.susu:
		return "♪ susu reads it  R stops"
	case m.speech.paused:
		return "⏸ paused  " + place + "r resumes" + keys + "R stops"
	case m.speech.state == speechPreparing:
		return "◌ getting the voice  r pauses  R stops"
	default:
		return "♪ reading  " + place + "r pauses" + keys + "R stops"
	}
	return ""
}

// --- the sidebar -----------------------------------------------------------------

// drawSearch is the search field on the first row of the sidebar.
func (m *window) drawSearch(cv *tk.Canvas, x, y, w int) {
	text, st := "⌕ Search  /", tk.Style{Faint: true}
	if m.filtering || m.filter != "" {
		text = "⌕ " + m.filter
		if m.filtering {
			text += "▏"
		}
		st = tk.Style{BG: m.theme.Sel()}
	}
	cv.Fill(x, y, w, 1, st)
	cv.Text(x+1, y, text, st, w-2)
	m.hits = append(m.hits, hit{x: x, y: y, w: w, h: 1, kind: hitSearch})
}

func (m *window) drawList(cv *tk.Canvas, x, y, w, h int) {
	v := m.visible()
	if len(v) == 0 {
		msg := "No conversations yet"
		switch {
		case m.loading:
			msg = "Loading…"
		case m.filter != "":
			msg = "No title matches"
		}
		cv.Text(x+max(0, (w-runewidth.StringWidth(msg))/2), y+h/2, msg, tk.Style{Faint: true}, w)
		return
	}
	rows := max(1, h/listCellRows) // the chats that fit
	m.listSel = max(0, min(m.listSel, len(v)-1))
	if m.listSel < m.listTop {
		m.listTop = m.listSel
	}
	if m.listSel >= m.listTop+rows {
		m.listTop = m.listSel - rows + 1
	}
	m.listTop = max(0, min(m.listTop, len(v)-rows))
	for n := 0; n < rows && m.listTop+n < len(v); n++ {
		i := m.listTop + n
		c := m.convs[v[i]]
		ly := y + n*listCellRows
		st := tk.Style{}
		dateSt := tk.Style{Faint: true}
		if i == m.listSel {
			if m.focus == paneList {
				st = tk.Style{BG: m.theme.Accent(), FG: tk.ReadableOn(m.theme.Accent())}
				dateSt = st
			} else {
				st = tk.Style{BG: m.theme.Sel()}
				dateSt = tk.Style{BG: m.theme.Sel(), Faint: true}
			}
			// the whole cell is selected, both of its rows
			cv.Fill(x, ly, w, listCellRows, st)
		}
		if c.ID == m.thread.ID && m.thread.ID != "" {
			st.Bold = true
		}
		tx := x + 1
		if m.isPinned(c) {
			pin := tk.Style{FG: m.theme.Orange(), BG: st.BG}
			if i == m.listSel && m.focus == paneList {
				pin.FG = st.FG
			}
			cv.Text(tx, ly, "◆", pin, 1)
			tx += 2
		}
		// the title has the row to itself, and when it was last used goes
		// under it: a cut title tells you much less than a whole one
		title := firstOf(strings.TrimSpace(c.Title), "New chat")
		drawn, _ := visualFit(title, max(1, x+w-tx-1))
		drawRunes(cv, tx, ly, drawn, st)
		if date := dateLong(c.Updated); date != "" {
			cv.Text(x+2, ly+1, date, dateSt, max(1, w-3))
		}
		m.hits = append(m.hits, hit{x: x, y: ly, w: w, h: listCellRows, kind: hitConv, index: i})
	}
	if m.more && m.listTop+rows >= len(v) {
		cv.TextRight(x, y+h-1, w-1, "↓ more", tk.Style{Faint: true})
	}
	m.hits = append(m.hits, hit{x: x, y: y, w: w, h: h, kind: hitList})
}

// visualFit is s as it is drawn (shaped and in visual order when it is
// right-to-left), cut with an ellipsis to at most w cells, and its width.
// The width is measured on the drawn text: shaping joins letters (lam-alef)
// and drops joiners, so the logical width says nothing about the columns
// used, and the date after a Persian title would not line up.
func visualFit(s string, w int) (string, int) {
	l := tk.Fit(noControl(s), w)
	return l.Drawn, l.Width
}

// noControl is s with its control characters as spaces.
func noControl(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// drawnWidth is the cells drawRunes uses for s.
func drawnWidth(s string) int {
	n := 0
	for _, r := range s {
		n += runewidth.RuneWidth(r)
	}
	return n
}

// drawRunes puts already laid-out text down cell by cell; Canvas.Text
// would lay it out a second time.
func drawRunes(cv *tk.Canvas, x, y int, s string, st tk.Style) {
	cv.Draw(x, y, s, st, max(0, cv.W-x))
}

// dateLabel is a short date: the time today, the weekday this week, the
// day this year, else the year.
// dateLong is when a chat was last used, for the second row of its cell in
// the sidebar: there is room there for the day and the time, where the one
// row of before had to make do with "Wed".
func dateLong(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	now, t := time.Now(), t.Local()
	y1, m1, d1 := now.Date()
	y2, m2, d2 := t.Date()
	day := func() string {
		switch {
		case y1 == y2 && m1 == m2 && d1 == d2:
			return "Today"
		case now.AddDate(0, 0, -1).Format("2006-01-02") == t.Format("2006-01-02"):
			return "Yesterday"
		case now.Sub(t) < 6*24*time.Hour && now.After(t):
			return t.Format("Monday")
		case y1 == y2:
			return t.Format("2 January")
		}
		return t.Format("2 January 2006")
	}
	return day() + " at " + t.Format("15:04")
}

func dateLabel(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	now := time.Now()
	t = t.Local()
	y1, m1, d1 := now.Date()
	y2, m2, d2 := t.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return t.Format("15:04")
	case now.Sub(t) < 6*24*time.Hour && now.After(t):
		return t.Format("Mon")
	case y1 == y2:
		return t.Format("Jan 2")
	}
	return t.Format("2006")
}

// --- the chat --------------------------------------------------------------------

type lineKind int

const (
	lineGap lineKind = iota
	lineName
	lineBubbleTop
	lineBubble
	lineBubbleBottom
	lineAnswer
	lineCodeTop
	lineCodeBody
	lineCodeBottom
	lineImage
	lineImageNote
	lineWriting
	lineActions
	lineCard // a row of a link preview card
)

// chatLine is one row of the chat.
type chatLine struct {
	kind  lineKind
	text  string // with colour codes for lineAnswer
	msg   int
	bw    int // bubble width
	block int // code block number
	lang  string
	img   int        // image number in its message, for lineImage and lineImageNote
	row   int        // row of the image, for lineImage
	rows  int        // rows the image takes
	cols  int        // cells the image is wide
	links []linkSpan // cells of a lineAnswer that are links
	dir   tk.Dir     // the direction the paragraph this line belongs to reads in
}

func (m *window) bubbleMax(w int) int { return max(20, w*4/5) }

// layout is the thread as rows at width w (inside the panel), with the
// action row under the selected answer.
func (m *window) layout(w int) []chatLine {
	return m.layoutMessages(m.thread.Messages, w, m.streaming(), m.actionsAt())
}

// layoutMessages is msgs as rows at width w; writing marks the last one as
// being written, and the action row goes under message actionsAt (-1:
// none).
func (m *window) layoutMessages(msgs []Message, w int, writing bool, actionsAt int) []chatLine {
	var out []chatLine
	for i, msg := range msgs {
		if i > 0 {
			out = append(out, chatLine{kind: lineGap, msg: -1})
		}
		if msg.Role == "user" {
			out = append(out, chatLine{kind: lineName, text: "You", msg: i})
			inner := m.bubbleMax(w) - 4
			lines := m.userBubbleLines(msg, inner)
			bw := 0
			for _, l := range lines {
				// the cells the line is drawn in, which for Persian is not
				// the width of its text: joined letters share a cell
				bw = max(bw, tk.Layout(l).Width)
			}
			bw += 4
			dir := tk.DirLTR
			if tk.ParaRTL(strings.Join(lines, "\n"), tk.DirAuto) {
				dir = tk.DirRTL
			}
			out = append(out, chatLine{kind: lineBubbleTop, msg: i, bw: bw, dir: dir})
			for _, l := range lines {
				out = append(out, chatLine{kind: lineBubble, text: l, msg: i, bw: bw, dir: dir})
			}
			out = append(out, chatLine{kind: lineBubbleBottom, msg: i, bw: bw, dir: dir})
			continue
		}
		out = append(out, chatLine{kind: lineName, text: "ChatGPT", msg: i})
		streamingThis := writing && i == len(msgs)-1
		hasText := strings.TrimSpace(msg.Text) != ""
		pics := m.picList(i)
		if !hasText && len(pics) == 0 {
			if streamingThis {
				out = append(out, chatLine{kind: lineWriting, msg: i})
			}
			continue
		}
		if hasText {
			out = append(out, m.answerRows(i, m.display(msg.Text), w)...)
		}
		own := len(msg.Images) + len(m.webImages(i))
		next := own // the picture number of the next card's picture
		for _, n := range m.cardLinks(i) {
			p, ok := m.readyCard(i, n)
			if !ok {
				continue
			}
			out = append(out, m.cardLines(i, n, next, p, w-2)...)
			if _, has := cardImage(p); has {
				next++
			}
		}
		for n := 0; n < own; n++ {
			out = append(out, m.imageLines(i, n, pics[n], w-2)...)
		}
		if streamingThis {
			out = append(out, chatLine{kind: lineWriting, msg: i})
		}
		if i == actionsAt {
			out = append(out, chatLine{kind: lineAnswer, msg: i}, chatLine{kind: lineActions, msg: i})
		}
	}
	return out
}

// ansKey is one answer at one width: what answerRows keeps its rows under.
type ansKey struct {
	msg, w int
	mode   tk.Mode // ":rtl shape" or "off"
}

type ansRows struct {
	hash uint64 // of the text the rows were laid out from
	rows []chatLine
}

// ansMemoMax is how many answers' rows are kept before the lot is dropped.
const ansMemoMax = 400

// answerRows is answerLines, kept from one frame to the next. Laying an
// answer out is what a frame costs (its markdown rows, which block each
// row belongs to, the direction of every paragraph), and it depends on
// nothing but the text and the width, so a scroll, a selection or a
// streamed chunk of another message does not change it. Without this, a key
// held down on a long chat lays the whole thread out again for every repeat
// of the key; the window falls behind the keyboard and carries on scrolling
// after the key is let go.
//
// One slot per answer and width: an answer being streamed replaces its own
// rows as it grows rather than filling the memo with every chunk.
func (m *window) answerRows(i int, text string, w int) []chatLine {
	key := ansKey{msg: i, w: w, mode: tk.CurrentMode()}
	h := fnv.New64a()
	h.Write([]byte(text))
	sum := h.Sum64()
	if got, ok := m.ansMemo[key]; ok && got.hash == sum {
		return got.rows
	}
	rows := m.answerLines(i, text, w)
	if len(m.ansMemo) >= ansMemoMax {
		m.ansMemo = nil
	}
	if m.ansMemo == nil {
		m.ansMemo = map[ansKey]ansRows{}
	}
	m.ansMemo[key] = ansRows{hash: sum, rows: rows}
	return rows
}

// answerLines is the markdown of answer i as rows at width w, the code
// blocks as boxes: the renderer leaves a marker before and after each, and
// the lines between are the block's.
//
// Every row is also told which block of the answer it came from, so ] and [
// can walk them and a copy label can be put on them. A code row is exact,
// by its marker; the other rows are matched by their words, in order. A row
// that no block claims stays with the one before it: a guess that is one
// row out only frames a block a little wrong, and what gets copied comes
// from the markdown either way.
func (m *window) answerLines(i int, text string, w int) []chatLine {
	var out []chatLine
	all := blocksOf(text)
	byCode := map[int]int{}
	for k, b := range all {
		if b.kind == blkCode {
			byCode[b.code] = k
		}
	}
	at := 0 // the block the rows are coming from now
	blocks := codeBlocks(text)
	in := 0
	var region []string
	closeBlock := func() {
		for len(region) > 0 && strings.TrimSpace(stripANSI(region[0])) == "" {
			region = region[1:]
		}
		for len(region) > 0 && strings.TrimSpace(stripANSI(region[len(region)-1])) == "" {
			region = region[:len(region)-1]
		}
		lang := ""
		if in >= 1 && in <= len(blocks) {
			lang = blocks[in-1].Lang
		}
		n := in
		if k, ok := byCode[in]; ok {
			at, n = k, all[k].n
		}
		out = append(out, chatLine{kind: lineCodeTop, msg: i, block: n, lang: lang})
		for _, l := range region {
			l = strings.ReplaceAll(dropIndent(l, codeMargin), "\t", "    ")
			out = append(out, chatLine{kind: lineCodeBody, text: l, msg: i, block: n})
		}
		if len(region) == 0 {
			out = append(out, chatLine{kind: lineCodeBody, msg: i, block: n})
		}
		out = append(out, chatLine{kind: lineCodeBottom, msg: i, block: n})
		at++
		in, region = 0, nil
	}
	rd := m.md.render(text, max(10, w-3))
	for li, l := range rd.lines {
		plain := stripANSI(l)
		if in == 0 {
			if loc := codeMarkRe.FindStringSubmatchIndex(plain); loc != nil {
				// text before the marker (a list item) stays
				l = strings.Replace(l, plain[loc[0]:loc[1]], "", 1)
				if strings.TrimSpace(stripANSI(l)) != "" {
					at = matchBlock(all, at, stripANSI(l))
					out = append(out, chatLine{kind: lineAnswer, text: l, msg: i, block: blockNum(all, at)})
				}
				fmt.Sscanf(plain[loc[2]:loc[3]], "%d", &in)
				continue
			}
			at = matchBlock(all, at, plain)
			out = append(out, chatLine{kind: lineAnswer, text: l, msg: i, links: rd.spans[li], block: blockNum(all, at)})
			continue
		}
		if codeEndRe.MatchString(plain) {
			closeBlock()
			continue
		}
		region = append(region, l)
	}
	if in != 0 {
		closeBlock()
	}
	return paragraphDirs(out)
}

// paragraphDirs gives every answer row the direction of the paragraph it
// belongs to, a blank row ending a paragraph. A direction taken per row
// would make the lines of one Persian paragraph hang from different
// margins, and would flip a line that happens to hold only an address or a
// number.
func paragraphDirs(lines []chatLine) []chatLine {
	for i := 0; i < len(lines); i++ {
		if lines[i].kind != lineAnswer || strings.TrimSpace(stripANSI(lines[i].text)) == "" {
			continue
		}
		j, para := i, strings.Builder{}
		for ; j < len(lines); j++ {
			if lines[j].kind != lineAnswer || strings.TrimSpace(stripANSI(lines[j].text)) == "" {
				break
			}
			para.WriteString(stripANSI(lines[j].text))
			para.WriteByte('\n')
		}
		d := tk.DirLTR
		if tk.ParaRTL(para.String(), tk.DirAuto) {
			d = tk.DirRTL
		}
		for k := i; k < j; k++ {
			lines[k].dir = d
		}
		i = j
	}
	return lines
}

func (m *window) drawChat(cv *tk.Canvas, x, y, w, h int) {
	title := firstOf(strings.TrimSpace(m.thread.Title), "New chat")
	if m.temporary {
		title = "Temporary chat"
	}
	right := ""
	if n := len(m.thread.Messages); n > 0 {
		right = plural(n, "message")
	}
	m.panel(cv, x, y, w, h, title, right, m.focus == paneChat)
	ix, iw, top, area := x+2, w-4, y+1, h-2
	m.hits = append(m.hits, hit{x: x, y: y, w: w, h: h, kind: hitChat})
	if len(m.thread.Messages) == 0 {
		msg := "What can I help with?"
		opening := m.busy == pageOpening || m.busy == pageNewChat
		if opening {
			msg = "Opening…"
		}
		cv.Text(ix+max(0, (iw-runewidth.StringWidth(msg))/2), top+area/2, msg, tk.Style{Bold: !opening, Faint: opening}, iw)
		hint := "i or tab to write, n new chat, t temporary chat"
		cv.Text(ix+max(0, (iw-runewidth.StringWidth(hint))/2), top+area/2+2, hint, tk.Style{Faint: true}, iw)
		return
	}
	lines := m.layout(iw)
	maxScroll := m.settleScroll(lines, area)
	labelRow := m.walkedLabelRow(lines)
	m.selFirst, m.selLast, m.selArea = -1, -1, area
	m.topMsg, m.botMsg = -1, -1
	if m.msgSel >= 0 {
		for i, l := range lines {
			if l.msg == m.msgSel {
				if m.selFirst < 0 {
					m.selFirst = i
				}
				m.selLast = i
			}
		}
	}
	for row := 0; row < area && m.scroll+row < len(lines); row++ {
		l := lines[m.scroll+row]
		ly := top + row
		d := m.drawLine(cv, ix, ly, iw, l)
		if l.msg >= 0 {
			m.hits = append(m.hits, hit{x: x + 1, y: ly, w: w - 2, h: 1, kind: hitMessage, index: l.msg})
			if m.topMsg < 0 {
				m.topMsg = l.msg
			}
			m.botMsg = l.msg
		}
		if l.kind == lineAnswer && len(l.links) > 0 && !(m.streaming() && l.msg == len(m.thread.Messages)-1) {
			for _, sp := range l.links {
				// the link's cells in the rendered line, mapped to where
				// its letters were drawn: a Persian line puts them
				// somewhere else, and used to get no link at all
				for _, cols := range d.span(d.runeAt(sp.x0), d.runeAt(sp.x1)) {
					m.hits = append(m.hits, hit{x: cols[0], y: ly, w: cols[1] - cols[0], h: 1, kind: hitLink, index: l.msg, act: sp.link})
				}
			}
		}
		if l.kind == lineCard {
			m.hits = append(m.hits, hit{x: ix + 2, y: ly, w: min(l.cols, iw-2), h: 1, kind: hitLink, index: l.msg, act: l.img})
		}
		if l.kind == lineCodeTop {
			if cx, cw, ok := m.copyLabelAt(ix+2, iw-2, l); ok {
				m.hits = append(m.hits, hit{x: cx, y: ly, w: cw, h: 1, kind: hitCopy, index: l.msg, act: l.block})
			}
		}
		if m.scroll+row == labelRow {
			// the block walked to is not a code box, so it has no edge to
			// hang its label on: put it in the free part of its first row
			if cx, cw, ok := m.blockLabelAt(d, ix+2, iw-2, l); ok {
				m.drawCopyLabel(cv, cx, ly, cw, iw-2, l)
				m.hits = append(m.hits, hit{x: cx, y: ly, w: cw, h: 1, kind: hitCopy, index: l.msg, act: l.block})
			}
		}
		if l.kind == lineImage {
			m.placeImage(ix+2, ly, l, row, area)
		}
		if l.kind == lineActions {
			for _, p := range m.placeActions(l.msg, ix+2, iw-2) {
				if p.act != actNone {
					m.hits = append(m.hits, hit{x: p.x, y: ly, w: p.w, h: 1, kind: hitAction, index: l.msg, act: p.act})
				}
			}
		}
	}
	m.drawSelection(cv, x, w, top, area)
	if m.scroll > 0 {
		cv.TextRight(x, y, w-2, " ↑ more ", tk.Style{Faint: true})
	}
	if m.scroll < maxScroll {
		cv.TextRight(x, y+h-1, w-2, " ↓ more  G to the end ", tk.Style{FG: m.theme.Accent()})
	}
}

// revealWay says how the selected message should be brought into view.
type revealWay int8

const (
	revealNone revealWay = iota // leave the scroll alone
	revealAny                   // show it, coming from wherever
	revealDown                  // the reader is going down: show its beginning
	revealUp                    // the reader is going up: show its end
)

// settleScroll fixes the scroll for this frame (a revealed message or code
// block, the end while following) and returns the largest scroll.
func (m *window) settleScroll(lines []chatLine, area int) int {
	maxScroll := max(0, len(lines)-area)
	if m.reveal != revealNone && m.msgSel >= 0 {
		first, last := -1, -1
		for i, l := range lines {
			if l.msg != m.msgSel || (m.walk.on && l.block != m.walk.block) {
				continue
			}
			if first < 0 {
				first = i
			}
			last = i
		}
		if first >= 0 {
			m.scroll = m.revealed(first, last, area)
		}
		m.reveal = revealNone
	}
	if m.follow {
		m.scroll = maxScroll
	}
	m.scroll = max(0, min(m.scroll, maxScroll))
	m.follow = m.scroll == maxScroll
	return maxScroll
}

// revealed is the scroll that brings the selected message, lines first to
// last, into view.
//
// A step (revealUp, revealDown) scrolls as little as it can: nothing at all
// while any part of the message is on the screen, and otherwise just enough
// to bring the edge the reader arrives at onto the edge of the screen: the
// message's last row to the top going up, its first row to the bottom going
// down. So k and j scroll a line at a time wherever the messages begin and
// end, up or down. Aligning the message instead jumped: a whole short
// question at once, and a long answer going up threw the reader forward
// over everything they had not read.
//
// A jump that is not a step (revealAny: walking to a code block) shows as
// much of the message as the screen holds, from wherever it comes.
func (m *window) revealed(first, last, area int) int {
	switch m.reveal {
	case revealUp:
		return max(0, min(m.scroll, last))
	case revealDown:
		return max(0, max(m.scroll, first-area+1))
	}
	switch {
	case first-1 < m.scroll || last-first+1 > area:
		return max(0, first-1)
	case last >= m.scroll+area:
		return last - area + 1
	}
	return m.scroll
}

// drawLine draws one row of the chat and, for a row of an answer, returns
// how it was laid out, so a link, a click and a selection on it can be
// placed on the letters that were actually drawn.
func (m *window) drawLine(cv *tk.Canvas, x, y, w int, l chatLine) drawn {
	sel := l.msg == m.msgSel && l.msg >= 0
	accent := m.theme.Accent()
	switch l.kind {
	case lineName:
		st := tk.Style{Faint: true, Bold: true}
		if sel {
			st = tk.Style{FG: accent, Bold: true}
		}
		if l.text == "You" {
			cv.TextRight(x, y, w, l.text, st)
		} else {
			cv.Text(x, y, l.text, st, w)
		}
	case lineBubbleTop, lineBubble, lineBubbleBottom:
		bx := x + w - l.bw
		frame := tk.Style{FG: m.theme.Bubble(), BG: ""}
		inside := tk.Style{BG: m.theme.Bubble()}
		if sel {
			frame.FG = accent
		}
		switch l.kind {
		case lineBubbleTop:
			cv.Set(bx, y, '╭', frame)
			for i := bx + 1; i < bx+l.bw-1; i++ {
				cv.Set(i, y, '─', frame)
			}
			cv.Set(bx+l.bw-1, y, '╮', frame)
		case lineBubbleBottom:
			cv.Set(bx, y, '╰', frame)
			for i := bx + 1; i < bx+l.bw-1; i++ {
				cv.Set(i, y, '─', frame)
			}
			cv.Set(bx+l.bw-1, y, '╯', frame)
		default:
			cv.Set(bx, y, '│', frame)
			cv.Fill(bx+1, y, l.bw-2, 1, inside)
			cv.Set(bx+l.bw-1, y, '│', frame)
			d := layOut(l.text, bx+2, l.bw-4, l.dir, inside)
			drawStyled(cv, d.x0, y, l.bw-4, d.line, d.sl)
			return d
		}
	case lineAnswer, lineCodeTop, lineCodeBody, lineCodeBottom, lineImage, lineImageNote, lineWriting, lineActions, lineCard:
		bar := tk.Style{FG: m.theme.Line()}
		if sel {
			bar = tk.Style{FG: accent, Bold: true}
		}
		if l.kind == lineAnswer && l.block > 0 && m.walked(l) {
			// a code block is framed by its box; the other blocks are
			// marked by their side bar while they are walked to
			bar = tk.Style{FG: accent, Bold: true}
		}
		cv.Set(x, y, '▎', bar)
		ax, aw := x+2, w-2
		switch l.kind {
		case lineActions:
			m.drawActions(cv, ax, y, aw, l.msg)
		case lineWriting:
			cv.Text(ax, y, "●●●", tk.Style{FG: accent}, 3)
		case lineCodeTop, lineCodeBody, lineCodeBottom:
			m.drawCode(cv, ax, y, aw, l)
		case lineCard:
			m.drawCard(cv, ax, y, aw, l)
		case lineImage:
			m.drawImageRow(cv, ax, y, aw, l)
		case lineImageNote:
			m.drawImageNote(cv, ax, y, aw, l)
		default:
			d := m.answerDrawn(l, ax, aw)
			drawStyled(cv, d.x0, y, aw, d.line, d.sl)
			return d
		}
	}
	return drawn{}
}

// answerDrawn lays one rendered row of an answer out for the chat panel at
// x, w cells wide. Drawing and selecting both go through here, so a click
// lands on the letter that was drawn.
func (m *window) answerDrawn(l chatLine, x, w int) drawn {
	if l.dir != tk.DirRTL && !tk.HasRTL(stripANSI(l.text)) {
		// Nothing to lay out: keep the renderer's own line, indent and all.
		sl := takeApart(l.text, tk.Style{})
		return drawn{line: tk.FitDir(sl.String(), w, tk.DirLTR), sl: sl, x0: x}
	}
	return layOut(l.text, x, w, l.dir, tk.Style{})
}

// --- the composer ----------------------------------------------------------------

func (m *window) drawComposer(cv *tk.Canvas, x, y, w, h int) {
	title := "Message"
	if m.temporary {
		title = "Temporary message"
	}
	right := "enter send · alt+enter new line"
	switch {
	case m.streaming():
		right = "s or ctrl+c stops the answer"
	case m.busy == pageDictating:
		right = "ctrl+d stops dictation"
	}
	iw := max(1, w-4)
	if m.talk.on {
		m.panel(cv, x, y, w, h, title, "", false)
		cv.Text(x+2, y+1, "Voice mode is on: speak; m mutes, v or esc ends", tk.Style{Faint: true}, iw)
		return
	}
	m.panel(cv, x, y, w, h, title, right, m.focus == paneComposer)
	m.hits = append(m.hits, hit{x: x, y: y, w: w, h: h, kind: hitComposer})
	chips := m.chipRows()
	if chips > 0 {
		m.drawChips(cv, x+2, y+1, iw)
	}
	if m.streaming() && m.ta.Value() == "" {
		cv.Text(x+2, y+1+chips, "Answering…", tk.Style{Faint: true}, iw)
		return
	}
	m.ta.SetWidth(iw)
	m.ta.SetHeight(h - 2 - chips)
	// The whole message decides the direction, so the lines of a Persian
	// message all hang from the right margin. The caret is a style on a
	// letter, so laying the line out carries it to wherever that letter
	// went: it ends up on the letter being edited.
	dir := tk.DirLTR
	if tk.ParaRTL(m.ta.Value(), tk.DirAuto) {
		dir = tk.DirRTL
	}
	for i, l := range strings.Split(m.ta.View(), "\n") {
		if i >= h-2-chips {
			break
		}
		d := layOut(l, x+2, iw, dir, tk.Style{})
		drawStyled(cv, d.x0, y+1+chips+i, iw, d.line, d.sl)
	}
}

// --- the status line -------------------------------------------------------------

func (m *window) hints() string {
	switch {
	case m.sec == secProjects:
		return "jk move · enter open · 1 2 3 views · n new · e rename · i instructions · c chat · : command · gt tabs · ? keys"
	case m.sec == secLibrary:
		return "jk move · enter open · [ ] views · / search · * favorite · x trash · u upload · d download · : command · gt tabs · ? keys"
	case m.talk.on:
		return "m mute · v or esc ends voice mode · ? keys"
	case m.filtering:
		return "type a title · ↑↓ choose · enter open · esc clear"
	case m.focus == paneComposer:
		return "enter send · ctrl+v paste · ctrl+d dictate · esc back · tab chats"
	case m.focus == paneChat:
		return "jk message · y copy · [ ] blocks · r read · o picture · S share · d dictate · v talk · ? keys"
	}
	return "jk move · enter open · n new · / search · : command · ? keys"
}

func (m *window) drawStatus(cv *tk.Canvas) {
	y := m.h - 1
	var info []string
	info = append(info, firstOf(m.model, m.thread.Model, "auto"))
	if m.temporary {
		info = append(info, "Temporary")
	}
	if m.tool != "" {
		info = append(info, "tool: "+m.tool)
	}
	switch {
	case m.email != "":
		info = append(info, m.email)
	case !m.signChecked:
		info = append(info, "signing in…")
	case !m.signedIn:
		info = append(info, "not signed in")
	}
	right := strings.Join(info, " · ")
	rw := runewidth.StringWidth(right)
	cv.TextRight(0, y, m.w-1, right, tk.Style{Faint: true})
	left, st := m.status, tk.Style{}
	if m.bad {
		st = tk.Style{FG: tk.AppleRed, Bold: true}
	}
	switch {
	case m.ask != nil:
		// a question waits for y or n: nothing covers it
		left, st = m.ask.text, tk.Style{FG: m.theme.Orange(), Bold: true}
	case left == "" && m.busy == pageDictating:
		left, st = m.dictationLabel(), tk.Style{FG: m.theme.Accent(), Bold: true}
	case left == "":
		left, st = m.hints(), tk.Style{Faint: true}
	case !m.bad:
		st = tk.Style{FG: m.theme.Accent()}
	}
	cv.Text(1, y, left, st, max(0, m.w-rw-4))
}

// --- help ------------------------------------------------------------------------

func helpLines() [][2]string {
	out := [][2]string{
		{"#", "Moving"},
		{"j k  ↓ ↑", "next or previous conversation, or message (a tall answer scrolls line by line first)"},
		{"gg  G", "first or last; G also follows a streaming answer again"},
		{"ctrl-d ctrl-u", "half a page down or up (also pgdn pgup)"},
		{"ctrl-e ctrl-y", "scroll the chat one line"},
		{"h l  tab", "the conversations or the chat; tab goes on to the composer"},
		{"b", "hide or show the conversations; the chat takes the whole width (h or / shows them again)"},
		{"enter", "open the conversation; in the chat, write"},
		{"#", "Chats"},
		{"drag", "select text in the chat with the mouse; letting go copies it"},
		{"O", "open the selected answer's link in your browser; with several, the command line lists them (:link N). Clicking a link opens it too"},
		{"+", "choose a tool for the next message: search, research, image, sketch, think (:tool NAME; off clears)"},
		{"p", "pin or unpin the conversation (no limit; kept by gpttui, pinned ones go first)"},
		{"e", "rename the conversation: edit its title on the command line, enter saves it in ChatGPT"},
		{"D", "delete the conversation from your ChatGPT account: asks first"},
		{"n", "new chat"},
		{"t", "new temporary chat (not saved in your history)"},
		{"/", "filter the conversations by title; enter opens, esc clears"},
		{"#", "Writing"},
		{"i  tab", "write in the composer"},
		{"enter", "send"},
		{"alt-enter  ctrl-j", "new line"},
		{"a", "attach files: opens the command line at :attach, tab completes the path"},
		{"ctrl-v", "paste: an image on the clipboard is attached; text longer than paste_as_file becomes a file"},
		{"backspace", "in an empty composer, take the last attached file off (or click its ✕)"},
		{"esc", "back to the chat"},
		{"ctrl-c", "stop the answer; else clear what you wrote; else leave"},
		{"s", "stop the answer being written"},
		{"#", "The selected answer"},
		{"y", "copy the whole answer (markdown)"},
		{"Y", "copy its last code block"},
		{"1y .. 9y", "copy its block N: a code block, a table, a list, a quote, a heading or a paragraph (the numbers are on the row under the answer, and on a code box's top edge)"},
		{"] [", "walk to the next or previous block of the chat, of any kind; y or enter copies it, esc leaves"},
		{":copy KIND", "copy the first block of that kind (:copy table, :copy code 2); a table as cells for a spreadsheet with :copy table 1 tsv"},
		{"o", "open the answer's chart or image in the system viewer (:image N for another)"},
		{"r", "read it aloud; while reading, r pauses and r again resumes"},
		{"R", "stop reading aloud"},
		{"< >", "while reading: 5 seconds back or on (:seek +10, :seek 1:20 for more)"},
		{"S", "share the conversation: asks first, then copies a public link anyone can open"},
		{"mouse", "the row under the answer: click Copy, Share, Read aloud (Pause, Resume, Stop) or any numbered block; ⧉ Copy on a code box's top edge, or on the block walked to, copies that block"},
		{"#", "Speaking"},
		{"d", "dictate: speak, d again puts the words into the composer to edit and send"},
		{"ctrl-d", "the same in the composer"},
		{"v", "voice mode: talk with ChatGPT out loud (normal chats; starts one if needed)"},
		{"m", "in voice mode: mute or unmute your microphone"},
		{"v  esc", "in voice mode: end it; the conversation opens with what was said"},
		{"#", "Window"},
		{":", "command line: tab completes, ↑↓ history"},
		{"?", "this help"},
		{":q  ctrl-c", "quit (q alone does not, so a slip of the hand cannot close gpttui)"},
		{"mouse", "click a conversation to open it, a message to select it, an action under the answer, the composer to write; the wheel scrolls"},
		{"#", "Commands"},
	}
	for _, c := range commands {
		out = append(out, [2]string{strings.TrimSpace(":" + c.name + " " + c.args), c.help})
	}
	out = append(out,
		[2]string{"#", "Settings (~/.config/gpttui/config)"},
		[2]string{"read_aloud", "chatgpt plays ChatGPT's voice (mpv, ffplay, pw-play or paplay); susu hands it to susu"},
		[2]string{"voice", "ChatGPT's voice for reading aloud: " + strings.Join(voices, ", ")},
		[2]string{"paste_as_file", "a paste longer than this many characters (or over 40 lines) becomes an attached file; default 2000, 0 never"},
		[2]string{"previews", "on (default) shows a card under an answer for its first links and draws ![pictures] from the web, fetched by gpttui to public addresses only; off shows neither"},
		[2]string{"images", "on (default) draws charts and images in the answers; off shows one line and fetches nothing (GPTTUI_IMAGES=kitty|sixel|off picks the terminal's way)"},
	)
	return out
}

func (m *window) drawHelp(cv *tk.Canvas) {
	lines := append(helpLines(), m.sectionHelp()...)
	w, h := min(96, m.w-2), min(len(lines)+4, m.h-2)
	x, y := (m.w-w)/2, max(1, (m.h-h)/2)
	bg := m.theme.Pop()
	cv.Box(x, y, w, h, tk.Style{FG: m.theme.Line(), BG: bg}, tk.Style{BG: bg})
	ix, iy, iw, ih := x+2, y+1, w-4, h-2
	cv.Text(ix, iy, "gpttui keys and commands", tk.Style{Bold: true, BG: bg}, iw)
	cv.TextRight(ix, iy, iw, "j k scroll  esc close", tk.Style{Faint: true, BG: bg})
	room := ih - 2
	m.helpTop = max(0, min(m.helpTop, len(lines)-room))
	kw := min(22, iw/3)
	for i, l := range lines[m.helpTop:min(len(lines), m.helpTop+room)] {
		ly := iy + 2 + i
		if l[0] == "#" {
			cv.Text(ix, ly, l[1], tk.Style{Bold: true, FG: m.theme.Accent(), BG: bg}, iw)
			continue
		}
		cv.Text(ix, ly, l[0], tk.Style{Bold: true, BG: bg}, kw)
		cv.Text(ix+kw+1, ly, l[1], tk.Style{BG: bg}, iw-kw-1)
	}
}
