package engine

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// The Library is ChatGPT's file store (every upload, paste-as-file and
// generated image lands in it). Calls measured live 2026-10-12, see
// docs/projects-library.md.

// LibraryItem is a file or a folder of the Library.
type LibraryItem struct {
	ID       string // libfile_... for a file, the directory id for a folder
	Kind     string // "file" or "folder"
	FileID   string // file_... : what download and chats use
	Name     string
	ParentID string
	MIME     string
	Ext      string
	Category string // text, image, pdf, audio, other, ...
	Size     int64
	Updated  time.Time
	Created  time.Time
	ChatID   string // the chat the file came from
	Favorite bool
	// FavoriteID is the id of the favorite mark, when the list gave it.
	FavoriteID string
	Trashed    bool
}

// IsFolder says whether the item is a folder.
func (i LibraryItem) IsFolder() bool { return i.Kind == "folder" }

// LibraryQuery says what to list. Search wins over Favorites, Trash, the
// filters and the folder; Favorites and Trash win over the filters.
type LibraryQuery struct {
	Folder    string // a directory id; "" is the top
	Search    string
	Favorites bool
	Trash     bool
	Category  string // "", image, document, spreadsheet, presentation, pdf
	Source    string // "", uploaded, generated
	Cursor    string // from the previous page
}

// LibraryUsage is the storage used.
type LibraryUsage struct {
	Plan                  string
	UsedBytes, LimitBytes int64
	ByType                map[string]LibraryTypeUsage
	Uploaded, Generated   int64
}

// LibraryTypeUsage is the bytes and the number of files of one type.
type LibraryTypeUsage struct {
	Bytes int64
	Count int
}

var idPartRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// CheckLibraryID refuses an id that cannot be a Library file or folder id.
func CheckLibraryID(id string) error {
	if !idPartRE.MatchString(id) {
		return fmt.Errorf("%q is not a Library id", id)
	}
	return nil
}

type libFileJSON struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	FileID      string          `json:"file_id"`
	FileName    string          `json:"file_name"`
	Name        string          `json:"name"`
	DirectoryID string          `json:"directory_id"`
	ParentID    string          `json:"parent_directory_id"`
	MIME        string          `json:"mime_type"`
	Ext         string          `json:"file_extension"`
	Category    string          `json:"library_file_category"`
	Size        int64           `json:"file_size_bytes"`
	Updated     json.RawMessage `json:"updated_at"`
	Created     json.RawMessage `json:"record_creation_time"`
	ThreadID    string          `json:"origination_thread_id"`
	FavoriteID  string          `json:"favorite_id"`
	TrashedAt   json.RawMessage `json:"trashed_at"`
}

func (f libFileJSON) item() LibraryItem {
	it := LibraryItem{
		ID: f.ID, Kind: "file", FileID: f.FileID, Name: firstNonEmpty(f.FileName, f.Name),
		ParentID: firstNonEmpty(f.ParentID, f.DirectoryID), MIME: f.MIME, Ext: f.Ext, Category: f.Category,
		Size: f.Size, Updated: parseTime(f.Updated), Created: parseTime(f.Created), ChatID: f.ThreadID, FavoriteID: f.FavoriteID,
	}
	if f.Kind == "directory" || f.Kind == "folder" {
		it.Kind = "folder"
	}
	if s := strings.TrimSpace(string(f.TrashedAt)); s != "" && s != "null" {
		it.Trashed = true
	}
	return it
}

func readLibraryItems(body string) ([]LibraryItem, string, error) {
	var r struct {
		Items  []libFileJSON `json:"items"`
		Cursor *string       `json:"cursor"`
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return nil, "", errors.New("could not read the Library list")
	}
	out := make([]LibraryItem, 0, len(r.Items))
	for _, f := range r.Items {
		if f.ID != "" {
			out = append(out, f.item())
		}
	}
	cursor := ""
	if r.Cursor != nil {
		cursor = *r.Cursor
	}
	return out, cursor, nil
}

