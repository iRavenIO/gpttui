package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitlab.com/koushamad/gpttui/engine"
)

func TestParseLibraryOK(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want libraryCmd
	}{
		{"default list", nil, libraryCmd{Action: "list", View: "all", Limit: 100}},
		{"list folder", []string{"list", "--folder", "libdir_1", "--limit", "7", "--json"}, libraryCmd{Action: "list", View: "all", Folder: "libdir_1", Limit: 7, JSON: true}},
		{"list view search", []string{"--view", "images", "--search", " cat "}, libraryCmd{Action: "list", View: "images", Search: "cat", Limit: 100}},
		{"list trash all", []string{"list", "--view=trash", "--all"}, libraryCmd{Action: "list", View: "trash", All: true, Limit: 100}},
		{"folders", []string{"folders", "--parent", "d1"}, libraryCmd{Action: "folders", Parent: "d1"}},
		{"usage json", []string{"usage", "--json"}, libraryCmd{Action: "usage", JSON: true}},
		{"mkdir", []string{"mkdir", "My", "docs", "--parent", "d1"}, libraryCmd{Action: "mkdir", Name: "My docs", Parent: "d1"}},
		{"rename", []string{"rename", "libfile_1", "new name.txt"}, libraryCmd{Action: "rename", IDs: []string{"libfile_1"}, Name: "new name.txt"}},
		{"move", []string{"move", "libfile_1", "d2"}, libraryCmd{Action: "move", IDs: []string{"libfile_1"}, Folder: "d2"}},
		{"favorite", []string{"favorite", "libfile_1", "--json"}, libraryCmd{Action: "favorite", IDs: []string{"libfile_1"}, JSON: true}},
		{"unfavorite", []string{"unfavorite", "libfile_1"}, libraryCmd{Action: "unfavorite", IDs: []string{"libfile_1"}}},
		{"unfavorite mark", []string{"unfavorite", "Acct_1~libfavorite_ab12"}, libraryCmd{Action: "unfavorite", IDs: []string{"Acct_1~libfavorite_ab12"}}},
		{"trash many", []string{"trash", "a_1", "b_2", "a_1"}, libraryCmd{Action: "trash", IDs: []string{"a_1", "b_2"}}},
		{"restore", []string{"restore", "a_1"}, libraryCmd{Action: "restore", IDs: []string{"a_1"}}},
		{"forever", []string{"forever", "a_1", "--yes"}, libraryCmd{Action: "forever", IDs: []string{"a_1"}}},
		{"rmdir", []string{"rmdir", "--yes", "d1"}, libraryCmd{Action: "rmdir", IDs: []string{"d1"}}},
		{"upload", []string{"upload", "a.txt", "b.png"}, libraryCmd{Action: "upload", Paths: []string{"a.txt", "b.png"}}},
		{"download", []string{"download", "libfile_1", "--out", "/tmp/x"}, libraryCmd{Action: "download", IDs: []string{"libfile_1"}, Out: "/tmp/x"}},
		{"download file id", []string{"download", "file_abc"}, libraryCmd{Action: "download", IDs: []string{"file_abc"}}},
		{"help", []string{"--help"}, libraryCmd{Help: true}},
	}
	for _, tc := range tests {
		got, err := parseLibrary(tc.args)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v want %+v", tc.name, got, tc.want)
		}
	}
}

