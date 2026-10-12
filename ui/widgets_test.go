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
