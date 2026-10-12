package ui

import (
	"bytes"
	"errors"
	"strings"
	"sync"
	"testing"
)

// webBackend answers previews and web pictures from tables.
type webBackend struct {
	*fakeBackend
	mu       sync.Mutex
	previews map[string]WebPreview
	pics     map[string][]byte
	asked    []string
	failFor  map[string]bool
}

func (b *webBackend) Preview(addr string) (WebPreview, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, addr)
	if b.failFor[addr] {
		return WebPreview{}, errors.New("down")
	}
	return b.previews[addr], nil
}

func (b *webBackend) Image(id string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, id)
	return b.pics[id], nil
}

func (b *webBackend) count(prefix string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, a := range b.asked {
		if strings.HasPrefix(a, prefix) {
			n++
		}
	}
	return n
}

func newWebWin(t *testing.T, opts Options, text string) (*window, *webBackend, *bytes.Buffer) {
	t.Helper()
	b := &webBackend{
		fakeBackend: &fakeBackend{},
		previews: map[string]WebPreview{
			"https://go.dev/doc": {Site: "go.dev", Title: "Documentation - The Go Programming Language", Desc: "The Go programming language is an open source project to make programmers more productive.", Image: "https://go.dev/og.png"},
			"https://b.example/": {Site: "b.example", Title: "Second site"},
		},
		pics:    map[string][]byte{"url:https://go.dev/og.png": testPNG(200, 100), "url:https://c.example/p.png": testPNG(100, 100)},
		failFor: map[string]bool{},
	}
	opts.ImageDir = t.TempDir()
	m, sys, _ := newTestWith(t, b, opts)
	out := &bytes.Buffer{}
	m.pics = &pictures{proto: protoKitty, cellW: 10, cellH: 20, out: out}
	m.thread = Thread{ID: "c", Messages: []Message{
		{Role: "user", Text: "docs?"},
		{ID: "a", Role: "assistant", Text: text},
	}}
	m.msgSel, m.focus = 1, paneChat
	sys.have[viewer()] = true
	return m, b, out
}

func settleWeb(m *window) {
	for i := 0; i < 8; i++ {
		m.View()
		drive(m, m.wantPreviews())
		drive(m, m.wantImages())
	}
	m.View()
}

func TestLinkGetsACardAndItsPicture(t *testing.T) {
	m, b, out := newWebWin(t, Options{}, "Start with [the docs](https://go.dev/doc) and see https://b.example/ too.")
	settleWeb(m)
	view := m.View()
	for _, s := range []string{"go.dev", "Documentation - The Go Programming", "Second site"} {
		if !strings.Contains(view, s) {
			t.Errorf("no %q in the view:\n%s", s, view)
		}
	}
	if b.count("https://go.dev/doc") != 1 || b.count("https://b.example/") != 1 {
		t.Fatalf("asked %v", b.asked)
	}
	if b.count("url:https://go.dev/og.png") != 1 || !strings.Contains(out.String(), "a=t,f=100") {
		t.Fatalf("the card's picture was not fetched and drawn: %v", b.asked)
	}
	// a second look asks nothing again
	n := len(b.asked)
	settleWeb(m)
	if len(b.asked) != n {
		t.Fatalf("asked again: %v", b.asked[n:])
	}
	// the card is a click target for its link
	found := false
	for _, h := range m.hits {
		if h.kind == hitLink && h.act == 0 && h.w >= 24 {
			found = true
		}
	}
	if !found {
		t.Fatal("the card cannot be clicked")
	}
}

func TestWebPictureIsDrawn(t *testing.T) {
	m, b, out := newWebWin(t, Options{}, "Look: ![a cat](https://c.example/p.png)")
	settleWeb(m)
	if b.count("url:https://c.example/p.png") != 1 || !strings.Contains(out.String(), "a=t,f=100") {
		t.Fatalf("asked %v", b.asked)
	}
	if len(m.picList(1)) != 1 {
		t.Fatalf("pictures %v", m.picList(1))
	}
}

func TestPreviewsOffFetchesNothing(t *testing.T) {
	m, b, _ := newWebWin(t, Options{Previews: "off"}, "Docs https://go.dev/doc and ![x](https://c.example/p.png)")
	settleWeb(m)
	if len(b.asked) != 0 || strings.Contains(m.View(), "Documentation") {
		t.Fatalf("asked %v", b.asked)
	}
	if len(m.picList(1)) != 0 {
		t.Fatal("a web picture is listed")
	}
}

func TestNoCardWhileTheAnswerIsWritten(t *testing.T) {
	m, b, _ := newWebWin(t, Options{}, "Docs https://go.dev/doc")
	m.busy = pageStreaming
	settleWeb(m)
	if len(b.asked) != 0 {
		t.Fatalf("asked while streaming: %v", b.asked)
	}
	m.busy = pageIdle
	settleWeb(m)
	if b.count("https://go.dev/doc") != 1 {
		t.Fatalf("asked %v", b.asked)
	}
}

func TestFailedPreviewShowsNothingAndStopsAsking(t *testing.T) {
	m, b, _ := newWebWin(t, Options{}, "Docs https://go.dev/doc")
	b.failFor["https://go.dev/doc"] = true
	settleWeb(m)
	if strings.Contains(m.View(), "Documentation") {
		t.Fatal("a card without a preview")
	}
	if got := b.count("https://go.dev/doc"); got != 1 {
		t.Fatalf("asked %d times at once", got)
	}
	// after the wait it tries once more, then gives up
	for i := 0; i < 3; i++ {
		m.prev["https://go.dev/doc"].retryAt = m.now().Add(-1)
		settleWeb(m)
	}
	if got := b.count("https://go.dev/doc"); got != cardTries {
		t.Fatalf("asked %d times, want %d", got, cardTries)
	}
}

func TestOnlyThreeCards(t *testing.T) {
	m, b, _ := newWebWin(t, Options{}, "https://one.example/a https://two.example/b https://three.example/c https://four.example/d")
	settleWeb(m)
	if len(b.asked) != maxCards {
		t.Fatalf("asked %v", b.asked)
	}
}