// readFavoriteItems reads the favorites list: each entry is
// {favorite_id, target_ref, item:{...the file...}}.
func readFavoriteItems(body string) ([]LibraryItem, string, error) {
	var r struct {
		Items []struct {
			FavoriteID string      `json:"favorite_id"`
			Item       libFileJSON `json:"item"`
		} `json:"items"`
		Cursor *string `json:"cursor"`
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return nil, "", errors.New("could not read the favorites")
	}
	out := make([]LibraryItem, 0, len(r.Items))
	for _, f := range r.Items {
		if f.Item.ID == "" {
			continue
		}
		it := f.Item.item()
		it.Favorite, it.FavoriteID = true, f.FavoriteID
		out = append(out, it)
	}
	cursor := ""
	if r.Cursor != nil {
		cursor = *r.Cursor
	}
	return out, cursor, nil
}

// readSearchItems reads POST /global/search: items {id:"library:LIBFILE",
// title, update_time (unix seconds), source_key:"library:document"}.
func readSearchItems(body string) ([]LibraryItem, string, error) {
	var r struct {
		Items []struct {
			ID         string          `json:"id"`
			Title      string          `json:"title"`
			SourceKey  string          `json:"source_key"`
			UpdateTime json.RawMessage `json:"update_time"`
		} `json:"items"`
		Cursor *string `json:"cursor"`
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return nil, "", errors.New("could not read the search result")
	}
	var out []LibraryItem
	for _, it := range r.Items {
		id := strings.TrimPrefix(it.ID, "library:")
		if id == it.ID || id == "" {
			continue
		}
		kind := "file"
		if strings.HasSuffix(it.SourceKey, ":folder") {
			kind = "folder"
		}
		cat := strings.TrimPrefix(it.SourceKey, "library:")
		out = append(out, LibraryItem{ID: id, Kind: kind, Name: it.Title, Category: cat, Updated: parseTime(it.UpdateTime)})
	}
	cursor := ""
	if r.Cursor != nil {
		cursor = *r.Cursor
	}
	return out, cursor, nil
}

var fileTypes = map[string]string{
	"image": "images", "document": "documents", "spreadsheet": "spreadsheets", "presentation": "presentations", "pdf": "pdfs",
}

