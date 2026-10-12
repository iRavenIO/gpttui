package listcache

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestSaveLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "conversations.json")
	if _, err := Load(p); err == nil {
		t.Fatal("a missing file is an error")
	}
	now := time.Now().UTC().Truncate(time.Second)
	f := File{Fetched: now, More: true, Items: []Item{{ID: "a", Title: "A", Updated: now, Pinned: true}, {ID: "b"}}}
	if err := Save(p, f); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", fi.Mode(), err)
	}
	got, err := Load(p)
	if err != nil || !reflect.DeepEqual(got, f) {
		t.Fatalf("got %+v %v", got, err)
	}
	if !got.Fresh(now.Add(59*time.Second)) || got.Fresh(now.Add(Gap)) || (File{}).Fresh(now) {
		t.Fatal("fresh")
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(p), ".conversations-*"))
	if len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestMergeTop(t *testing.T) {
	t0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	at := func(d int) time.Time { return t0.Add(time.Duration(d) * time.Hour) }
	ids := func(items []Item) []string {
		var out []string
		for _, it := range items {
			out = append(out, it.ID)
		}
		return out
	}
	old := []Item{{ID: "a", Updated: at(9)}, {ID: "b", Updated: at(8)}, {ID: "c", Updated: at(6)}, {ID: "d", Updated: at(1)}}
	page := []Item{{ID: "x", Updated: at(10)}, {ID: "c", Updated: at(6)}}
	// full page: a and b are newer than c yet missing, so deleted; d is
	// older than the page reaches and stays
	if got := ids(MergeTop(old, page, true)); !reflect.DeepEqual(got, []string{"x", "c", "d"}) {
		t.Fatalf("full: %v", got)
	}
	// a page that is not full is the whole list
	if got := ids(MergeTop(old, page, false)); !reflect.DeepEqual(got, []string{"x", "c"}) {
		t.Fatalf("not full: %v", got)
	}
}

func TestPins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pins.json")
	if len(LoadPins(path)) != 0 {
		t.Fatal("missing file should be no pins")
	}
	if err := SavePins(path, map[string]bool{"b": true, "a": true, "c": false}); err != nil {
		t.Fatal(err)
	}
	got := LoadPins(path)
	if len(got) != 2 || !got["a"] || !got["b"] {
		t.Fatalf("%v", got)
	}
}