func TestParseLibraryMistakes(t *testing.T) {
	tests := []struct {
		name string
		args []string
		part string
	}{
		{"unknown command", []string{"zap"}, "unknown library command"},
		{"unknown flag", []string{"list", "--nope"}, "unknown option --nope"},
		{"bad view", []string{"list", "--view", "cats"}, "--view is one of"},
		{"list arg", []string{"list", "x"}, "too many"},
		{"folder bad id", []string{"list", "--folder", "a/b"}, "not a Library id"},
		{"folder with trash", []string{"list", "--folder", "d1", "--view", "trash"}, "cannot be used with --view"},
		{"search with favorites", []string{"list", "--search", "x", "--view", "favorites"}, "cannot be used with --view"},
		{"empty search", []string{"list", "--search", " "}, "needs some text"},
		{"limit", []string{"list", "--limit", "-1"}, "--limit"},
		{"all limit", []string{"list", "--all", "--limit", "2"}, "together"},
		{"folders bad parent", []string{"folders", "--parent", "../"}, "not a Library id"},
		{"usage arg", []string{"usage", "x"}, "too many"},
		{"mkdir none", []string{"mkdir"}, "needs a name"},
		{"mkdir slash", []string{"mkdir", "a/b"}, "slash"},
		{"mkdir bad parent", []string{"mkdir", "a", "--parent", "x y"}, "not a Library id"},
		{"rename one arg", []string{"rename", "libfile_1"}, "missing the new name"},
		{"rename no args", []string{"rename"}, "missing an id"},
		{"rename slash", []string{"rename", "libfile_1", "a/b"}, "slash"},
		{"rename extra", []string{"rename", "libfile_1", "a", "b"}, "too many"},
		{"rename bad id", []string{"rename", "a/b", "c"}, "not a Library id"},
		{"move one arg", []string{"move", "libfile_1"}, "missing the target"},
		{"move bad folder", []string{"move", "libfile_1", "a?b"}, "not a Library id"},
		{"favorite none", []string{"favorite"}, "missing an id"},
		{"favorite two", []string{"favorite", "a", "b"}, "too many"},
		{"trash none", []string{"trash"}, "missing an id"},
		{"trash bad id", []string{"trash", "ok_1", "no/pe"}, "not a Library id"},
		{"restore none", []string{"restore"}, "missing an id"},
		{"forever no yes", []string{"forever", "a_1"}, "add --yes"},
		{"forever none", []string{"forever", "--yes"}, "missing an id"},
		{"rmdir no yes", []string{"rmdir", "d1"}, "add --yes"},
		{"rmdir bad id", []string{"rmdir", "d/1", "--yes"}, "not a Library id"},
		{"upload none", []string{"upload"}, "missing the files"},
		{"download none", []string{"download"}, "missing an id"},
		{"download empty out", []string{"download", "a_1", "--out", ""}, "--out needs"},
		{"download out missing value", []string{"download", "a_1", "--out"}, "needs a value"},
	}
	for _, tc := range tests {
		_, err := parseLibrary(tc.args)
		if err == nil {
			t.Errorf("%s: no error", tc.name)
			continue
		}
		if !isUsage(err) {
			t.Errorf("%s: not a usage error: %v", tc.name, err)
		}
		if !strings.Contains(err.Error(), tc.part) {
			t.Errorf("%s: %q lacks %q", tc.name, err, tc.part)
		}
	}
}

func TestEveryViewIsKnownToTheEngine(t *testing.T) {
	cats := map[string]bool{}
	for _, c := range engine.LibraryCategories() {
		cats[c] = true
	}
	for name, q := range libraryViews {
		if q.Category != "" && !cats[q.Category] {
			t.Errorf("view %s: engine has no category %q", name, q.Category)
		}
	}
}

// fakeLibrary answers Library calls from fixed pages per query.
type fakeLibrary struct {
	pages map[string][][]engine.LibraryItem // key: view name
	calls []engine.LibraryQuery
	err   error
}

func key(q engine.LibraryQuery) string {
	switch {
	case q.Trash:
		return "trash"
	case q.Favorites:
		return "favorites"
	}
	return q.Source
}

func (f *fakeLibrary) Library(q engine.LibraryQuery) ([]engine.LibraryItem, string, error) {
	f.calls = append(f.calls, q)
	if f.err != nil {
		return nil, "", f.err
	}
	pages := f.pages[key(q)]
	i := 0
	if q.Cursor != "" {
		i = int(q.Cursor[0] - '0')
	}
	if i >= len(pages) {
		return nil, "", nil
	}
	next := ""
	if i+1 < len(pages) {
		next = string(rune('0' + i + 1))
	}
	return pages[i], next, nil
}

func TestFindLibraryItems(t *testing.T) {
	f := &fakeLibrary{pages: map[string][][]engine.LibraryItem{
		"uploaded":  {{{ID: "a_1", FileID: "file_a", Name: "a.txt"}}, {{ID: "b_2", FileID: "file_b", Name: "b.txt"}}},
		"generated": {{{ID: "c_3", FileID: "file_c", Name: "c.png"}}},
	}}
	got, err := findLibraryItems(f, queriesAnywhere, []string{"c_3", "a_1"}, "in the Library")
	if err != nil || len(got) != 2 || got[0].Name != "c.png" || got[1].Name != "a.txt" {
		t.Fatalf("order: %+v %v", got, err)
	}
	f.calls = nil
	if _, err = findLibraryItems(f, queriesAnywhere, []string{"a_1"}, "in the Library"); err != nil {
		t.Fatal(err)
	}
	// a_1 is on the first page of "uploaded": nothing more is read
	if len(f.calls) != 1 {
		t.Errorf("%d requests for an item on page one", len(f.calls))
	}
	for _, q := range f.calls {
		if q.Cursor != "" {
			t.Errorf("read a second page without need: %+v", q)
		}
	}

	f.calls = nil
	got, err = findLibraryItems(f, queriesAnywhere, []string{"file_b"}, "in the Library")
	if err != nil || got[0].ID != "b_2" {
		t.Fatalf("by file id on page two: %+v %v", got, err)
	}
	if len(f.calls) != 2 || f.calls[1].Cursor == "" || f.calls[1].Source != "uploaded" {
		t.Fatalf("calls: %+v", f.calls)
	}

	_, err = findLibraryItems(f, queriesAnywhere, []string{"a_1", "zz_9", "yy_8"}, "in the Library")
	if err == nil || !strings.Contains(err.Error(), "zz_9, yy_8") || strings.Contains(err.Error(), "a_1") {
		t.Fatalf("missing: %v", err)
	}

	f.err = errors.New("rate limited")
	if _, err = findLibraryItems(f, queriesTrash, []string{"a_1"}, "x"); err == nil || !strings.Contains(err.Error(), "rate") {
		t.Fatalf("engine error: %v", err)
	}
}

