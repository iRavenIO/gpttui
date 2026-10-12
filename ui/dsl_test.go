package ui

import (
	"strings"
	"testing"
)

func TestBadgeCheckboxAndTemplateCard(t *testing.T) {
	md := "Intro\n\n<badge color=\"success\">PASS</badge>\n\n" +
		"{@body const road = [\n{phase:\"one\",title:\"Safe\",items:[\"a\",\"b\"]}\n]}\n" +
		"{@body const [done,setDone] = DIL.useState([])}\n\n" +
		"> ## Roadmap  │  *{done.length} of {road.length}*\n>\n> {#each road as p}\n>\n> <badge>{p.phase}</badge>\n>\n" +
		"> <checkbox key={x} checked={done.includes(x)}>{x}</checkbox>\n>\n> {/each}\n\nEnd\n"
	out := Readable(md, nil)
	for _, bad := range []string{"{@", "{#", "{/", "<badge", "<checkbox", "{done"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q is left in:\n%s", bad, out)
		}
	}
	for _, want := range []string{"`PASS`", "- one — Safe", "  - a", "  - b", "Intro", "End"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing from:\n%s", want, out)
		}
	}
}

func TestWritingBlockIsADocument(t *testing.T) {
	md := "Before\n\n<WritingBlock id=\"1\" variant=\"document\"># Title\n\n```bash\nls\n```\n\ntext</WritingBlock>\n\nAfter"
	out := Readable(md, nil)
	if strings.Contains(out, "WritingBlock") || !strings.Contains(out, "# Title") || !strings.Contains(out, "```bash\nls\n```") || !strings.Contains(out, "After") {
		t.Fatalf("got:\n%s", out)
	}
}
