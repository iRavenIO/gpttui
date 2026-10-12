package ui

import (
	"strings"
	"testing"

	tk "gitlab.com/koushamad/tuikit/ui"
)

var testSources = map[string]Source{
	"turn1search0": {URL: "https://www.nytimes.com/a", Domain: "nytimes.com"},
	"turn1search3": {URL: "https://bbc.co.uk/b", Domain: "bbc.co.uk"},
	"turn1search4": {URL: "https://bbc.co.uk/b", Domain: "bbc.co.uk"}, // the same page twice
}

func TestCiteBecomesChips(t *testing.T) {
	got := renderWidgets(`Rain is likely.<Cite refs={["turn1search0","turn1search3","turn1search4","turn1search9"]}/> Bring a coat.`, testSources, false)
	want := "Rain is likely. [↗ nytimes.com](https://www.nytimes.com/a) [↗ bbc.co.uk](https://bbc.co.uk/b) Bring a coat."
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	if got := renderWidgets(`Rain.<Cite refs={["turn1search0"]}/>`, nil, false); got != "Rain." {
		t.Fatalf("unresolved: %q", got)
	}
	if got := renderWidgets(`Rain.<Cite refs={["turn1search0"]}/>`, testSources, true); got != "Rain." {
		t.Fatalf("speech: %q", got)
	}
}

func TestEntityIsItsName(t *testing.T) {
	got := renderWidgets(`Try <Entity value="FotMob" category="mobile_app" disambig="Football live scores app"/> first.`, nil, false)
	if got != "Try FotMob first." {
		t.Fatalf("%q", got)
	}
	if got := renderWidgets(`Try <Entity value="FotMob" category="x" disambig="y"/>.`, nil, true); got != "Try FotMob." {
		t.Fatalf("speech %q", got)
	}
}

const cardText = `Apps:

<box gap={4}>
<row align=start gap={3}>
<AsyncImage query="FotMob app" aspectRatio="3:4" maxWidth="112px"/>
<box flex="1" gap={1}>
<Entity value="FotMob" category="mobile_app" disambig="Scores app"/>
<text color="secondary" size="xs">Best for fans</text>
<text color="secondary" size="sm">Free, with ads.</text>
</box>
</row>
<divider color="subtle"/>
<row align=start gap={3}>
<AsyncImage query="Sofascore app" aspectRatio="3:4" maxWidth="112px"/>
<box flex="1" gap={1}>
<Entity value="Sofascore" category="mobile_app" disambig="Analytics"/>
<text color="secondary" size="xs">Best for stats</text>
</box>
</row>
</box>

Done.`

func TestLayoutBecomesMarkdown(t *testing.T) {
	got := renderWidgets(cardText, nil, false)
	for _, bad := range []string{"<box", "<row", "<text", "<AsyncImage", "<Entity", "<divider", "</"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q is left:\n%s", bad, got)
		}
	}
	for _, s := range []string{"FotMob", "*Best for fans*", "*Free, with ads.*", "Sofascore", "---", "Apps:", "Done."} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is missing:\n%s", s, got)
		}
	}
	// the card is not drawn as markdown source: three blank lines never survive
	if strings.Contains(got, "\n\n\n") {
		t.Errorf("blank lines pile up:\n%q", got)
	}
}

func TestBorderedBoxIsAQuotedCard(t *testing.T) {
	got := renderWidgets(`<box border radius="xl" padding={4} gap={3}><text>Title</text><box background="x"><text>Inside</text></box></box>`, nil, false)
	if !strings.Contains(got, "> Title") || !strings.Contains(got, "> Inside") || strings.Contains(got, "> > ") {
		t.Fatalf("%q", got)
	}
}

func TestRowOfShortColumnsSitsOnOneLine(t *testing.T) {
	got := renderWidgets(`<row><text>Wins</text><text>12</text><text>Losses</text></row>`, nil, false)
	if strings.TrimSpace(got) != "Wins  │  12  │  Losses" {
		t.Fatalf("%q", got)
	}
}

