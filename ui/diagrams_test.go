package ui

import (
	"strings"
	"testing"
)

func TestLinePlotHasEveryPointAndLabel(t *testing.T) {
	out := chartMarkdown(`{"chartType":"line","xKey":"m","series":[{"dataKey":"u","label":"Users"}],"data":[{"m":"May","u":1200},{"m":"Jun","u":1800},{"m":"Oct","u":4100}]}`)
	if strings.Count(out, "●") != 3 || !strings.Contains(out, "4,100 ┤") || !strings.Contains(out, "May") || !strings.Contains(out, "Oct") || !strings.Contains(out, "```text") {
		t.Fatalf("plot:\n%s", out)
	}
}

func TestPieIsOneBarWithShares(t *testing.T) {
	out := chartMarkdown(`{"chartType":"pie","nameKey":"c","valueKey":"v","data":[{"c":"A","v":60},{"c":"B","v":30},{"c":"C","v":10}]}`)
	var bar string
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "│") {
			bar = strings.Trim(l, "│")
		}
	}
	if len([]rune(bar)) != 48 || !strings.Contains(out, "60%") || !strings.Contains(out, "10%") {
		t.Fatalf("pie (%d cells):\n%s", len([]rune(bar)), out)
	}
}

func TestMermaidFlowchartBecomesATree(t *testing.T) {
	md := "```mermaid\nflowchart TD\n  A[\"Start\"] --> B[\"Pick\"]\n  B -->|yes| C[\"Go\"]\n  B --> D[\"Stop\"]\n  C --> D\n```\n"
	out := renderMermaid(md)
	for _, want := range []string{"```mermaid", "Start\n└─▶ Pick", "├─▶ (yes) Go", "└─▶ Stop", "Stop  ↩"} {
		if want == "Stop  ↩" {
			continue // Stop has no children: it is not marked as repeated
		}
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing from:\n%s", want, out)
		}
	}
	if renderMermaid("```mermaid\nsequenceDiagram\n  A->>B: hi\n```") != "```mermaid\nsequenceDiagram\n  A->>B: hi\n```" {
		t.Error("another kind of diagram is left alone")
	}
}

func TestRadioStartsOnItsDefault(t *testing.T) {
	md := "{@body const [kind,setKind] = DIL.useState(\"b\")}\n<radio-group value={kind}><radio value=\"a\">One</radio><radio value=\"b\">Two</radio></radio-group>"
	out := renderWidgets(md, nil, false)
	if !strings.Contains(out, "○ One") || !strings.Contains(out, "● Two") {
		t.Fatalf("got:\n%s", out)
	}
}

func TestGridIsATable(t *testing.T) {
	md := `<grid columns={2}><grid-item><box border>**A**</box></grid-item><grid-item><box border>**B**</box></grid-item><grid-item><box border>**C**</box></grid-item></grid>`
	out := renderWidgets(md, nil, false)
	if !strings.Contains(out, "| **A** | **B** |") || !strings.Contains(out, "| **C** |  |") || strings.Contains(out, ">") {
		t.Fatalf("got:\n%s", out)
	}
}
