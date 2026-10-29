package ui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

// A Persian answer used to be drawn as its stripped text, right-aligned:
// readable, but without a heading, a link, an indent or a colour anywhere.
// These tests hold it to the same structure an English answer gets.

// newColorTest is a window whose renderer colours its output, so the styles
// a line carries can be looked at on the canvas.
func newColorTest(t *testing.T) *window {
	t.Helper()
	m := newWindow(&fakeBackend{}, Options{}, palette{Theme: tk.Theme{Dark: true}}, tk.ColorsTrue)
	m.frameEvery = time.Hour
	m.sys = &fakeSystem{have: map[string]bool{}}
	m.copyText = func(string) error { return nil }
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	drive(m, m.Init())
	return m
}

// answerCanvas draws answer text on a canvas w cells wide, one row to a
// line of the chat.
func answerCanvas(t *testing.T, m *window, text string, w int) (*tk.Canvas, []chatLine) {
	t.Helper()
	m.thread = Thread{ID: "x", Messages: []Message{{Role: "assistant", Text: text}}}
	lines := m.layout(w)
	cv := tk.NewCanvas(w, max(len(lines), 1))
	for i, l := range lines {
		m.drawLine(cv, 0, i, w, l)
	}
	return cv, lines
}

// rowOf is the row of the canvas whose text holds s, and its text.
func rowOf(cv *tk.Canvas, s string) (int, string, bool) {
	for y, row := range strings.Split(cv.Plain(), "\n") {
		if strings.Contains(row, s) {
			return y, row, true
		}
	}
	return 0, "", false
}

func TestPersianHeadingIsStillBold(t *testing.T) {
	m := newColorTest(t)
	cv, _ := answerCanvas(t, m, "## سلام دنیا\n\nمتن ساده است.", 60)
	y, _, ok := rowOf(cv, tk.Visual("سلام دنیا"))
	if !ok {
		t.Fatalf("the heading was not drawn:\n%s", cv.Plain())
	}
	bold := false
	for x := 0; x < cv.W; x++ {
		if cv.At(x, y).St.Bold {
			bold = true
		}
	}
	if !bold {
		t.Error("a Persian heading should be drawn bold, as an English one is")
	}
}

func TestPersianAnswerKeepsTheColoursOfItsWords(t *testing.T) {
	m := newColorTest(t)
	cv, _ := answerCanvas(t, m, "**مهم** و بعد متن", 60)
	styles := map[tk.Style]bool{}
	y, _, ok := rowOf(cv, tk.Visual("مهم"))
	if !ok {
		t.Fatalf("the text was not drawn:\n%s", cv.Plain())
	}
	for x := 0; x < cv.W; x++ {
		if c := cv.At(x, y); c.R != ' ' {
			styles[c.St] = true
		}
	}
	if len(styles) < 2 {
		t.Errorf("a bold word in a Persian line should keep its own style, got %d styles on the row", len(styles))
	}
}

// Every line of a Persian paragraph has to end at the same column. It used
// to be measured on the text, so a line with a joiner or a lam-alef in it
// came up short of the margin.
func TestPersianParagraphReachesTheRightMargin(t *testing.T) {
	const text = "می‌روم به خانه و کتاب‌های لازم را برمی‌دارم تا در راه بخوانم، " +
		"چون لالایی مادرم را به یاد می‌آورم و دلم می‌خواهد بنویسم."
	for _, w := range []int{40, 52, 61} {
		m := newColorTest(t)
		cv, lines := answerCanvas(t, m, text, w)
		rows := strings.Split(cv.Plain(), "\n")
		ends := map[int]int{}
		for i, l := range lines {
			if l.kind != lineAnswer || strings.TrimSpace(stripANSI(l.text)) == "" || i >= len(rows) {
				continue
			}
			ends[runewidth.StringWidth(strings.TrimRight(rows[i], " "))]++
		}
		if len(ends) > 1 {
			t.Errorf("width %d: the lines of one paragraph end at %v, not all at one column:\n%s", w, ends, cv.Plain())
		}
	}
}

// The renderer marks a list item with an indent. In a right-to-left line
// that indent belongs on the right, where the text begins.
func TestPersianListKeepsItsIndent(t *testing.T) {
	m := newColorTest(t)
	cv, _ := answerCanvas(t, m, "متن:\n\n- یکی\n- دوتا\n", 40)
	plain, item := cv.Plain(), tk.Visual("یکی")
	y, row, ok := rowOf(cv, item)
	if !ok {
		t.Fatalf("the list item was not drawn:\n%s", plain)
	}
	if !strings.HasSuffix(strings.TrimRight(row, " "), item) {
		// the bullet sits after the words, on the right of the line
		if !strings.Contains(row, item) {
			t.Fatalf("row %d: %q", y, row)
		}
	}
	if strings.HasPrefix(strings.TrimLeft(row, " "), item) {
		t.Errorf("a Persian list item should hang from the right margin, got %q", row)
	}
}

