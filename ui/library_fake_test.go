package ui

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// fakeLib is an in-memory Librarian: a tree by folder id, the Trash and the
// Favorites as lists, every call logged.
type fakeLib struct {
	lmu      sync.Mutex
	lcalls   []string
	queries  []LibraryQuery
	tree     map[string][]LibraryItem // by folder id; "" is the top
	trashed  []LibraryItem
	favs     []LibraryItem
	pageSize int // 0 means everything in one page
	usage    LibraryUsage
	failList error
	files    map[string][]byte // by file id
}

func (f *fakeLib) log(s string) {
	f.lmu.Lock()
	defer f.lmu.Unlock()
	f.lcalls = append(f.lcalls, s)
}

func (f *fakeLib) callsText() string {
	f.lmu.Lock()
	defer f.lmu.Unlock()
	return strings.Join(f.lcalls, "\n")
}

func (f *fakeLib) lastQuery() LibraryQuery {
	f.lmu.Lock()
	defer f.lmu.Unlock()
	if len(f.queries) == 0 {
		return LibraryQuery{}
	}
	return f.queries[len(f.queries)-1]
}

func (f *fakeLib) queryCount() int {
	f.lmu.Lock()
	defer f.lmu.Unlock()
	return len(f.queries)
}

func libFile(n int, name, category string) LibraryItem {
	return LibraryItem{
		ID: fmt.Sprintf("libfile_%d", n), FileID: fmt.Sprintf("file_%d", n), Kind: "file", Name: name,
		ParentID: "root1", MIME: "text/plain", Ext: "." + name[strings.LastIndex(name, ".")+1:], Category: category,
		Size: int64(n) * 1500, Updated: time.Now().Add(-time.Duration(n) * time.Hour),
	}
}

func libDir(id, name string) LibraryItem {
	return LibraryItem{ID: id, Kind: "folder", Name: name, ParentID: "root1", Updated: time.Now().Add(-48 * time.Hour)}
}

func newFakeLib() *fakeLib {
	return &fakeLib{
		tree: map[string][]LibraryItem{
			"": {libDir("dir1", "Photos"), libFile(1, "report.txt", "text"), libFile(2, "pic.png", "image")},
			"dir1": {
				{ID: "libfile_9", FileID: "file_9", Kind: "file", Name: "cat.png", ParentID: "dir1", Category: "image", Size: 4000},
			},
		},
		usage: LibraryUsage{UsedBytes: 1 << 30, LimitBytes: 4 << 30},
		files: map[string][]byte{"file_1": []byte("one"), "file_2": []byte("two")},
	}
}

func (f *fakeLib) all() []LibraryItem {
	var out []LibraryItem
	for _, items := range f.tree {
		out = append(out, items...)
	}
	return out
}

func (f *fakeLib) Library(q LibraryQuery) ([]LibraryItem, string, error) {
	f.lmu.Lock()
	f.queries = append(f.queries, q)
	f.lmu.Unlock()
	if f.failList != nil {
		return nil, "", f.failList
	}
	var list []LibraryItem
	switch {
	case q.Search != "":
		for _, it := range f.tree[q.Folder] {
			if strings.Contains(strings.ToLower(it.Name), strings.ToLower(q.Search)) {
				list = append(list, it)
			}
		}
	case q.Trash:
		list = f.trashed
	case q.Favorites:
		list = f.favs
	case q.Category != "" || q.Source != "":
		for _, it := range f.all() {
			if !it.IsFolder() && (q.Category == "" || it.Category == q.Category) {
				list = append(list, it)
			}
		}
	default:
		list = f.tree[q.Folder]
	}
	cursor := ""
	if f.pageSize > 0 {
		start, _ := strconv.Atoi(q.Cursor)
		end := min(len(list), start+f.pageSize)
		if start > end {
			start = end
		}
		if end < len(list) {
			cursor = strconv.Itoa(end)
		}
		list = list[start:end]
	}
	return append([]LibraryItem(nil), list...), cursor, nil
}

func (f *fakeLib) LibraryFolders(parent string) ([]LibraryItem, error) {
	f.log("folders " + parent)
	var out []LibraryItem
	for _, it := range f.tree[parent] {
		if it.IsFolder() {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f *fakeLib) LibraryUsage() (LibraryUsage, error) {
	f.log("usage")
	return f.usage, nil
}

func (f *fakeLib) CreateLibraryFolder(name, parent string) (LibraryItem, error) {
	f.log("mkdir " + name + " in " + parent)
	return libDir("new", name), nil
}

func (f *fakeLib) RenameLibraryFile(id, name string) error {
	f.log("rename " + id + " " + name)
	return nil
}

func (f *fakeLib) MoveLibraryFile(id, folder string) error {
	f.log("move " + id + " " + folder)
	return nil
}

func (f *fakeLib) DeleteLibraryFolder(id string) error {
	f.log("deletefolder " + id)
	return nil
}

func (f *fakeLib) FavoriteLibraryFile(id string) (string, error) {
	f.log("favorite " + id)
	return "fav_" + id, nil
}

func (f *fakeLib) UnfavoriteLibraryFile(favoriteID string) error {
	f.log("unfavorite " + favoriteID)
	return nil
}

func (f *fakeLib) TrashLibraryFiles(items []LibraryItem) error {
	var ids []string
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	f.log("trash " + strings.Join(ids, ","))
	return nil
}

func (f *fakeLib) RestoreLibraryFile(id string) error {
	f.log("restore " + id)
	return nil
}

func (f *fakeLib) DeleteLibraryFileForever(item LibraryItem) error {
	f.log("forever " + item.ID)
	return nil
}

func (f *fakeLib) UploadToLibrary(path string) error {
	f.log("upload " + path)
	return nil
}

func (f *fakeLib) DownloadLibraryFile(fileID string) ([]byte, error) {
	f.log("download " + fileID)
	b, ok := f.files[fileID]
	if !ok {
		return nil, fmt.Errorf("no such file")
	}
	return b, nil
}

// libBackend is a fakeBackend that also serves the Library.
type libBackend struct {
	*fakeBackend
	*fakeLib
}
