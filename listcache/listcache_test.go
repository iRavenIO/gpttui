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
	old := []Item{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}}
	got := MergeTop(old, []Item{{ID: "x"}, {ID: "c"}})
	var ids []string
	for _, it := range got {
		ids = append(ids, it.ID)
	}
	if !reflect.DeepEqual(ids, []string{"x", "c", "d"}) {
		t.Fatalf("%v", ids)
	}
}
