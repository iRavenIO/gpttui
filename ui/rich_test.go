package ui

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	tk "gitlab.com/koushamad/tuikit/ui"
)

func TestLatexToUnicode(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`x^2 + y^2 = z^2`, `x² + y² = z²`},
		{`x^{n+1}`, `xⁿ⁺¹`},
		{`e^{-x^2}`, `e⁻ˣ²`},
		{`a_i + b_{ij}`, `aᵢ + bᵢⱼ`},
		{`a_{n+1}`, `aₙ₊₁`},
		{`x^q`, `x^q`},
		{`x^{qz}`, `x^(qz)`},
		{`a \leq b \geq c \neq d \approx e`, `a ≤ b ≥ c ≠ d ≈ e`},
		{`3 \times 4 \cdot 5 \pm 1`, `3 × 4 · 5 ± 1`},
		{`\infty \to \rightarrow`, `∞ → →`},
		{`\alpha + \beta = \Gamma`, `α + β = Γ`},
		{`\sqrt{x}`, `√x`},
		{`\sqrt{x^2+y^2}`, `√(x²+y²)`},
		{`\sqrt[3]{x}`, `∛x`},
		{`\frac{a}{b}`, `a/b`},
		{`\frac{a+b}{2}`, `(a+b)/2`},
		{`\frac{1}{\sqrt{2}}`, `1/√2`},
		{`\text{area} = \pi r^2`, `area = π r²`},
		{`\mathrm{d}x`, `dx`},
		{`\left( \frac{1}{2} \right)`, `( 1/2 )`},
		{`\sum_{i=1}^{n} i`, `∑ᵢ₌₁ⁿ i`},
		{`\hat{x} + \vec{v}`, "x\u0302 + v\u20D7"},
		{`50\% \$`, `50% $`},
		{`\foo`, `foo`},
	} {
		if got := latexToUnicode(c.in); got != c.want {
			t.Errorf("%s -> %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRenderMath(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`The area is \(\pi r^2\) here.`, `The area is π r² here.`},
		{`Sum: $x^2$ and $n$.`, `Sum: x² and n.`},
		{`It costs $5 and $10 in total.`, `It costs $5 and $10 in total.`},
		{`From $5-$10 each.`, `From $5-$10 each.`},
		{`Write \$5 or $a_1$.`, `Write $5 or a₁.`},
		{"Here:\n\n$$E = mc^2$$\n\nok", "Here:\n\n\n\nE = mc²\n\n\n\nok"},
		{`Display \[ \frac{a}{b} \leq 1 \] done`, "Display \n\na/b ≤ 1\n\n done"},
		{"Code `x $a_1$ \\(y\\)` stays $b$.", "Code `x $a_1$ \\(y\\)` stays b."},
		{"```\n$$x^2$$ \\(y\\) $z$\n```", "```\n$$x^2$$ \\(y\\) $z$\n```"},
		{`$x+1$ and $x + 1 = 2$`, `x+1 and x + 1 = 2`},
		{`unclosed \( x^2`, `unclosed \( x^2`},
	} {
		if got := renderMath(c.in); got != c.want {
			t.Errorf("%q -> %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCleanMarkup(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`Sales rose <FileCite ref_id="turn0file0" /> sharply.`, `Sales rose sharply.`},
		{`Sales rose.<FileCite ref_id="turn0file0" />`, `Sales rose.`},
		{`See <Cite a="b"/><Cite a="c"/> now`, `See now`},
		{"Fact\ue200cite\ue202turn0search0\ue202turn0search1\ue201 and more.", `Fact and more.`},
		{"A \ue200filecite\ue202turn1file0\ue201.", `A.`},
		{"stray \ue202 mark", `stray  mark`},
		{`a <b>bold</b> and x < y > z`, `a <b>bold</b> and x < y > z`},
		{"```html\n<Widget a=\"1\" />\n```", "```html\n<Widget a=\"1\" />\n```"},
		{"Use `<Foo />` here <Foo />", "Use `<Foo />` here"},
		{"  indented <Foo/>\n  next", "  indented\n  next"},
	} {
		if got := cleanMarkup(c.in); got != c.want {
			t.Errorf("%q -> %q, want %q", c.in, got, c.want)
		}
	}
}

func TestPlainTextHasNoMarkup(t *testing.T) {
	got := plainText("Area is \\(\\pi r^2\\) <FileCite ref_id=\"x\" /> done.")
	if got != "Area is π r² done." {
		t.Fatalf("got %q", got)
	}
}

func TestCopyAnswerKeepsMathButDropsMarkup(t *testing.T) {
	m, _, copied := newTest(t, &fakeBackend{})
	m.thread = Thread{ID: "c", Messages: []Message{{ID: "a", Role: "assistant", Text: "Area \\(x^2\\) <FileCite ref_id=\"r\" />."}}}
	m.msgSel = 0
	m.focus = paneChat
	keys(m, "y")
	if len(*copied) != 1 || (*copied)[0] != "Area \\(x^2\\)." {
		t.Fatalf("copied %q", *copied)
	}
}

// --- code boxes ---------------------------------------------------------------

const boxAnswer = "Intro.\n\n```python\nprint(\"hi\")\nfor i in range(3):\n    print(i)\n```\n\nBetween.\n\n```sh\necho two\n```\n\nEnd."

func showChat(t *testing.T, m *window, text string) {
	t.Helper()
	m.thread = Thread{ID: "c", Messages: []Message{{Role: "user", Text: "go"}, {ID: "a", Role: "assistant", Text: text}}}
	m.msgSel = 1
	m.focus = paneChat
	m.follow = false
	m.scroll = 0
}

func TestCodeBoxIsDrawn(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	showChat(t, m, boxAnswer)
	view := m.View()
	first, second := codeNum(boxAnswer, 1), codeNum(boxAnswer, 2)
	for _, want := range []string{fmt.Sprintf("╭─ %d · python", first), "⧉ Copy", "│ print(\"hi\")", "│     print(i)", fmt.Sprintf("╭─ %d · sh", second), "│ echo two"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, codeMarkPrefix) || strings.Contains(view, codeEndPrefix) {
		t.Fatal("a marker leaked into the view")
	}
	// a box is closed by its bottom edge, and each body line sits between side edges
	tops, bottoms := 0, 0
	for _, l := range m.layout(100) {
		switch l.kind {
		case lineCodeTop:
			tops++
		case lineCodeBottom:
			bottoms++
		}
	}
	if tops != 2 || bottoms != 2 {
		t.Fatalf("%d tops, %d bottoms", tops, bottoms)
	}
}

func TestCodeBoxesFitNarrowPanes(t *testing.T) {
	long := "```go\nfmt.Println(\"a quite long line of code that cannot fit in a narrow pane at all, really\")\n```"
	for _, w := range []int{50, 60, 89, 100} {
		m, _, _ := newTest(t, &fakeBackend{})
		m.Update(tea.WindowSizeMsg{Width: w, Height: 30})
		showChat(t, m, long)
		for i, line := range strings.Split(m.View(), "\n") {
			if n := len([]rune(line)); n > w {
				t.Fatalf("width %d: line %d is %d cells: %q", w, i, n, line)
			}
		}
		x, _, cw, _, _, _ := m.chatBox()
		for _, l := range m.layout(cw - 4) {
			if l.kind == lineCodeTop {
				if lx, lw, ok := m.copyLabelAt(x+2+2, cw-4-2, l); ok && (lx < x || lx+lw > x+cw) {
					t.Fatalf("width %d: label at %d,%d outside the pane", w, lx, lw)
				}
			}
		}
	}
}

func TestStreamingUnclosedBlockHasABox(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	showChat(t, m, "Here:\n\n```go\nfunc main() {\n")
	view := m.View()
	if !strings.Contains(view, "╭─ 2 · go") || !strings.Contains(view, "╰") {
		t.Fatalf("an open block must still be a box:\n%s", view)
	}
}

func TestCodeInAListItemKeepsItsText(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	showChat(t, m, "- item\n  ```py\n  x=1\n  ```\n- other")
	view := m.View()
	if !strings.Contains(view, "item") || !strings.Contains(view, "╭─ 2 · py") || !strings.Contains(view, "x=1") || !strings.Contains(view, "other") {
		t.Fatalf("view:\n%s", view)
	}
	if strings.Contains(view, codeMarkPrefix) {
		t.Fatal("marker leaked")
	}
}

func TestClickingCopyCopiesTheBlockAndShowsCopied(t *testing.T) {
	m, _, copied := newTest(t, &fakeBackend{})
	showChat(t, m, boxAnswer)
	m.View()
	var h *hit
	for i := range m.hits {
		if m.hits[i].kind == hitCopy && m.hits[i].act == codeNum(boxAnswer, 2) {
			h = &m.hits[i]
		}
	}
	if h == nil {
		t.Fatalf("no Copy hit for the second code block (block %d)", codeNum(boxAnswer, 2))
	}
	if !strings.Contains(strings.Split(m.View(), "\n")[h.y], "⧉ Copy") {
		t.Fatal("the label is not where the hit is")
	}
	var cmd tea.Cmd = m.mouse(tea.MouseMsg{X: h.x + 1, Y: h.y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if len(*copied) != 1 || (*copied)[0] != "echo two" {
		t.Fatalf("copied %q", *copied)
	}
	if !strings.Contains(strings.Split(m.View(), "\n")[h.y], "✓ Copied") {
		t.Fatalf("no ✓ Copied:\n%s", m.View())
	}
	// block 1 does not show it
	if strings.Count(m.View(), "✓ Copied") != 1 {
		t.Fatal("only the copied block shows it")
	}
	// the tick clears it
	seq := m.copied.seq
	m.Update(copiedClearMsg{seq - 1})
	if !m.copied.on {
		t.Fatal("an older tick must not clear it")
	}
	m.Update(copiedClearMsg{seq})
	if strings.Contains(m.View(), "✓ Copied") {
		t.Fatal("✓ Copied stayed")
	}
	_ = cmd
}

func TestCopyHoverStyle(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	m.mode = tk.ColorsTrue
	showChat(t, m, boxAnswer)
	m.View()
	var h hit
	for _, x := range m.hits {
		if x.kind == hitCopy {
			h = x
			break
		}
	}
	plain := m.View()
	m.mouse(tea.MouseMsg{X: h.x + 1, Y: h.y, Action: tea.MouseActionMotion})
	if m.hover.kind != hitCopy || m.View() == plain {
		t.Fatal("hovering the label must change its look")
	}
}

func TestWalkingTheBlocks(t *testing.T) {
	m, _, copied := newTest(t, &fakeBackend{})
	m.thread = Thread{ID: "c", Messages: []Message{
		{Role: "user", Text: "q1"},
		{Role: "assistant", Text: "one\n\n```a\nA1\n```\n\n```b\nB2\n```"},
		{Role: "user", Text: "q2"},
		{Role: "assistant", Text: "no code here"},
		{Role: "user", Text: "q3"},
		{Role: "assistant", Text: "three\n\n```c\nC3\n```"},
	}}
	m.msgSel, m.focus = 0, paneChat
	// every block is walked, the paragraphs as well as the code
	keys(m, "]")
	if !m.walk.on || m.walk.msg != 1 || m.walk.block != 1 || m.msgSel != 1 {
		t.Fatalf("walk %+v sel %d", m.walk, m.msgSel)
	}
	keys(m, "y")
	if (*copied)[len(*copied)-1] != "one" {
		t.Fatalf("the first block is the paragraph: %q", *copied)
	}
	keys(m, "]", "]")
	if m.walk.block != 3 {
		t.Fatalf("walk %+v", m.walk)
	}
	keys(m, "y")
	if (*copied)[len(*copied)-1] != "B2" {
		t.Fatalf("copied %q", *copied)
	}
	// the answer with no code has a block of its own now
	keys(m, "]")
	if m.walk.msg != 3 || m.walk.block != 1 {
		t.Fatalf("an answer without code is walked too: %+v", m.walk)
	}
	keys(m, "]")
	if m.walk.msg != 5 || m.walk.block != 1 || m.msgSel != 5 {
		t.Fatalf("across messages: %+v", m.walk)
	}
	keys(m, "]", "]")
	if !strings.Contains(m.status, "last block") || m.walk.msg != 5 {
		t.Fatalf("status %q walk %+v", m.status, m.walk)
	}
	keys(m, "enter")
	if (*copied)[len(*copied)-1] != "C3" {
		t.Fatalf("enter copies the walked block: %q", *copied)
	}
	keys(m, "[", "[")
	if m.walk.msg != 3 || m.walk.block != 1 {
		t.Fatalf("back: %+v", m.walk)
	}
	if !strings.Contains(m.View(), "no code here") {
		t.Fatal("the walked block must be in view")
	}
	// the block walked to carries the copy label, and clicking it copies
	var label *hit
	for i := range m.hits {
		if m.hits[i].kind == hitCopy && m.hits[i].index == 3 {
			label = &m.hits[i]
		}
	}
	if label == nil {
		t.Fatalf("the block walked to should offer ⧉ Copy:\n%s", m.View())
	}
	if !strings.Contains(strings.Split(m.View(), "\n")[label.y], "⧉ Copy") {
		t.Fatalf("the label is not where the hit is:\n%s", m.View())
	}
	keys(m, "esc")
	if m.walk.on {
		t.Fatal("esc leaves the walk")
	}
	// counted copies keep working, and other keys leave the walk
	keys(m, "]", "j")
	if m.walk.on {
		t.Fatal("moving leaves the walk")
	}
	keys(m, "1", "y")
	keys(m, "Y")
}

func TestWalkingFromTheTop(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	m.thread = Thread{ID: "c", Messages: []Message{
		{Role: "assistant", Text: "```a\nA\n```"},
		{Role: "user", Text: "q"},
		{Role: "assistant", Text: "```b\nB\n```"},
	}}
	m.msgSel, m.focus = 1, paneChat
	keys(m, "[")
	if m.walk.msg != 0 {
		t.Fatalf("[ from message 1 goes back to message 0: %+v", m.walk)
	}
	m.walk.on = false
	m.msgSel = 1
	keys(m, "]")
	if m.walk.msg != 2 {
		t.Fatalf("] from message 1 goes on to message 2: %+v", m.walk)
	}
	// an answer that is only words still has a block to walk to
	m.thread = Thread{ID: "c", Messages: []Message{{Role: "assistant", Text: "no code"}}}
	m.walk.on, m.msgSel = false, 0
	keys(m, "]")
	if !m.walk.on || m.walk.block != 1 {
		t.Fatalf("walk %+v status %q", m.walk, m.status)
	}
	// a chat with nothing but a question has nothing to copy
	m.thread = Thread{ID: "c", Messages: []Message{{Role: "user", Text: "q"}}}
	m.walk.on = false
	keys(m, "]")
	if !m.bad {
		t.Fatalf("status %q", m.status)
	}
}

// --- pictures -----------------------------------------------------------------

// imgBackend is the fake backend that can also fetch pictures.
type imgBackend struct {
	*fakeBackend
	mu    sync.Mutex
	data  map[string][]byte
	calls []string
	err   error
}

func (b *imgBackend) Image(id string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls = append(b.calls, id)
	if b.err != nil {
		return nil, b.err
	}
	return b.data[id], nil
}

func (b *imgBackend) fetched() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.calls)
}

func testPNG(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), 90, 255})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

type chartWin struct {
	m    *window
	b    *imgBackend
	sys  *fakeSystem
	out  *bytes.Buffer
	dir  string
	text string
}

func newChart(t *testing.T, proto protocol, setting string) *chartWin {
	t.Helper()
	b := &imgBackend{fakeBackend: &fakeBackend{}, data: map[string][]byte{"sediment://file_1": testPNG(300, 150)}}
	dir := t.TempDir()
	m, sys, _ := newTestWith(t, b, Options{Images: setting, ImageDir: dir})
	out := &bytes.Buffer{}
	m.pics = &pictures{proto: proto, cellW: 10, cellH: 20, out: out}
	m.thread = Thread{ID: "c", Messages: []Message{
		{Role: "user", Text: "plot it"},
		{ID: "a", Role: "assistant", Text: "Here is the chart.", Images: []Image{{FileID: "sediment://file_1", W: 790, H: 489}}},
	}}
	m.msgSel, m.focus = 1, paneChat
	sys.have[viewer()] = true
	return &chartWin{m: m, b: b, sys: sys, out: out, dir: dir}
}

// settle runs what the window asks for until it is quiet.
func (c *chartWin) settle() {
	for i := 0; i < 5; i++ {
		drive(c.m, c.m.wantImages())
	}
}

func TestChartIsFetchedCachedAndDrawnWithKitty(t *testing.T) {
	c := newChart(t, protoKitty, "")
	c.m.View()
	c.settle()
	if c.b.fetched() != 1 {
		t.Fatalf("fetched %d times", c.b.fetched())
	}
	path := filepath.Join(c.dir, "sediment_file_1.png")
	if st, err := os.Stat(path); err != nil || st.Mode().Perm()&0o077 != 0 && st.Mode().Perm() != 0o600 {
		t.Fatalf("not cached: %v", err)
	}
	if !strings.Contains(c.out.String(), "a=t,f=100,t=d,i=1000,q=2") {
		t.Fatalf("the picture was not sent to the terminal: %q", c.out.String())
	}
	view := c.m.View()
	if !strings.Contains(view, "\x1b_Ga=d,d=a,q=2") {
		t.Fatal("the frame must delete the old placements")
	}
	if !strings.Contains(view, "a=p,i=1000,p=1,c=") || !strings.Contains(view, "C=1,q=2") {
		t.Fatalf("no placement in the frame")
	}
	if strings.Contains(view, "o opens it") {
		t.Fatal("no stand-in line when the picture is drawn")
	}
	// rows: pane width, shape kept, at most 20
	n := 0
	for _, l := range c.m.layout(100) {
		if l.kind == lineImage {
			n++
			if l.rows > maxImageRows {
				t.Fatalf("%d rows", l.rows)
			}
		}
	}
	if n < 2 || n > maxImageRows {
		t.Fatalf("%d rows for the picture", n)
	}
	// a second window finds it on disk and does not ask again
	c2 := newChart(t, protoKitty, "")
	c2.b.data = nil
	c2.m.opts.ImageDir = c.dir
	c2.m.View()
	c2.settle()
	if c2.b.fetched() != 0 {
		t.Fatal("the cache on disk was not used")
	}
}

func TestChartOnlyOnScreenAndOneAtATime(t *testing.T) {
	c := newChart(t, protoKitty, "")
	c.b.data["sediment://file_2"] = testPNG(100, 100)
	var msgs []Message
	for i := 0; i < 30; i++ {
		msgs = append(msgs, Message{Role: "user", Text: "q"}, Message{Role: "assistant", Text: "a"})
	}
	msgs = append(msgs, Message{Role: "assistant", Text: "late", Images: []Image{{FileID: "sediment://file_2", W: 100, H: 100}}})
	msgs[1].Images = []Image{{FileID: "sediment://file_1", W: 300, H: 150}}
	c.m.thread.Messages = msgs
	c.m.msgSel, c.m.follow, c.m.scroll = 1, false, 0
	c.m.View()
	c.settle()
	if got := c.b.calls; len(got) != 1 || got[0] != "sediment://file_1" {
		t.Fatalf("only the picture on screen is fetched: %v", got)
	}
	c.m.msgSel, c.m.follow = len(msgs)-1, true
	c.m.View()
	c.settle()
	if len(c.b.calls) != 2 {
		t.Fatalf("calls %v", c.b.calls)
	}
}

func TestChartStandInLineWithoutAProtocol(t *testing.T) {
	c := newChart(t, protoNone, "")
	view := c.m.View()
	c.settle()
	if !strings.Contains(view, "Chart · 790×489 · o opens it") {
		t.Fatalf("no stand-in line:\n%s", view)
	}
	if c.b.fetched() != 0 {
		t.Fatal("nothing is fetched when nothing can be drawn")
	}
}

func TestImagesOffDrawsOnlyTheLineAndFetchesNothing(t *testing.T) {
	c := newChart(t, protoKitty, "off")
	view := c.m.View()
	c.settle()
	if !strings.Contains(view, "Chart · 790×489") || strings.Contains(view, "o opens it") || strings.Contains(view, "\x1b_G") {
		t.Fatalf("view:\n%s", view)
	}
	keys(c.m, "o")
	if c.b.fetched() != 0 || !c.m.bad {
		t.Fatalf("off fetches nothing: %d %q", c.b.fetched(), c.m.status)
	}
}

func TestFailedChartIsTriedAgainThenFallsBackToTheLine(t *testing.T) {
	c := newChart(t, protoKitty, "")
	clock := time.Now()
	c.m.now = func() time.Time { return clock }
	c.b.err = errors.New("no such file")
	c.m.View()
	c.settle()
	if c.b.fetched() != 1 || c.m.status != "" {
		t.Fatalf("first failure is quiet: %d %q", c.b.fetched(), c.m.status)
	}
	c.settle()
	if c.b.fetched() != 1 {
		t.Fatal("no new try before the delay")
	}
	clock = clock.Add(6 * time.Second)
	c.settle()
	if c.b.fetched() != 2 || c.m.status != "" {
		t.Fatalf("second try: %d %q", c.b.fetched(), c.m.status)
	}
	clock = clock.Add(6 * time.Second)
	c.settle()
	if c.b.fetched() != 3 || !strings.Contains(c.m.status, "Could not load") {
		t.Fatalf("last failure shows a line: %d %q", c.b.fetched(), c.m.status)
	}
	clock = clock.Add(time.Minute)
	c.settle()
	view := c.m.View()
	if !strings.Contains(view, "Chart · 790×489 · o opens it") || strings.Contains(view, "a=p,") {
		t.Fatalf("view:\n%s", view)
	}
	if c.b.fetched() != 3 {
		t.Fatal("after the last failure it is not asked for again")
	}
}

func TestStreamedAnswerPicturesWaitForTheEnd(t *testing.T) {
	c := newChart(t, protoKitty, "")
	c.m.busy = pageStreaming
	c.m.sentAt = 0
	c.m.View()
	c.settle()
	if c.b.fetched() != 0 {
		t.Fatalf("fetched %d while streaming", c.b.fetched())
	}
	c.m.busy = pageIdle
	c.settle()
	if c.b.fetched() != 1 {
		t.Fatalf("fetched %d after the answer", c.b.fetched())
	}
}

func TestMarksDifferWhenContentDiffers(t *testing.T) {
	p := &pictures{}
	last := uint32(0)
	for h := uint32(0); h < 3000; h++ {
		m := p.markOf("k", h*markSpace) // every value maps to the same slot
		if m == last {
			t.Fatalf("mark repeated at %d", h)
		}
		last = m
	}
	if p.markOf("k", 2999*markSpace) != last {
		t.Fatal("same content, same mark")
	}
}

func TestTooSmallWindowDeletesKittyPictures(t *testing.T) {
	c := newChart(t, protoKitty, "")
	c.m.View()
	c.settle()
	c.m.View()
	c.m.w, c.m.h = 30, 8
	if !strings.Contains(c.m.View(), "a=d,d=a") {
		t.Fatal("a window too small for pictures must delete them")
	}
}

func TestKittyCleanupFreesOnlyOwnPictures(t *testing.T) {
	out := &bytes.Buffer{}
	p := &pictures{proto: protoKitty, out: out}
	p.kittyID("a")
	p.kittyID("b")
	p.cleanup()
	s := out.String()
	if !strings.Contains(s, "a=d,d=I,i=1000,") || !strings.Contains(s, "a=d,d=I,i=1001,") || strings.Contains(s, "d=A") {
		t.Fatalf("%q", s)
	}
}

func TestOpenImage(t *testing.T) {
	c := newChart(t, protoNone, "")
	keys(c.m, "o")
	var started []string
	for _, s := range c.sys.started {
		started = append(started, strings.Join(s, " "))
	}
	want := viewer() + " " + filepath.Join(c.dir, "sediment_file_1.png")
	if len(started) != 1 || started[0] != want {
		t.Fatalf("started %v, want %q", started, want)
	}
	// the file is there and a second `o` uses it
	keys(c.m, "o")
	if c.b.fetched() != 1 || len(c.sys.started) != 2 {
		t.Fatalf("fetched %d, started %d", c.b.fetched(), len(c.sys.started))
	}
	drive(c.m, c.m.execute("image 2"))
	if !c.m.bad || !strings.Contains(c.m.status, "no picture 2") {
		t.Fatalf("status %q", c.m.status)
	}
	drive(c.m, c.m.execute("image 1"))
	if len(c.sys.started) != 3 {
		t.Fatalf("started %d", len(c.sys.started))
	}
	c.m.msgSel = 0
	keys(c.m, "o")
	if !c.m.bad || !strings.Contains(c.m.status, "no picture") {
		t.Fatalf("status %q", c.m.status)
	}
}

func TestOpenImageWithoutAViewer(t *testing.T) {
	c := newChart(t, protoNone, "")
	delete(c.sys.have, viewer())
	keys(c.m, "o")
	if !c.m.bad || !strings.Contains(c.m.status, "No viewer found") || len(c.sys.started) != 0 {
		t.Fatalf("status %q", c.m.status)
	}
}

func TestStreamingImagesLandOnTheMessage(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	m.busy = pageStreaming
	m.thread.Messages = []Message{{Role: "user", Text: "q"}, {Role: "assistant"}}
	m.sentAt = 0
	imgs := []Image{{FileID: "f1", W: 10, H: 5}}
	m.event(eventMsg{ev: Event{Kind: "delta", Images: imgs}, ok: true})
	if got := m.thread.Messages[1].Images; len(got) != 1 || got[0].FileID != "f1" {
		t.Fatalf("images %v", got)
	}
	m.event(eventMsg{ev: Event{Kind: "done"}, ok: true})
	if len(m.thread.Messages) != 2 {
		t.Fatal("an answer that is only a picture stays")
	}
}

func TestSixelFrameCarriesThePictureAndHistory(t *testing.T) {
	c := newChart(t, protoSixel, "")
	c.m.View()
	c.settle()
	view := c.m.View()
	if !strings.Contains(view, "\x1bP") {
		t.Fatal("no Sixel data in the frame")
	}
	if strings.Contains(c.out.String(), "\x1b_G") {
		t.Fatal("Sixel sends nothing outside the frame")
	}
}

func TestFit(t *testing.T) {
	p := &pictures{cellW: 10, cellH: 20}
	for _, c := range []struct {
		w, h, max  int
		cols, rows int
		capped     bool
	}{
		{790, 489, 80, 64, 20, true}, // 80 cols would be 25 rows: capped, and narrower to keep the shape
		{400, 100, 80, 80, 10, false},
		{100, 100, 20, 20, 10, false},
		{100, 400, 80, 10, 20, true},
		{0, 0, 10, 10, 4, false},
	} {
		cols, rows, capped := p.fit(c.w, c.h, c.max)
		if cols != c.cols || rows != c.rows || capped != c.capped {
			t.Errorf("fit(%d,%d,%d) = %d,%d,%v, want %d,%d,%v", c.w, c.h, c.max, cols, rows, capped, c.cols, c.rows, c.capped)
		}
	}
}

func TestProbeAnswers(t *testing.T) {
	for _, c := range []struct {
		reply        string
		kitty, sixel bool
		done         bool
	}{
		{"\x1b_Gi=31;OK\x1b\\\x1b[?62;4;22c", true, true, true},
		{"\x1b[?62;22c", false, false, true},
		{"\x1b[?64;4c", false, true, true},
		{"\x1b_Gi=31;OK\x1b\\", true, false, false},
		{"", false, false, false},
	} {
		k, s, done := parseProbe([]byte(c.reply))
		if (done && (k != c.kitty || s != c.sixel)) || done != c.done {
			t.Errorf("%q -> %v %v %v", c.reply, k, s, done)
		}
	}
	if k, _ := parseProbeEnd([]byte("\x1b_Gi=31;OK\x1b\\")); !k {
		t.Error("an answer without DA1 still counts")
	}
}

func TestKittyTransmitIsChunkedAndQuiet(t *testing.T) {
	out := &bytes.Buffer{}
	p := &pictures{proto: protoKitty, out: out}
	data := bytes.Repeat([]byte{7}, 10000)
	if err := p.transmit("x", data); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.HasPrefix(s, "\x1b_Ga=t,f=100,t=d,i=1000,q=2,m=1;") || !strings.Contains(s, "\x1b_Gm=0,q=2;") {
		t.Fatalf("chunks: %.120q", s)
	}
	if strings.Count(s, "\x1b\\") != 4 { // 10000 bytes = 13336 base64 characters = 4 chunks
		t.Fatalf("%d chunks", strings.Count(s, "\x1b\\"))
	}
	p2 := &pictures{proto: protoSixel, out: out}
	out.Reset()
	p2.transmit("x", data)
	if out.Len() != 0 {
		t.Fatal("only kitty is sent anything")
	}
}

func TestKittyFrameMarksChangeWhenPicturesMove(t *testing.T) {
	p := &pictures{proto: protoKitty, cellW: 10, cellH: 20}
	frame := "top\nrow1\nrow2\nrow3\nrow4"
	a := p.overlay(frame, []placement{{x: 2, y: 1, cols: 5, rows: 2, id: "f"}})
	b := p.overlay(frame, []placement{{x: 2, y: 2, cols: 5, rows: 2, id: "f"}})
	if strings.Split(a, "\n")[0] == strings.Split(b, "\n")[0] {
		t.Fatal("the first line must change when a picture moves, so the delete is sent")
	}
	if got := p.overlay(frame, []placement{{x: 2, y: 1, cols: 5, rows: 2, id: "f"}}); got != a {
		t.Fatal("the same picture, the same frame")
	}
	gone := p.overlay(frame, nil)
	if !strings.Contains(strings.Split(gone, "\n")[0], "a=d,d=a") {
		t.Fatal("when the last picture goes, the delete still goes out")
	}
	if len(strings.Split(a, "\n")) != 5 {
		t.Fatal("the frame keeps its lines")
	}
	fresh := &pictures{proto: protoKitty}
	if fresh.overlay(frame, nil) != frame {
		t.Fatal("no pictures ever: the frame is untouched")
	}
}

func TestSixelGhostRowsAreTouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.png")
	os.WriteFile(path, testPNG(60, 30), 0o600)
	p := &pictures{proto: protoSixel, cellW: 10, cellH: 20}
	frame := "t\nr1\nr2\nr3\nr4\nr5"
	one := p.overlay(frame, []placement{{x: 1, y: 1, cols: 4, rows: 2, id: "f", path: path}})
	two := p.overlay(frame, []placement{{x: 1, y: 3, cols: 4, rows: 2, id: "f", path: path}})
	l1, l2 := strings.Split(one, "\n"), strings.Split(two, "\n")
	// row 1 had the picture and has none now: it must differ from a plain row so it is sent again
	if l2[1] == "r1" || l2[2] == "r2" {
		t.Fatalf("the old rows are not touched: %q %q", l2[1], l2[2])
	}
	if l1[2] == "r2" || !strings.Contains(l2[4], "\x1bP") {
		t.Fatal("the picture is on its last row")
	}
}

func TestWindowIgnoresPicturesDuringPopups(t *testing.T) {
	c := newChart(t, protoKitty, "")
	c.m.View()
	c.settle()
	c.m.popup = popHelp
	if strings.Contains(c.m.View(), "a=p,") {
		t.Fatal("a popup covers the chat: no placement over it")
	}
}

func TestPictureRowsMakeTheMessageTaller(t *testing.T) {
	c := newChart(t, protoKitty, "")
	with := len(c.m.layout(100))
	c.m.pics.proto = protoNone
	without := len(c.m.layout(100))
	if with <= without+1 {
		t.Fatalf("with %d, without %d", with, without)
	}
	_ = time.Second
}