func TestFindLibraryItemsFavorites(t *testing.T) {
	f := &fakeLibrary{pages: map[string][][]engine.LibraryItem{
		"favorites": {{{ID: "a_1", FavoriteID: "fav_1", Favorite: true}}},
	}}
	got, err := findLibraryItems(f, queriesFavs, []string{"a_1"}, "in the favorites")
	if err != nil || got[0].FavoriteID != "fav_1" {
		t.Fatalf("%+v %v", got, err)
	}
	if !f.calls[0].Favorites {
		t.Errorf("asked %+v", f.calls[0])
	}
}

func TestFormatLibrary(t *testing.T) {
	when := time.Date(2026, 10, 12, 18, 30, 0, 0, time.UTC)
	if got, want := formatLibraryLine(engine.LibraryItem{ID: "libfile_1", Kind: "file", Name: "a b.txt", Size: 42, Updated: when}), "libfile_1\t2026-10-12 18:30\ta b.txt\tfile\t42"; got != want {
		t.Errorf("file %q want %q", got, want)
	}
	if got, want := formatLibraryLine(engine.LibraryItem{ID: "d1", Kind: "folder", Name: "Docs", Created: when}), "d1\t2026-10-12 18:30\tDocs\tfolder\t0"; got != want {
		t.Errorf("folder %q want %q", got, want)
	}
	if got, want := formatLibraryLine(engine.LibraryItem{ID: "x", Name: "n"}), "x\t-\tn\tfile\t0"; got != want {
		t.Errorf("bare %q want %q", got, want)
	}
	u := engine.LibraryUsage{Plan: "go", UsedBytes: 10, LimitBytes: 100, Uploaded: 6, Generated: 4,
		ByType: map[string]engine.LibraryTypeUsage{"text": {Bytes: 3, Count: 1}, "image": {Bytes: 7, Count: 2}}}
	want := "plan\tgo\nused_bytes\t10\nlimit_bytes\t100\nuploaded_bytes\t6\ngenerated_bytes\t4\ntype\timage\t7\t2\ntype\ttext\t3\t1\n"
	if got := formatLibraryUsage(u); got != want {
		t.Errorf("usage %q want %q", got, want)
	}
}

func TestDownloadNames(t *testing.T) {
	tests := []struct {
		it   engine.LibraryItem
		want string
	}{
		{engine.LibraryItem{Name: "a.txt"}, "a.txt"},
		{engine.LibraryItem{Name: "../../etc/passwd"}, "passwd"},
		{engine.LibraryItem{Name: `..\x.txt`}, "x.txt"},
		{engine.LibraryItem{Name: "..", FileID: "file_1"}, "file_1"},
		{engine.LibraryItem{Name: " ", ID: "libfile_1"}, "libfile_1"},
	}
	for _, tc := range tests {
		if got := downloadName(tc.it); got != tc.want {
			t.Errorf("%+v: %q want %q", tc.it, got, tc.want)
		}
	}
	for n, want := range map[int]string{0: "a.tar.gz", 1: "a.tar (1).gz", 2: "a.tar (2).gz"} {
		if got := numberedName("a.tar.gz", n); got != want {
			t.Errorf("numbered %d: %q want %q", n, got, want)
		}
	}
	if got := numberedName("README", 1); got != "README (1)" {
		t.Errorf("no extension: %q", got)
	}
}

func TestWriteNewNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	p1, err := writeNew(dir, "a.txt", []byte("one"))
	if err != nil || filepath.Base(p1) != "a.txt" {
		t.Fatalf("first: %v %v", p1, err)
	}
	p2, err := writeNew(dir, "a.txt", []byte("two"))
	if err != nil || filepath.Base(p2) != "a (1).txt" {
		t.Fatalf("second: %v %v", p2, err)
	}
	p3, _ := writeNew(dir, "a.txt", []byte("three"))
	if filepath.Base(p3) != "a (2).txt" {
		t.Fatalf("third: %v", p3)
	}
	if b, _ := os.ReadFile(p1); string(b) != "one" {
		t.Fatalf("the first file was changed: %q", b)
	}
	if _, err := writeNew(filepath.Join(dir, "missing"), "a.txt", nil); err == nil {
		t.Fatal("a missing folder was not an error")
	}
}
