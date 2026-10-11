package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/gpttui/engine"
	"gitlab.com/koushamad/gpttui/listcache"
)

type fakeLister struct {
	calls int
	err   error
	page  []engine.Conversation
}

func (f *fakeLister) Conversations(offset, limit int) ([]engine.Conversation, error) {
	f.calls++
	return f.page, f.err
}

func TestCLIListUsesTheCache(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conversations.json")
	now := time.Now()
	fl := &fakeLister{page: []engine.Conversation{{ID: "n1", Title: "New"}, {ID: "old", Title: "Old", Archived: true}}}
	starts := 0
	fetch := func(use func(lister) error) error { starts++; return use(fl) }

	// no cache: one request, saved
	got, err := cliList(path, now, fetch)
	if err != nil || len(got) != 2 || fl.calls != 1 {
		t.Fatalf("first: %v %d", err, fl.calls)
	}
	f, err := listcache.Load(path)
	if err != nil || len(f.Items) != 1 || f.Items[0].ID != "n1" || !f.Fetched.Equal(now) {
		t.Fatalf("saved %+v %v", f, err)
	}
	// younger than a minute: printed from the cache, the browser not started
	got, err = cliList(path, now.Add(59*time.Second), fetch)
	if err != nil || len(got) != 1 || got[0].Title != "New" || fl.calls != 1 || starts != 1 {
		t.Fatalf("fresh: %v %d", err, fl.calls)
	}
	// older: one request again
	fl.page = []engine.Conversation{{ID: "n2", Title: "Newer"}}
	got, err = cliList(path, now.Add(61*time.Second), fetch)
	if err != nil || len(got) != 1 || got[0].ID != "n2" || fl.calls != 2 {
		t.Fatalf("stale: %v %d", err, fl.calls)
	}
	// a 429: the saved list, no error
	fl.err = engine.ErrRateLimited
	got, err = cliList(path, now.Add(3*time.Minute), fetch)
	if err != nil || len(got) != 1 || got[0].ID != "n2" || fl.calls != 3 {
		t.Fatalf("429: %v %v", got, err)
	}
	// a 429 with nothing saved, or another error: the error
	if _, err := cliList(filepath.Join(t.TempDir(), "none.json"), now, fetch); !errors.Is(err, engine.ErrRateLimited) {
		t.Fatalf("429 without a cache: %v", err)
	}
	fl.err = errors.New("the browser engine stopped")
	if _, err := cliList(path, now.Add(5*time.Minute), fetch); err == nil {
		t.Fatal("other errors are reported")
	}
}

func TestListRequestsAreLogged(t *testing.T) {
	p := filepath.Join(t.TempDir(), "gpttui.log")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	logMu.Lock()
	logFile = f
	logMu.Unlock()
	defer closeLog()
	listPage(&fakeLister{}, 0, 28)
	listPage(&fakeLister{err: engine.ErrRateLimited}, 28, 28)
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "list request offset 0: 200\n") || !strings.Contains(string(b), "list request offset 28: 429\n") {
		t.Fatalf("log:\n%s", b)
	}
}