// LibraryCategories are the names Category takes.
func LibraryCategories() []string {
	return []string{"image", "document", "spreadsheet", "presentation", "pdf"}
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func toJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// Library lists one page of the Library; the cursor is "" at the end.
func (e *Engine) Library(q LibraryQuery) ([]LibraryItem, string, error) {
	if q.Folder != "" {
		if err := CheckLibraryID(q.Folder); err != nil {
			return nil, "", err
		}
	}
	if q.Category != "" {
		if _, ok := fileTypes[q.Category]; !ok {
			return nil, "", fmt.Errorf("there is no file type %q: %s", q.Category, strings.Join(LibraryCategories(), ", "))
		}
	}
	if q.Source != "" && q.Source != "uploaded" && q.Source != "generated" {
		return nil, "", errors.New(`the source is "uploaded" or "generated"`)
	}
	const t = 30 * time.Second
	switch {
	case strings.TrimSpace(q.Search) != "":
		filters := map[string]any{
			"lanes": []string{"image", "document", "folder"}, "library_providers": []string{"native", "native_shared"},
			"source": nilIfEmpty(q.Source), "directory_id": nilIfEmpty(q.Folder),
		}
		if q.Category != "" {
			filters["file_types"] = []string{fileTypes[q.Category]}
		}
		body, err := e.call("request", t, "POST", "/backend-api/global/search", toJSON(map[string]any{
			"query": strings.TrimSpace(q.Search), "query_id": newUUID(), "cursor": nilIfEmpty(q.Cursor), "limit": 20,
			"entrypoint": "library_page", "source_requests": []any{map[string]any{"type": "library", "filters": filters}},
		}))
		if err != nil {
			return nil, "", err
		}
		return readSearchItems(body)
	case q.Favorites:
		path := "/backend-api/files/library/favorites?limit=50&include_sites=false"
		if q.Cursor != "" {
			path += "&cursor=" + url.QueryEscape(q.Cursor)
		}
		body, err := e.call("request", t, "GET", path, nil)
		if err != nil {
			return nil, "", err
		}
		return readFavoriteItems(body)
	case q.Trash || q.Category != "" || q.Source != "":
		req := map[string]any{
			"cursor": nilIfEmpty(q.Cursor), "limit": 50, "categories": []string{}, "source": nilIfEmpty(q.Source),
			"include_hidden_files": false, "include_saved_entities": true, "include_sites": false,
			"trashed_only": q.Trash, "external_account_keys": map[string]any{},
		}
		if q.Category != "" {
			req["categories"] = []string{q.Category}
		}
		body, err := e.call("request", t, "POST", "/backend-api/files/library", toJSON(req))
		if err != nil {
			return nil, "", err
		}
		return readLibraryItems(body)
	}
	path := "/backend-api/files/library/nodes?entry_surface=library&include_hidden_files=false&include_files=true&include_saved_entities=true&include_sites=false&include_folder_counts=false&include_onedrive=false"
	if q.Folder != "" {
		path += "&parent_directory_id=" + url.QueryEscape(q.Folder)
	}
	if q.Cursor != "" {
		path += "&cursor=" + url.QueryEscape(q.Cursor)
	}
	body, err := e.call("request", t, "GET", path, nil)
	if err != nil {
		return nil, "", err
	}
	return readLibraryItems(body)
}

// LibraryFolders lists every folder directly under a folder ("" is the top).
func (e *Engine) LibraryFolders(parent string) ([]LibraryItem, error) {
	path := "/backend-api/files/library/nodes?include_files=false&include_saved_entities=false"
	if parent != "" {
		if err := CheckLibraryID(parent); err != nil {
			return nil, err
		}
		path += "&parent_directory_id=" + url.QueryEscape(parent)
	}
	body, err := e.call("request", 30*time.Second, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	items, _, err := readLibraryItems(body)
	return items, err
}

// LibraryUsage reads the storage used and the plan's limit.
func (e *Engine) LibraryUsage() (LibraryUsage, error) {
	body, err := e.call("request", 30*time.Second, "GET", "/backend-api/files/library/storage/usage", nil)
	if err != nil {
		return LibraryUsage{}, err
	}
	var r struct {
		Plan    string `json:"plan_type"`
		Used    int64  `json:"used_bytes"`
		Allowed int64  `json:"allowed_bytes"`
		ByType  []struct {
			Type  string `json:"file_type"`
			Bytes int64  `json:"used_bytes"`
			Count int    `json:"count"`
		} `json:"breakdown_by_file_type"`
		BySource []struct {
			Source string `json:"source"`
			Bytes  int64  `json:"used_bytes"`
		} `json:"breakdown_by_source"`
	}
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		return LibraryUsage{}, errors.New("could not read the storage usage")
	}
	u := LibraryUsage{Plan: r.Plan, UsedBytes: r.Used, LimitBytes: r.Allowed, ByType: map[string]LibraryTypeUsage{}}
	for _, t := range r.ByType {
		u.ByType[t.Type] = LibraryTypeUsage{Bytes: t.Bytes, Count: t.Count}
	}
	for _, s := range r.BySource {
		switch s.Source {
		case "uploaded":
			u.Uploaded = s.Bytes
		case "generated":
			u.Generated = s.Bytes
		}
	}
	return u, nil
}

// CreateLibraryFolder makes a folder under parent ("" is the top).
func (e *Engine) CreateLibraryFolder(name, parent string) (LibraryItem, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, "/\\") {
		return LibraryItem{}, errors.New("a folder name cannot be empty or hold a slash")
	}
	if parent != "" {
		if err := CheckLibraryID(parent); err != nil {
			return LibraryItem{}, err
		}
	}
	body, err := e.call("request", 30*time.Second, "POST", "/backend-api/files/library/directories", toJSON(map[string]any{"name": name, "parent_directory_id": nilIfEmpty(parent)}))
	if err != nil {
		return LibraryItem{}, err
	}
	var d struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		ParentID string `json:"parent_directory_id"`
	}
	if json.Unmarshal([]byte(body), &d) != nil || d.ID == "" {
		return LibraryItem{}, errors.New("ChatGPT did not return the new folder")
	}
	return LibraryItem{ID: d.ID, Kind: "folder", Name: d.Name, ParentID: d.ParentID}, nil
}

