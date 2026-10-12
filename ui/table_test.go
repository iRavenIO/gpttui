package ui

import (
	"strings"
	"testing"

	runewidth "github.com/mattn/go-runewidth"
	tk "gitlab.com/koushamad/tuikit/ui"
)

func tableLines(t *testing.T, md string, width int) []string {
	t.Helper()
	r := newRenderer(tk.Colors256, true)
	var out []string
	for _, l := range r.lines(md, width) {
		out = append(out, stripANSI(l))
	}
	return out
}

const sampleTable = "Intro\n\n| Name | Role | Score |\n|:-----|:----:|------:|\n| **Ada** | `eng` | 10 |\n| Bob | ops | 7 |\n\nAfter\n"

func TestTableIsDrawnAsABox(t *testing.T) {
	lines := tableLines(t, sampleTable, 60)
	text := strings.Join(lines, "\n")
	for _, want := range []string{"╭", "┬", "╮", "├", "┼", "┤", "╰", "┴", "╯", "│ Name", "│ Ada"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "**") || strings.Contains(text, "`") || strings.Contains(text, tableMarkPrefix) {
		t.Fatalf("markup left:\n%s", text)
	}
	width := -1
	for _, l := range lines {
		if strings.HasPrefix(l, "╭") || strings.HasPrefix(l, "│") || strings.HasPrefix(l, "├") || strings.HasPrefix(l, "╰") {
			if width < 0 {
				width = runewidth.StringWidth(l)
			}
			if runewidth.StringWidth(l) != width {
				t.Fatalf("ragged box: %q (%d vs %d)", l, runewidth.StringWidth(l), width)
			}
		}
	}
	if !strings.Contains(text, "Intro") || !strings.Contains(text, "After") {
		t.Fatal("the text around the table is kept")
	}
	if !strings.Contains(text, "│    10 │") {
		t.Fatalf("score is not right-aligned:\n%s", text)
	}
}

func TestTableHeaderIsBoldAndCellsStyled(t *testing.T) {
	r := newRenderer(tk.Colors256, true)
	raw := strings.Join(r.lines(sampleTable, 60), "\n")
	if !strings.Contains(raw, "\x1b[1mName") {
		t.Fatalf("header not bold: %q", raw)
	}
	if !strings.Contains(raw, "\x1b[1mAda") || !strings.Contains(raw, "48;5;236m") {
		t.Fatalf("inline styles lost: %q", raw)
	}
}

func TestTableFitsNarrowWidths(t *testing.T) {
	md := "| Column one | Column two | Column three |\n|---|---|---|\n| a long cell with many words in it | short | another fairly long cell here |\n"
	for _, w := range []int{20, 30, 40, 80} {
		for _, l := range tableLines(t, md, w) {
			if runewidth.StringWidth(l) > max(w, 10) {
				t.Fatalf("width %d: line %q is %d", w, l, runewidth.StringWidth(l))
			}
		}
	}
	// very narrow: still no overflow
	for _, l := range tableLines(t, md, 10) {
		if runewidth.StringWidth(l) > 10 {
			t.Fatalf("overflow: %q", l)
		}
	}
	wrapped := strings.Join(tableLines(t, md, 40), "\n")
	if !strings.Contains(wrapped, "words") || !strings.Contains(wrapped, "another") {
		t.Fatalf("wrapped text lost:\n%s", wrapped)
	}
}

func TestPartialTablesWhileStreaming(t *testing.T) {
	// header alone: plain text
	if got := strings.Join(tableLines(t, "| a | b |", 40), "\n"); strings.Contains(got, "╭") {
		t.Fatalf("a header alone is not a table:\n%s", got)
	}
	// header and delimiter: a box with no rows
	got := strings.Join(tableLines(t, "| a | b |\n|---|---|\n", 40), "\n")
	if !strings.Contains(got, "╭") || !strings.Contains(got, "╰") || !strings.Contains(got, "│ a") {
		t.Fatalf("empty table:\n%s", got)
	}
	// a short last row is padded
	got = strings.Join(tableLines(t, "| a | b |\n|---|---|\n| 1 | 2 |\n| 3 |", 40), "\n")
	if strings.Count(got, "│ 3") != 1 || strings.Contains(got, "GPTTUI") {
		t.Fatalf("partial row:\n%s", got)
	}
}

func TestTablesInCodeFencesAreLeftAlone(t *testing.T) {
	md := "```\n| a | b |\n|---|---|\n| 1 | 2 |\n```\n"
	out, tables := markTables(md)
	if len(tables) != 0 || out != md {
		t.Fatalf("a fenced table was taken: %q", out)
	}
}

func TestEscapedPipeAndCodePipeStayInTheCell(t *testing.T) {
	cells := splitRow("| a \\| b | `x | y` | c |")
	if len(cells) != 3 || cells[0] != "a | b" || cells[1] != "`x | y`" {
		t.Fatalf("%q", cells)
	}
}