func TestWidgetsLeaveCodeAndUnknownTagsAlone(t *testing.T) {
	in := "Use `<box>` and:\n\n```html\n<box gap={1}><Cite refs={[\"x\"]}/></box>\n```\n\nand <b>bold</b> and x < y."
	if got := renderWidgets(in, nil, false); got != in {
		t.Fatalf("%q", got)
	}
}

func TestUnclosedAndStrayTagsDoNotLoseText(t *testing.T) {
	got := renderWidgets(`<box><text>One</text></row> stray <text>Two`, nil, false)
	if !strings.Contains(got, "One") || !strings.Contains(got, "Two") || strings.Contains(got, "<") {
		t.Fatalf("%q", got)
	}
}

// What the chat shows for a real-shaped answer: sources resolve after the
// stream, and the pages are links one can click.
func TestAnswerWithSourcesShowsChipsAndLinks(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, _, _ := newTest(t, b)
	m.thread = Thread{ID: "c0", Messages: []Message{
		{ID: "u", Role: "user", Text: "weather?"},
		{ID: "a", Role: "assistant", Text: `Rain is likely.<Cite refs={["turn1search0"]}/> <Entity value="Umbrella" category="x" disambig="y"/> helps.`},
	}}
	m.msgSel = 1
	view := m.View()
	if strings.Contains(view, "Cite") || strings.Contains(view, "Entity") || strings.Contains(view, "↗") {
		t.Fatalf("before the sources are here:\n%s", view)
	}
	m.setSources(testSources)
	view = m.View()
	if !strings.Contains(view, "↗ nytimes.com") || !strings.Contains(view, "Umbrella") {
		t.Fatalf("after:\n%s", view)
	}
	if links := m.linksOf(1); len(links) != 1 || links[0].URL != "https://www.nytimes.com/a" {
		t.Fatalf("links %v", links)
	}
}

func TestSourcesAreFetchedWhenAnAnswerIsComplete(t *testing.T) {
	sb := &srcBackend{fakeBackend: &fakeBackend{convs: sampleConvs(1)}, src: testSources}
	m, _, _ := newTest(t, sb)
	m.thread = Thread{ID: "c0", Messages: []Message{
		{ID: "a", Role: "assistant", Text: `Rain.<Cite refs={["turn1search0"]}/>`},
	}}
	m.wantSrc = true
	drive(m, m.fetchSources())
	if !strings.Contains(m.View(), "↗ nytimes.com") || sb.calls != 1 {
		t.Fatalf("calls %d\n%s", sb.calls, m.View())
	}
	// nothing more to resolve: no second request
	m.wantSrc = true
	if m.fetchSources() != nil {
		t.Fatal("asked again with every ref known")
	}
}

type srcBackend struct {
	*fakeBackend
	src   map[string]Source
	calls int
}

func (b *srcBackend) Sources(id string) (map[string]Source, error) {
	b.calls++
	return b.src, nil
}

var _ = tk.ColorsOff

// The model indents what is inside a tag; that must not become code, and an
// entity inside bold text must not break the bold.
func TestIndentedLayoutIsNotCode(t *testing.T) {
	in := "<box gap={4}>\n  <row align=start gap={3}>\n    <AsyncImage query=\"x\" aspectRatio=\"3:4\"/>\n    <box flex=\"1\" gap={1}>\n      **1. <Entity value=\"FotMob\" category=\"mobile_app\" disambig=\"d\"/>**\n\n      <text color=\"secondary\" size=\"xs\">fotmob.com</text>\n\n      Best for fans. Free, with ads.\n\n      **Verdict:** Good.\n    </box>\n  </row>\n</box>"
	got := renderWidgets(in, nil, false)
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, "  ") {
			t.Fatalf("an indented line would be code: %q in\n%s", l, got)
		}
	}
	for _, s := range []string{"**1. FotMob**", "*fotmob.com*", "Best for fans. Free, with ads.", "**Verdict:** Good."} {
		if !strings.Contains(got, s) {
			t.Errorf("%q missing in\n%s", s, got)
		}
	}
}

