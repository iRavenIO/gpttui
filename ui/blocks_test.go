package ui

import (
	"reflect"
	"strings"
	"testing"
)

const richAnswer = "# Title\n\n" +
	"A first paragraph with **bold** in it.\n\n" +
	"- one\n- two\n- three\n\n" +
	"| City | People |\n|---|---:|\n| Tehran | 9 |\n| Rasht | 1 |\n\n" +
	"> a quote\n> over two lines\n\n" +
	"---\n\n" +
	"```python\nprint(\"hi\")\n```\n\n" +
	"Last words."

func TestBlocksOfAnAnswer(t *testing.T) {
	blocks := blocksOf(richAnswer)
	var kinds []string
	for _, b := range blocks {
		kinds = append(kinds, b.kind.String())
	}
	want := []string{"heading", "text", "list", "table", "quote", "rule", "code", "text"}
	if !reflect.DeepEqual(kinds, want) {
		t.Fatalf("kinds %v, want %v", kinds, want)
	}
	// numbered in order, the rule left out: it is a line, not something to paste
	var nums []int
	for _, b := range blocks {
		nums = append(nums, b.n)
	}
	if !reflect.DeepEqual(nums, []int{1, 2, 3, 4, 5, 0, 6, 7}) {
		t.Fatalf("numbers %v", nums)
	}
	if n := len(copyableBlocks(richAnswer)); n != 7 {
		t.Fatalf("%d copyable blocks, want 7", n)
	}
	labels := map[string]bool{}
	for _, b := range copyableBlocks(richAnswer) {
		labels[b.label()] = true
	}
	for _, want := range []string{"Title", "Table", "List", "Quote", "python", "Text"} {
		if !labels[want] {
			t.Errorf("no block labelled %q, got %v", want, labels)
		}
	}
}

// The splitter must not lose anything: every word of the answer has to be
// in some block, or it could never be copied.
func TestNoWordsAreLostBetweenBlocks(t *testing.T) {
	for _, md := range []string{richAnswer, cannedAnswer, boxAnswer, "one\n\n\n\ntwo", "- a\n\n- b\n", "سلام\n\n- یکی\n- دوتا"} {
		var all strings.Builder
		for _, b := range blocksOf(md) {
			// a code block copies its body, not its fence, so its
			// language is not part of what it pastes
			all.WriteString(folded(b.src + " " + b.lang))
		}
		have := all.String()
		for _, w := range strings.Fields(folded(md)) {
			if !strings.Contains(have, " "+w+" ") {
				t.Errorf("%q: the word %q is in no block", firstLine(md), w)
			}
		}
	}
}

func TestALooseListIsOneBlock(t *testing.T) {
	blocks := copyableBlocks("intro\n\n- one\n\n- two\n\n- three\n\nend")
	var kinds []string
	for _, b := range blocks {
		kinds = append(kinds, b.kind.String())
	}
	if !reflect.DeepEqual(kinds, []string{"text", "list", "text"}) {
		t.Fatalf("kinds %v", kinds)
	}
	if got := blocks[1].src; !strings.Contains(got, "one") || !strings.Contains(got, "three") {
		t.Fatalf("the whole list should be one block, got %q", got)
	}
}

func TestATableCopiesAsATableOrAsCells(t *testing.T) {
	var table mdBlock
	for _, b := range copyableBlocks(richAnswer) {
		if b.kind == blkTable {
			table = b
		}
	}
	md, err := table.payload("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, "| City | People |") || !strings.Contains(md, "| Rasht | 1 |") {
		t.Fatalf("a table copies as a markdown table, got %q", md)
	}
	tsv, err := table.payload("tsv")
	if err != nil {
		t.Fatal(err)
	}
	if tsv != "City\tPeople\nTehran\t9\nRasht\t1" {
		t.Fatalf("as cells: %q", tsv)
	}
	// only a table has cells
	var code mdBlock
	for _, b := range copyableBlocks(richAnswer) {
		if b.kind == blkCode {
			code = b
		}
	}
	if _, err := code.payload("tsv"); err == nil {
		t.Error("a code block cannot be copied as cells")
	}
	if _, err := code.payload("sideways"); err == nil {
		t.Error("an unknown form should be refused")
	}
}

