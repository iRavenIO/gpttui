package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/gpttui/listcache"
)

func (f *fakeBackend) Rename(id, title string) error {
	f.log("rename " + id + " " + title)
	return nil
}

func (f *fakeBackend) Delete(id string) error {
	f.log("delete " + id)
	return nil
}

// Pins have no limit, go to the top, and are still there next time.
func TestPinsUnlimitedAndKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pins.json")
	b := &fakeBackend{convs: sampleConvs(8)}
	m, _, _ := newTestWith(t, b, Options{PinPath: path})
	m.focus = paneList
	// pin the last six, one by one
	for i := 7; i >= 2; i-- {
		m.listSel = 0
		for j, idx := range m.visible() {
			if m.convs[idx].ID == fmt.Sprintf("c%d", i) {
				m.listSel = j
			}
		}
		keys(m, "p")
	}
	pinned := 0
	for _, c := range m.convs {
		if m.isPinned(c) {
			pinned++
		}
	}
	if pinned != 6 || m.isPinned(m.convs[6]) || m.isPinned(m.convs[7]) {
		t.Fatalf("pinned %d, order %s", pinned, ids(m.convs))
	}
	if got := listcache.LoadPins(path); len(got) != 6 {
		t.Fatalf("saved %v", got)
	}
	m2, _, _ := newTestWith(t, &fakeBackend{convs: sampleConvs(8)}, Options{PinPath: path})
	if !m2.pins["c7"] || m2.pins["c0"] {
		t.Fatalf("not loaded: %v", m2.pins)
	}
	// p again unpins
	m.listSel = 0
	id := m.convs[m.visible()[0]].ID
	keys(m, "p")
	if m.pins[id] {
		t.Fatal("still pinned")
	}
}

// A chat pinned in ChatGPT is unpinned there, not here.
func TestPinOfChatGPTPinIsRefused(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(2)}
	b.convs[0].Pinned = true
	m, _, _ := newTest(t, b)
	m.focus = paneList
	m.listSel = 0
	keys(m, "p")
	if m.pins["c0"] || !strings.Contains(m.status, "pinned in ChatGPT") {
		t.Fatalf("status %q pins %v", m.status, m.pins)
	}
}

func TestRenameFromTheKey(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(3)}
	m, _, _ := newTest(t, b)
	m.focus = paneList
	m.listSel = 1
	keys(m, "e")
	if m.popup != popCmdline || m.cmd.Text != "rename Chat 1" {
		t.Fatalf("popup %v text %q", m.popup, m.cmd.Text)
	}
	typeText(m, " renamed")
	keys(m, "enter")
	if !b.has("rename c1 Chat 1 renamed") {
		t.Fatalf("calls %v", b.calls)
	}
	if m.convs[1].Title != "Chat 1 renamed" {
		t.Fatalf("title %q", m.convs[1].Title)
	}
}

// The command line without the key renames the selected chat.
func TestRenameCommand(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(3)}
	m, _, _ := newTest(t, b)
	m.focus = paneList
	m.listSel = 2
	keys(m, ":")
	typeText(m, "rename Taxes 2026")
	keys(m, "enter")
	if !b.has("rename c2 Taxes 2026") || m.convs[2].Title != "Taxes 2026" {
		t.Fatalf("calls %v title %q", b.calls, m.convs[2].Title)
	}
}

func TestDeleteAsksFirst(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(3)}
	m, _, _ := newTest(t, b)
	m.focus = paneList
	m.listSel = 1
	keys(m, "D")
	if m.ask == nil || !strings.Contains(m.ask.text, "Chat 1") {
		t.Fatalf("no question: %+v", m.ask)
	}
	keys(m, "n")
	if b.has("delete c1") || len(m.convs) != 3 {
		t.Fatalf("deleted without a yes: %v", b.calls)
	}
	keys(m, "D", "y")
	if !b.has("delete c1") || ids(m.convs) != "c0 c2" {
		t.Fatalf("calls %v order %s", b.calls, ids(m.convs))
	}
}

// The first page replaces the cache's top, and a chat deleted in ChatGPT
// does not come back from the saved list.
func TestMergeDropsDeletedChats(t *testing.T) {
	b := &fakeBackend{convs: sampleConvs(3)}
	m, _, _ := newTest(t, b)
	now := time.Now()
	m.convs = []Conversation{
		{ID: "gone", Title: "Deleted", Updated: now.Add(-time.Hour)},
		{ID: "a", Title: "A", Updated: now.Add(-2 * time.Hour)},
		{ID: "old", Title: "Old", Updated: now.Add(-100 * time.Hour)},
	}
	page := make([]Conversation, 0, pageSize)
	page = append(page, Conversation{ID: "new", Updated: now})
	page = append(page, Conversation{ID: "a", Title: "A", Updated: now.Add(-2 * time.Hour)})
	for i := len(page); i < pageSize; i++ {
		page = append(page, Conversation{ID: fmt.Sprintf("p%d", i), Updated: now.Add(-time.Duration(3+i) * time.Hour)})
	}
	m.merge(0, page)
	got := ids(m.convs)
	if strings.Contains(got, "gone") || !strings.HasSuffix(got, "old") {
		t.Fatalf("order %s", got)
	}
}