func TestHalfWrittenTagIsHidden(t *testing.T) {
	for in, want := range map[string]string{
		`Rain is likely.<Cite refs={["tu`: "Rain is likely.",
		`Rain.<Ci`:                        "Rain.",
		`Rain. <`:                         "Rain.", // a lone < could be a tag
		`<box><text>Hi</text></bo`:        "Hi",
		`if x <y then`:                    `if x <y then`,
		`a < b and <b>bold</b> text <p`:   `a < b and <b>bold</b> text <p`, // not a widget tag
	} {
		if got := strings.TrimSpace(renderWidgets(in, nil, false)); got != strings.TrimSpace(want) {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestLessThanInProseStays(t *testing.T) {
	for _, in := range []string{"if a < b then", "x <  y", "price < 5"} {
		if got := renderWidgets(in, nil, false); got != in {
			t.Errorf("%q -> %q", in, got)
		}
	}
}

const genUI = `Here is a demo.

<box gap={4}>
  <box border radius="xl" padding={3} gap={2}>
    <title size="md">Visits by channel</title>
    <text color="secondary" size="sm">Last 30 days</text>
    <Chart content={{"chartType":"bar","meta":{"title":"Users per channel","description":"Last month"},"xKey":"channel","series":[{"dataKey":"users","label":"Users","valueFormat":"integer"}],"yAxisMin":0,"data":[{"channel":"Google","users":4200},{"channel":"Direct","users":3100},{"channel":"Social","users":2100},{"channel":"Mail","users":0}]}} />
    <text color="secondary" size="xs">Source: demo</text>
  </box>
  <box border radius="xl" padding={3} gap={2}>
    <title size="md">Traffic share</title>
    <Chart content={{"chartType":"pie","meta":{"title":"Share","description":"d"},"nameKey":"channel","valueKey":"visits","data":[{"channel":"Organic","visits":600},{"channel":"Direct","visits":300},{"channel":"Social","visits":100}]}} />
  </box>
</box>

<box border radius="xl" padding={3} gap={2}>
  <title size="md">Flow</title>
  <CodeBlock language="mermaid" editable>
    flowchart TD
        A["Start"] --> B["Do <br/> it"]
        B --> C["End"]
  </CodeBlock>
</box>

<box border radius="xl" padding={3} gap={3}>
  <title size="lg">Options</title>
  <grid columns={2} gap={2}>
    <grid-item >
      <box border radius="lg" padding={3} gap={1}>
        <icon name="activity" size="xl" />
        Live data
        <text color="secondary" size="sm">Updated each minute</text>
      </box>
    </grid-item>
    <grid-item >
      <box border radius="lg" padding={3} gap={1}>
        <icon name="map" size="xl" />
        Maps
      </box>
    </grid-item>
  </grid>
</box>

<box border radius="xl" padding={4} gap={4}>
  <text weight="medium">Pick a kind</text>
  <radio-group value={kind} onChange={setKind} direction="col">
    <radio value="football">Football analysis</radio>
    <radio value="kpi">KPI dashboard</radio>
  </radio-group>
  <button block onClick={() => GenUI.issueNewTurn("Make it. Kind: "+({"football":"Football","kpi":"KPI"}[kind])+"; go > now")}>Create it</button>
</box>

Done.`

func TestGenerativeUIBecomesReadableMarkdown(t *testing.T) {
	got := renderWidgets(genUI, nil, false)
	for _, bad := range []string{"<box", "<title", "<Chart", "<CodeBlock", "<grid", "<icon", "<radio", "<button", "onClick", "GenUI", "</"} {
		if strings.Contains(got, bad) {
			t.Errorf("%q is left in:\n%s", bad, got)
		}
	}
	for _, s := range []string{
		"### Visits by channel", "**Users per channel**", "*Last month*",
		"| Channel |  | Users |", "| Google |", "4,200", "| Mail |",
		"Organic", "60%", "30%", "10%",
		"```mermaid", `A["Start"] --> B["Do <br/> it"]`, "## Options", "Live data", "Maps",
		"**Pick a kind**", "○ Football analysis  ", "○ KPI dashboard", "`[ Create it ]`", "Done.",
	} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is missing in:\n%s", s, got)
		}
	}
	// the code block is not indented as markdown would read it as a quote of code
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, "    ") && !strings.HasPrefix(strings.TrimSpace(l), "A[") && !strings.HasPrefix(strings.TrimSpace(l), "B ") && !strings.HasPrefix(strings.TrimSpace(l), "B[") && !strings.HasPrefix(strings.TrimSpace(l), "C") {
			t.Errorf("indented line outside code: %q", l)
		}
	}
	// the cards that hold a table or code are not quoted, so those are drawn as they are
	if strings.Contains(got, "> |") || strings.Contains(got, "> ```") {
		t.Errorf("a table or code sits in a quote:\n%s", got)
	}
}