// A paragraph decides its own direction. An English paragraph in a Persian
// answer must stay on the left, and the other way round.
func TestEachParagraphKeepsItsOwnDirection(t *testing.T) {
	m := newColorTest(t)
	_, lines := answerCanvas(t, m, "سلام به همه\n\nHello everyone\n\nخداحافظ", 60)
	var dirs []tk.Dir
	for _, l := range lines {
		if l.kind == lineAnswer && strings.TrimSpace(stripANSI(l.text)) != "" {
			dirs = append(dirs, l.dir)
		}
	}
	want := []tk.Dir{tk.DirRTL, tk.DirLTR, tk.DirRTL}
	if len(dirs) != len(want) {
		t.Fatalf("%d paragraphs of text, want %d (%v)", len(dirs), len(want), dirs)
	}
	for i := range want {
		if dirs[i] != want[i] {
			t.Errorf("paragraph %d reads %v, want %v", i+1, dirs[i], want[i])
		}
	}
}

// A long Persian line is cut at its end, which is on the left, so the
// ellipsis goes there.
func TestALongPersianTitleIsCutAtItsEnd(t *testing.T) {
	drawn, w := visualFit("سلام دنیا خوبی چه خبر", 8)
	if w > 8 {
		t.Fatalf("%q is %d cells wide", drawn, w)
	}
	if !strings.HasPrefix(drawn, "…") {
		t.Errorf("a Persian title should be cut on the left, got %q", drawn)
	}
	if drawn, _ := visualFit("hello there world", 8); !strings.HasSuffix(drawn, "…") {
		t.Errorf("an English title is cut on the right, got %q", drawn)
	}
}

// A link in a Persian line is clickable: the link's cells in the rendered
// line are mapped to the columns its letters were drawn in. Such a line
// used to be left out of the hit list altogether.
func TestALinkInAPersianLineIsClickable(t *testing.T) {
	m := newColorTest(t)
	m.thread = Thread{ID: "x", Messages: []Message{{Role: "assistant", Text: "درباره [پروژه](https://example.com/p) بخوان."}}}
	m.View()
	var links []hit
	for _, h := range m.hits {
		if h.kind == hitLink {
			links = append(links, h)
		}
	}
	if len(links) == 0 {
		t.Fatalf("a link in a Persian answer should be clickable:\n%s", m.View())
	}
	for _, h := range links {
		if h.w <= 0 {
			t.Errorf("a link covers %d cells", h.w)
		}
	}
}

// Dragging over part of a Persian line copies exactly those words, in the
// order they are written, so they paste the right way round. The whole row
// used to be taken whatever was covered.
func TestDraggingOverPartOfAPersianLineCopiesThoseWords(t *testing.T) {
	m := newColorTest(t)
	m.thread = Thread{ID: "x", Messages: []Message{{Role: "assistant", Text: "یک دو سه چهار پنج"}}}
	m.View()
	ix, iw, top, _ := m.chatInner()
	lines := m.layout(iw)
	row := -1
	for i, l := range lines {
		if l.kind == lineAnswer && strings.TrimSpace(stripANSI(l.text)) != "" {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatal("the answer was not laid out")
	}
	d, ok := m.selRow(lines[row], ix, iw)
	if !ok {
		t.Fatal("the row holds no text")
	}
	whole := d.cut(0, ix+iw+1)
	if strings.TrimSpace(whole) != "یک دو سه چهار پنج" {
		t.Fatalf("the whole row reads %q", whole)
	}
	// the last two words are drawn on the left of the line
	part := d.cut(d.x0, d.x0+tk.Layout("چهار پنج").Width+1)
	if !strings.Contains(part, "پنج") {
		t.Errorf("a drag over the left of the line should copy the words written last, got %q", part)
	}
	if strings.Contains(part, "یک") {
		t.Errorf("it should not reach the words on the right, got %q", part)
	}
	m.sel = textSel{on: true, a: selPoint{line: row, x: d.x0}, b: selPoint{line: row, x: d.x0 + 3}}
	_ = top
	if got := m.selectedText(); strings.TrimSpace(got) == "" {
		t.Error("a selection inside a Persian row should copy something")
	}
}

// The mode is a setting, so a terminal that lays Arabic out itself can be
// told to.
func TestRTLModeCanBeTurnedOff(t *testing.T) {
	defer tk.SetMode(tk.CurrentMode())
	m := newColorTest(t)
	drive(m, m.execute("rtl off"))
	if tk.CurrentMode() != tk.ModeOff || rtlName() != "off" {
		t.Fatalf("mode is %v (%s)", tk.CurrentMode(), rtlName())
	}
	cv, _ := answerCanvas(t, m, "سلام دنیا", 40)
	if !strings.Contains(cv.Plain(), "سلام دنیا") {
		t.Errorf("with the mode off the text is handed over untouched:\n%s", cv.Plain())
	}
	drive(m, m.execute("rtl shape"))
	if tk.CurrentMode() != tk.ModeShape {
		t.Fatal("rtl shape turns the shaping back on")
	}
	cv, _ = answerCanvas(t, m, "سلام دنیا", 40)
	if !strings.Contains(cv.Plain(), tk.Visual("سلام دنیا")) {
		t.Errorf("shaped again:\n%s", cv.Plain())
	}
	if c := m.execute("rtl sideways"); c == nil {
		t.Error("an unknown mode should be refused")
	}
}