// Every drawn row of an answer must know which block it came from, or a
// block cannot be framed or labelled. The numbers only ever move forward
// through the answer.
func TestEveryRowKnowsItsBlock(t *testing.T) {
	m, _, _ := newTest(t, &fakeBackend{})
	m.thread = Thread{ID: "c", Messages: []Message{{ID: "a", Role: "assistant", Text: richAnswer}}}
	last := 0
	seen := map[int]bool{}
	code := map[int]bool{}
	for _, l := range m.layout(70) {
		switch l.kind {
		case lineAnswer:
			if strings.TrimSpace(stripANSI(l.text)) == "" {
				continue
			}
			if l.block == 0 {
				t.Errorf("a row belongs to no block: %q", stripANSI(l.text))
				continue
			}
		case lineCodeTop, lineCodeBody, lineCodeBottom:
			code[l.block] = true
		default:
			continue
		}
		if l.block < last {
			t.Errorf("the rows go back from block %d to %d", last, l.block)
		}
		last = l.block
		seen[l.block] = true
	}
	if len(code) != 1 {
		t.Errorf("the code box rows should all carry one number, got %v", code)
	}
	for _, b := range copyableBlocks(richAnswer) {
		if !seen[b.n] {
			t.Errorf("block %d (%s) has no row of its own", b.n, b.label())
		}
	}
}

// What is copied comes from the markdown, so a block pastes as itself: a
// table as a table, a list as a list, a quote as a quote.
func TestCopyingEveryKindOfBlock(t *testing.T) {
	m, _, copied := newTest(t, &fakeBackend{})
	m.thread = Thread{ID: "c", Messages: []Message{{ID: "a", Role: "assistant", Text: richAnswer}}}
	m.msgSel, m.focus = 0, paneChat
	for _, b := range copyableBlocks(richAnswer) {
		drive(m, m.copyBlock(b.n, ""))
		got := (*copied)[len(*copied)-1]
		if got != b.src {
			t.Errorf("block %d (%s) copied %q, want %q", b.n, b.label(), got, b.src)
		}
	}
	// the list keeps its bullets, the table its pipes, the quote its >
	all := strings.Join(*copied, "\n")
	for _, want := range []string{"- one", "| Tehran | 9 |", "> a quote", "# Title", "print(\"hi\")"} {
		if !strings.Contains(all, want) {
			t.Errorf("no block copied %q", want)
		}
	}
}

// A Persian block copies as the markdown it was written as, in the order it
// is written, not as the letters were drawn.
func TestCopyingAPersianBlock(t *testing.T) {
	const answer = "## سلام\n\nاین یک متن است.\n\n- یکی\n- دوتا\n\n```go\nx := 1\n```"
	m, _, copied := newTest(t, &fakeBackend{})
	m.thread = Thread{ID: "c", Messages: []Message{{ID: "a", Role: "assistant", Text: answer}}}
	m.msgSel, m.focus = 0, paneChat
	blocks := copyableBlocks(answer)
	if len(blocks) != 4 {
		t.Fatalf("%d blocks", len(blocks))
	}
	for _, b := range blocks {
		drive(m, m.copyBlock(b.n, ""))
		if got := (*copied)[len(*copied)-1]; got != b.src {
			t.Errorf("block %d copied %q, want %q", b.n, got, b.src)
		}
	}
	all := strings.Join(*copied, "\n")
	if !strings.Contains(all, "- یکی") || !strings.Contains(all, "## سلام") {
		t.Errorf("a Persian list and heading should copy as markdown: %q", all)
	}
	// and nothing shaped reaches the clipboard
	for _, c := range *copied {
		for _, r := range c {
			if (r >= 0xFB50 && r <= 0xFDFF) || (r >= 0xFE70 && r <= 0xFEFF) {
				t.Errorf("a shaped letter reached the clipboard: %q", c)
				break
			}
		}
	}
}
