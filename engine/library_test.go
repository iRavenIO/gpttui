package engine

import "testing"

func TestReadLibraryItemsFromTheFilesList(t *testing.T) {
	body := `{"items":[{"id":"libfile_f70c","access_kind":"owned","file_id":"file_0000","file_name":"Pasted text.txt","directory_id":"libdir_1e18","mime_type":"text/plain","file_extension":"txt","file_size_bytes":11848,"library_file_category":"text","updated_at":"2026-10-12T16:51:56.353363Z","origination_thread_id":"6accfab1-6a78","trashed_at":null}],"cursor":"c2"}`
	items, cursor, err := readLibraryItems(body)
	if err != nil || cursor != "c2" || len(items) != 1 {
		t.Fatalf("%+v %q %v", items, cursor, err)
	}
	it := items[0]
	if it.ID != "libfile_f70c" || it.FileID != "file_0000" || it.Name != "Pasted text.txt" || it.ParentID != "libdir_1e18" || it.Size != 11848 || it.Category != "text" || it.ChatID != "6accfab1-6a78" || it.Trashed || it.Updated.IsZero() || it.IsFolder() {
		t.Fatalf("item %+v", it)
	}
}

func TestReadLibraryItemsFromTheNodesList(t *testing.T) {
	body := `{"items":[{"kind":"directory","id":"6acd2222","name":"Taxes","parent_directory_id":"libdir_root"},{"kind":"file","id":"libfile_1","name":"a.pdf","parent_directory_id":"6acd2222","file_id":"file_9","file_size_bytes":5}],"cursor":null}`
	items, cursor, _ := readLibraryItems(body)
	if cursor != "" || len(items) != 2 || !items[0].IsFolder() || items[0].Name != "Taxes" || items[1].IsFolder() || items[1].ParentID != "6acd2222" {
		t.Fatalf("%+v %q", items, cursor)
	}
}

func TestReadSearchItems(t *testing.T) {
	body := `{"items":[{"id":"library:libfile_e7e9","source_type":"library","source_key":"library:document","title":"Pasted text.txt","snippet":null,"update_time":1791800000},{"id":"chat:abc","title":"not a library item"},{"id":"library:6acd","source_key":"library:folder","title":"Taxes"}],"cursor":"s2"}`
	items, cursor, err := readSearchItems(body)
	if err != nil || cursor != "s2" || len(items) != 2 {
		t.Fatalf("%+v %q %v", items, cursor, err)
	}
	if items[0].ID != "libfile_e7e9" || items[0].Name != "Pasted text.txt" || items[0].Category != "document" || items[0].Updated.IsZero() || !items[1].IsFolder() {
		t.Fatalf("%+v", items)
	}
}

func TestLibraryIDsAreChecked(t *testing.T) {
	for _, bad := range []string{"", "a/b", "a b", "../x", "a?b=c", "a#b"} {
		if CheckLibraryID(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	for _, ok := range []string{"libfile_f70c294ea10c819186beba4c11cf9627", "6acd222218f481919530332421927bf0", "libdir_1e18513af44481918b3f41c73ac67135"} {
		if err := CheckLibraryID(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
}

func TestNewUUIDLooksLikeOne(t *testing.T) {
	u := newUUID()
	if len(u) != 36 || u[8] != '-' || u[13] != '-' || u[14] != '4' || u == newUUID() {
		t.Fatalf("uuid %q", u)
	}
}

func TestMimeOf(t *testing.T) {
	if mimeOf("a.txt") != "text/plain" || mimeOf("b.png") != "image/png" || mimeOf("c.unknownext") != "application/octet-stream" {
		t.Fatal("mime types")
	}
}

func TestReadFavoriteItems(t *testing.T) {
	body := `{"items":[{"favorite_id":"Acct~libfavorite_1","target_ref":{"type":"library_file","library_file_id":"libfile_1"},"item":{"id":"libfile_1","file_id":"file_9","file_name":"a.txt","directory_id":"libdir_r","file_size_bytes":6,"library_file_category":"text"}},{"favorite_id":"x","item":{}}],"cursor":null}`
	items, cursor, err := readFavoriteItems(body)
	if err != nil || cursor != "" || len(items) != 1 {
		t.Fatalf("%+v %q %v", items, cursor, err)
	}
	it := items[0]
	if it.ID != "libfile_1" || it.FileID != "file_9" || it.Name != "a.txt" || !it.Favorite || it.FavoriteID != "Acct~libfavorite_1" || it.Size != 6 {
		t.Fatalf("%+v", it)
	}
}