// RenameLibraryFile gives a file a new name (with its extension).
func (e *Engine) RenameLibraryFile(id, name string) error {
	name = strings.TrimSpace(name)
	if err := CheckLibraryID(id); err != nil {
		return err
	}
	if name == "" || strings.ContainsAny(name, "/\\") {
		return errors.New("a file name cannot be empty or hold a slash")
	}
	_, err := e.call("request", 30*time.Second, "PATCH", "/backend-api/files/library/files/"+url.PathEscape(id), toJSON(map[string]any{"file_name": name}))
	return err
}

// MoveLibraryFile moves a file into a folder.
func (e *Engine) MoveLibraryFile(id, folder string) error {
	if err := CheckLibraryID(id); err != nil {
		return err
	}
	if err := CheckLibraryID(folder); err != nil {
		return err
	}
	_, err := e.call("request", 30*time.Second, "PATCH", "/backend-api/files/library/files/"+url.PathEscape(id)+"/move", toJSON(map[string]any{"directory_id": folder}))
	return err
}

// FavoriteLibraryFile adds a file to the favorites and returns the id of
// the mark (UnfavoriteLibraryFile takes it).
func (e *Engine) FavoriteLibraryFile(id string) (string, error) {
	if err := CheckLibraryID(id); err != nil {
		return "", err
	}
	body, err := e.call("request", 30*time.Second, "POST", "/backend-api/files/library/favorites", toJSON(map[string]any{
		"target_ref": map[string]any{"type": "library_file", "library_file_id": id},
	}))
	if err != nil {
		return "", err
	}
	var r struct {
		FavoriteID string `json:"favorite_id"`
	}
	_ = json.Unmarshal([]byte(body), &r)
	return r.FavoriteID, nil
}

// UnfavoriteLibraryFile removes the favorite mark (its id from
// FavoriteLibraryFile or the favorites list).
func (e *Engine) UnfavoriteLibraryFile(favoriteID string) error {
	if favoriteID == "" || strings.ContainsAny(favoriteID, "/\\?# ") {
		return errors.New("not a favorite id")
	}
	_, err := e.call("request", 30*time.Second, "DELETE", "/backend-api/files/library/favorites/"+url.PathEscape(favoriteID), nil)
	return err
}

// RestoreLibraryFile takes a file out of the Trash.
func (e *Engine) RestoreLibraryFile(id string) error {
	if err := CheckLibraryID(id); err != nil {
		return err
	}
	_, err := e.call("request", 30*time.Second, "POST", "/backend-api/files/library/files/"+url.PathEscape(id)+"/restore", nil)
	return err
}

// DeleteLibraryFileForever deletes a file in the Trash for good.
func (e *Engine) DeleteLibraryFileForever(it LibraryItem) error {
	if it.IsFolder() || CheckLibraryID(it.ID) != nil {
		return fmt.Errorf("%q is not a Library file", it.Name)
	}
	q := url.Values{"file_id": {it.FileID}, "parent_directory_id": {it.ParentID}, "file_name": {it.Name}, "soft_delete": {"false"}}
	_, err := e.call("request", 30*time.Second, "DELETE", "/backend-api/files/library/files/"+url.PathEscape(it.ID)+"?"+q.Encode(), nil)
	return err
}

// TrashLibraryFiles moves files to the Trash (kept 30 days).
func (e *Engine) TrashLibraryFiles(items []LibraryItem) error {
	if len(items) == 0 {
		return nil
	}
	files := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if it.IsFolder() || CheckLibraryID(it.ID) != nil {
			return fmt.Errorf("%q is not a Library file", it.Name)
		}
		files = append(files, map[string]any{"library_file_id": it.ID, "file_id": it.FileID, "parent_directory_id": it.ParentID, "file_name": it.Name})
	}
	_, err := e.call("request", 30*time.Second, "POST", "/backend-api/files/library/files/delete-batch", toJSON(map[string]any{"files": files}))
	return err
}

// DeleteLibraryFolder deletes a folder with everything in it, for good.
func (e *Engine) DeleteLibraryFolder(id string) error {
	if err := CheckLibraryID(id); err != nil {
		return err
	}
	_, err := e.call("request", 30*time.Second, "DELETE", "/backend-api/files/library/directories/"+url.PathEscape(id), nil)
	return err
}

// DownloadLibraryFile fetches a file's bytes.
func (e *Engine) DownloadLibraryFile(fileID string) ([]byte, error) { return e.Image(fileID) }
