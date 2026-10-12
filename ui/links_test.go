package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	tk "gitlab.com/koushamad/tuikit/ui"
)

func TestLinkify(t *testing.T) {
	md := "See [Go docs](https://go.dev/doc) and https://example.com/a?b=1, also <https://auto.link/x>.\n" +
		"![cat](https://example.com/cat.png) and [again](https://go.dev/doc) `https://in.code/x`\n" +
		"```\nhttps://in.fence/y\n```\n[bad](javascript:alert(1)) and [file](file:///etc/passwd)"
	out, links := linkify(md)
	var urls []string
	for _, l := range links {
		urls = append(urls, l.URL)
	}
	want := "https://go.dev/doc https://example.com/a?b=1 https://auto.link/x https://example.com/cat.png"
	if strings.Join(urls, " ") != want {
		t.Fatalf("links %v", urls)
	}
	if !links[3].Image || links[0].Image {
		t.Fatalf("image flags %+v", links)
	}
	plain := stripMarks(out)
	for _, s := range []string{"See Go docs and example.com/a?…, also auto.link/x.", "▣ cat and again `https://in.code/x`", "https://in.fence/y", "bad and file"} {
		if !strings.Contains(plain, s) {
			t.Errorf("missing %q in\n%s", s, plain)
		}
	}
	if strings.Contains(plain, "file:///") || strings.Contains(plain, "javascript:") {
		t.Errorf("a file address survived:\n%s", plain)
	}
}

func stripMarks(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case markOpen, markBit0, markBit1, markEnd, markClose:
			return -1
		}
		return r
	}, s)
}

func TestRenderedLinksHaveCells(t *testing.T) {
	r := newRenderer(tk.ColorsOff, true)
	res := r.render("Read [the Go documentation for effective programming](https://go.dev/doc/effective_go) now.", 24)
	if len(res.links) != 1 {
		t.Fatalf("links %v", res.links)
	}
	covered := ""
	n := 0
	for i, l := range res.lines {
		plain := stripANSI(l)
		if strings.ContainsAny(plain, string([]rune{markOpen, markClose, markBit0, markEnd})) {
			t.Fatalf("a mark is left in %q", plain)
		}
		for _, sp := range res.spans[i] {
			covered += strings.TrimSpace(string([]rune(plain)[sp.x0:sp.x1])) + " "
			n++
		}
	}
	if strings.TrimSpace(covered) != "the Go documentation for effective programming" || n < 2 {
		t.Fatalf("covered %q in %d spans\n%q", covered, n, res.lines)
	}
}

func TestClickingALinkOpensTheBrowser(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	sys.have["xdg-open"] = true
	m.thread = Thread{ID: "c0", Messages: []Message{
		{ID: "u", Role: "user", Text: "docs?"},
		{ID: "a", Role: "assistant", Text: "Read [the docs](https://go.dev/doc) first."},
	}}
	m.msgSel = 1
	m.View()
	var at *hit
	for i := range m.hits {
		if m.hits[i].kind == hitLink {
			at = &m.hits[i]
		}
	}
	if at == nil {
		t.Fatal("no link region")
	}
	drive(m, m.mouse(tea.MouseMsg{X: at.x + 1, Y: at.y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}))
	sys.mu.Lock()
	defer sys.mu.Unlock()
	if len(sys.started) != 1 || sys.started[0][len(sys.started[0])-1] != "https://go.dev/doc" {
		t.Fatalf("started %v status %q", sys.started, m.status)
	}
}

func TestLinkCommand(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1)}
	m, sys, _ := newTest(t, b)
	sys.have["xdg-open"] = true
	m.thread = Thread{ID: "c0", Messages: []Message{
		{ID: "a", Role: "assistant", Text: "One https://a.example/x and two https://b.example/y and ![p](https://c.example/p.png)."},
	}}
	m.msgSel = 0
	keys(m, "O")
	if m.popup != popCmdline || m.cmd.Text != "link " || len(m.cmd.Menu) != 2 {
		t.Fatalf("popup %v %q menu %v", m.popup, m.cmd.Text, m.cmd.Menu)
	}
	typeText(m, "2")
	keys(m, "enter")
	sys.mu.Lock()
	defer sys.mu.Unlock()
	if len(sys.started) != 1 || sys.started[0][len(sys.started[0])-1] != "https://b.example/y" {
		t.Fatalf("started %v", sys.started)
	}
}
