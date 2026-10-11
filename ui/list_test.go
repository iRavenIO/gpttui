package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"gitlab.com/koushamad/gpttui/listcache"
)

func (f *fakeBackend) listCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, "conversations") {
			n++
		}
	}
	return n
}

func ids(cs []Conversation) string {
	var out []string
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return strings.Join(out, " ")
}

// After an answer the list is changed in place: no list request.
func TestAnswerMovesTheChatUpWithoutAListCall(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(3)}
	m, _, _ := newTest(t, b)
	// an existing chat answered: it goes to the top, with the time now
	keys(m, "j", "j", "enter")
	b.sendConv = "c2"
	keys(m, "i")
	typeText(m, "more")
	keys(m, "enter")
	if ids(m.convs) != "c2 c0 c1" || time.Since(m.convs[0].Updated) > time.Minute || m.convs[0].Title != "Opened" { // the open chat's own title
		t.Fatalf("order %s", ids(m.convs))
	}
	if m.convs[m.visible()[m.listSel]].ID != "c2" {
		t.Fatal("the selection moved off the chat")
	}
	// a new chat whose title the stream brings goes in on top, named
	b.sendConv, b.title = "c-new", "Poems"
	keys(m, "esc", "n")
	keys(m, "i")
	typeText(m, "a poem")
	keys(m, "enter")
	if ids(m.convs) != "c-new c2 c0 c1" || m.convs[0].Title != "Poems" || m.thread.Title != "Poems" {
		t.Fatalf("new: %s %q", ids(m.convs), m.convs[0].Title)
	}
	if b.listCalls() != 1 || b.has("title") {
		t.Fatalf("calls %v", b.calls)
	}
	// pinned chats stay above
	m.convs[1].Pinned = true // c2
	b.sendConv, b.title = "c0", ""
	keys(m, "esc")
	m.thread = Thread{ID: "c0", Title: "Chat 0"}
	keys(m, "i")
	typeText(m, "again")
	keys(m, "enter")
	if ids(m.convs) != "c2 c0 c-new c1" {
		t.Fatalf("pinned: %s", ids(m.convs))
	}
}

// A new chat without a title shows "New chat" until its title arrives
// from that one conversation's fetch.
func TestTitleArrivesLater(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(1), titles: map[string]string{}}
	m, _, _ := newTest(t, b)
	keys(m, "n", "i")
	typeText(m, "hi")
	keys(m, "enter")
	if m.convs[0].ID != "c-new" || m.convs[0].Title != "" || !strings.Contains(m.View(), "New chat") {
		t.Fatalf("before: %s %q", ids(m.convs), m.convs[0].Title)
	}
	if !m.titleAsked["c-new"] {
		t.Fatal("no title fetch booked")
	}
	b.mu.Lock()
	b.titles["c-new"] = "Greeting"
	b.mu.Unlock()
	drive(m, func() tea.Msg { return titleCheckMsg{"c-new"} })
	if m.convs[0].Title != "Greeting" || m.thread.Title != "Greeting" || b.listCalls() != 1 || b.count("title c-new") != 1 {
		t.Fatalf("after: %q %v", m.convs[0].Title, b.calls)
	}
}

func (f *fakeBackend) count(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	return n
}

// At most one list request per Gap; wishes meanwhile are served together.
func TestListGateCoalesces(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(60)}
	m, _, _ := newTest(t, b)
	if b.listCalls() != 1 {
		t.Fatalf("start: %v", b.calls)
	}
	for range 3 {
		drive(m, m.requestList(true))
	}
	drive(m, m.requestList(false))
	keys(m, ":")
	typeText(m, "reload")
	keys(m, "enter")
	if b.listCalls() != 1 || !m.listSlot || !strings.Contains(m.status, "The list refreshes in 60 s") {
		t.Fatalf("within the gap: %v %q", b.calls, m.status)
	}
	later(m, 30*time.Second)
	slot(m) // a stale tick, or one too early, sends nothing
	if b.listCalls() != 1 {
		t.Fatal("early")
	}
	later(m, 31*time.Second)
	slot(m)
	if b.listCalls() != 2 || !b.has("conversations 0 28") || b.has("conversations 28 28") {
		t.Fatalf("one slot, the first page first: %v", b.calls)
	}
	later(m, 61*time.Second)
	slot(m)
	if b.listCalls() != 3 || !b.has("conversations 28 28") {
		t.Fatalf("then the next page: %v", b.calls)
	}
	later(m, 61*time.Second)
	slot(m)
	if b.listCalls() != 3 {
		t.Fatal("nothing left was wished")
	}
}

// The window shows the saved list at once and refreshes it with one
// request through the gate; every change is saved (0600).
func TestCacheAtStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conversations.json")
	saved := listcache.File{Fetched: time.Now().Add(-10 * time.Second), More: true, Items: []listcache.Item{
		{ID: "k1", Title: "Kept one", Updated: time.Now()}, {ID: "k2", Title: "Pinned", Pinned: true},
	}}
	if err := listcache.Save(path, saved); err != nil {
		t.Fatal(err)
	}
	b := &fakeBackend{convs: sampleConvs(2)}
	m, _, _ := newTestWith(t, b, Options{CachePath: path})
	// read 10 s ago: shown at once, refreshed when the gap is over
	if ids(m.convs) != "k2 k1" || !m.more || b.listCalls() != 0 || !m.listSlot {
		t.Fatalf("start: %s %v", ids(m.convs), b.calls)
	}
	later(m, 51*time.Second)
	slot(m)
	if b.listCalls() != 1 || ids(m.convs) != "c0 c1" {
		t.Fatalf("refresh: %s %v", ids(m.convs), b.calls)
	}
	f, err := listcache.Load(path)
	if err != nil || len(f.Items) != 2 || f.Items[0].ID != "c0" || f.More || f.Fetched.IsZero() {
		t.Fatalf("saved %+v %v", f, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	fetched := f.Fetched
	// an answer is saved too, without moving the fetch time
	keys(m, "n", "i")
	typeText(m, "hi")
	keys(m, "enter")
	f, _ = listcache.Load(path)
	if len(f.Items) != 3 || f.Items[0].ID != "c-new" || !f.Fetched.Equal(fetched) {
		t.Fatalf("after the answer %+v", f)
	}

	// an old cache: one request at once
	saved.Fetched = time.Now().Add(-2 * time.Minute)
	listcache.Save(path, saved)
	b2 := &fakeBackend{convs: sampleConvs(2)}
	m2, _, _ := newTestWith(t, b2, Options{CachePath: path})
	if b2.listCalls() != 1 || ids(m2.convs) != "c0 c1" {
		t.Fatalf("old cache: %s %v", ids(m2.convs), b2.calls)
	}
}