func TestChartBars(t *testing.T) {
	md := chartMarkdown(`{"chartType":"bar","xKey":"k","series":[{"dataKey":"v","label":"V"}],"data":[{"k":"a","v":10},{"k":"b","v":5},{"k":"c","v":0}]}`)
	var bars []string
	for _, l := range strings.Split(md, "\n") {
		if strings.HasPrefix(l, "| a ") || strings.HasPrefix(l, "| b ") || strings.HasPrefix(l, "| c ") {
			cells := strings.Split(l, "|")
			bars = append(bars, strings.TrimSpace(cells[2]))
		}
	}
	if len(bars) != 3 || []rune(bars[0])[0] != '█' || len([]rune(bars[0])) != chartBar || len([]rune(bars[1])) != chartBar/2 || bars[2] != "" {
		t.Fatalf("bars %q in\n%s", bars, md)
	}
	if got := chartMarkdown(`{"chartType":"bar","xKey":"k","data":[{"k":"a","x":1,"y":2}]}`); !strings.Contains(got, "| K | X | Y |") {
		t.Fatalf("two series are columns:\n%s", got)
	}
	if chartMarkdown(`not json`) != "" || chartMarkdown(`{"data":[]}`) != "" {
		t.Fatal("a chart that cannot be read must give nothing")
	}
}

func TestFormatNumber(t *testing.T) {
	for in, want := range map[float64]string{4200: "4,200", 0: "0", 1234567.5: "1,234,567.5", -9876: "-9,876", 12.345: "12.35", 999: "999"} {
		if got := formatNumber(in); got != want {
			t.Errorf("%v -> %q, want %q", in, got, want)
		}
	}
}

func TestScannerHandlesCodeInAttributes(t *testing.T) {
	// a > inside {code} and quotes does not end the tag; text after it stays
	got := renderWidgets(`<button onClick={() => f("a > b", {x: 1})}>Go</button> after`, nil, false)
	if strings.TrimSpace(got) != "`[ Go ]`\n\n after" {
		t.Fatalf("%q", got)
	}
	// half a tag with code in it is hidden while it streams
	for _, in := range []string{`Text <button onClick={() =>`, `Text <button onClick={() => f("a`, `Text <Chart content={{"chartType":"b`} {
		if got := strings.TrimSpace(renderWidgets(in, nil, false)); got != "Text" {
			t.Errorf("%q -> %q", in, got)
		}
	}
}

func TestNumberedCodeBlocksIncludeWidgetCode(t *testing.T) {
	m, _, copied := newTest(t, &fakeBackend{})
	m.thread = Thread{ID: "c", Messages: []Message{{ID: "a", Role: "assistant", Text: "Use:\n\n```go\nfmt.Println(1)\n```\n\n<CodeBlock language=\"mermaid\">\nflowchart TD\n  A --> B\n</CodeBlock>"}}}
	m.msgSel, m.focus = 0, paneChat
	keys(m, "2", "y")
	if len(*copied) != 1 || !strings.Contains((*copied)[0], "A --> B") {
		t.Fatalf("copied %q", *copied)
	}
}
