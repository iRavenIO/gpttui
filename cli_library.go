package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gitlab.com/koushamad/gpttui/engine"
)

const libraryUsage = `gpttui library: your ChatGPT Library (files and folders)

  gpttui library [list] [--folder ID] [--view VIEW] [--search TEXT] [--limit N | --all] [--json]
                          VIEW: all (default), favorites, images, documents, spreadsheets,
                          presentations, pdfs, uploaded, generated, trash
  gpttui library folders [--parent ID] [--json]
  gpttui library usage [--json]
  gpttui library mkdir NAME [--parent ID] [--json]
  gpttui library rename ID NEWNAME
  gpttui library move ID FOLDER_ID
  gpttui library favorite ID [--json]
  gpttui library unfavorite ID          ID is the file's id, or the mark's id that favorite printed
  gpttui library trash ID...            moves files to the Trash, kept 30 days
  gpttui library restore ID             takes a file out of the Trash
  gpttui library forever ID --yes       deletes a file in the Trash for good
  gpttui library rmdir ID --yes         deletes a folder with everything in it, for good
  gpttui library upload PATH...
  gpttui library download ID [--out DIR]   ID is a file id (libfile_...); files over 100 MB are refused
`

// favoriteIDRE matches the id of a favorite mark ("favorite" prints it),
// which "unfavorite" takes as well as the file's id.
var favoriteIDRE = regexp.MustCompile(`^[A-Za-z0-9_~-]*libfavorite_[A-Za-z0-9]+$`)

// maxDownload is the largest file "library download" writes.
const maxDownload = 100 << 20

// libraryViews maps --view to what the engine is asked.
var libraryViews = map[string]engine.LibraryQuery{
	"all":           {},
	"favorites":     {Favorites: true},
	"images":        {Category: "image"},
	"documents":     {Category: "document"},
	"spreadsheets":  {Category: "spreadsheet"},
	"presentations": {Category: "presentation"},
	"pdfs":          {Category: "pdf"},
	"uploaded":      {Source: "uploaded"},
	"generated":     {Source: "generated"},
	"trash":         {Trash: true},
}

// libraryCmd is a parsed "gpttui library ..." line.
type libraryCmd struct {
	Action string // list, folders, usage, mkdir, rename, move, favorite, unfavorite, trash, restore, forever, rmdir, upload, download
	IDs    []string
	Name   string // mkdir: the folder name; rename: the new name
	Folder string // list --folder; move: the target
	Parent string // folders, mkdir
	View   string
	Search string
	Out    string
	Paths  []string
	JSON   bool
	Limit  int
	All    bool
	Help   bool
}

// ID is the first (and for most commands only) id.
func (c libraryCmd) ID() string {
	if len(c.IDs) == 0 {
		return ""
	}
	return c.IDs[0]
}

func checkLibraryID(synopsis, id string) error {
	if err := engine.CheckLibraryID(id); err != nil {
		return usageErr(synopsis, "%v", err)
	}
	return nil
}

// parseLibrary turns the arguments after "library" into a command; it
// touches no file and no network.
func parseLibrary(args []string) (libraryCmd, error) {
	if len(args) == 0 {
		args = []string{"list"}
	}
	if strings.HasPrefix(args[0], "-") && args[0] != "-h" && args[0] != "--help" {
		args = append([]string{"list"}, args...) // options alone mean list
	}
	sub, rest := args[0], args[1:]
	if sub == "help" || sub == "-h" || sub == "--help" {
		return libraryCmd{Help: true}, nil
	}
	c := libraryCmd{Action: sub}
	var syn string
	var spec flagSpec
	switch sub {
	case "list":
		syn = "gpttui library [list] [--folder ID] [--view VIEW] [--search TEXT] [--limit N | --all] [--json]"
		spec = flagSpec{"json": false, "folder": true, "view": true, "search": true, "limit": true, "all": false}
	case "folders":
		syn, spec = "gpttui library folders [--parent ID] [--json]", flagSpec{"json": false, "parent": true}
	case "usage":
		syn, spec = "gpttui library usage [--json]", flagSpec{"json": false}
	case "mkdir":
		syn, spec = "gpttui library mkdir NAME [--parent ID] [--json]", flagSpec{"json": false, "parent": true}
	case "rename":
		syn, spec = "gpttui library rename ID NEWNAME", flagSpec{}
	case "move":
		syn, spec = "gpttui library move ID FOLDER_ID", flagSpec{}
	case "favorite":
		syn, spec = "gpttui library favorite ID [--json]", flagSpec{"json": false}
	case "unfavorite":
		syn, spec = "gpttui library unfavorite ID", flagSpec{}
	case "trash":
		syn, spec = "gpttui library trash ID... (moves files to the Trash, kept 30 days)", flagSpec{}
	case "restore":
		syn, spec = "gpttui library restore ID", flagSpec{}
	case "forever":
		syn, spec = "gpttui library forever ID --yes (deletes a file in the Trash for good)", flagSpec{"yes": false}
	case "rmdir":
		syn, spec = "gpttui library rmdir ID --yes (deletes the folder with everything in it, for good)", flagSpec{"yes": false}
	case "upload":
		syn, spec = "gpttui library upload PATH...", flagSpec{}
	case "download":
		syn, spec = "gpttui library download ID [--out DIR]", flagSpec{"out": true, "json": false}
	default:
		return c, usageErr("", "unknown library command %q\n\n%s", sub, libraryUsage)
	}
	p, err := parseArgs(syn, rest, spec)
	if err != nil {
		return c, err
	}
	c.JSON = p.has("json")
	need := func(n int, what string) error {
		if len(p.pos) < n {
			return usageErr(syn, "missing %s", what)
		}
		return nil
	}
	exact := func(n int) error {
		if len(p.pos) > n {
			return usageErr(syn, "too many arguments")
		}
		return nil
	}
	switch sub {
	case "list":
		if err := exact(0); err != nil {
			return c, err
		}
		c.View = "all"
		if p.has("view") {
			c.View = p.str("view")
		}
		if _, ok := libraryViews[c.View]; !ok {
			names := make([]string, 0, len(libraryViews))
			for n := range libraryViews {
				names = append(names, n)
			}
			sort.Strings(names)
			return c, usageErr(syn, "--view is one of: %s", strings.Join(names, ", "))
		}
		c.Folder, c.Search = p.str("folder"), strings.TrimSpace(p.str("search"))
		if p.has("search") && c.Search == "" {
			return c, usageErr(syn, "--search needs some text")
		}
		if c.Folder != "" {
			if err := checkLibraryID(syn, c.Folder); err != nil {
				return c, err
			}
			if c.View == "favorites" || c.View == "trash" {
				return c, usageErr(syn, "--folder cannot be used with --view %s", c.View)
			}
		}
		if c.Search != "" && (c.View == "favorites" || c.View == "trash") {
			return c, usageErr(syn, "--search cannot be used with --view %s", c.View)
		}
		c.Limit, c.All, err = listLimit(syn, p)
		return c, err
	case "folders":
		if err := exact(0); err != nil {
			return c, err
		}
		c.Parent = p.str("parent")
		if c.Parent != "" {
			err = checkLibraryID(syn, c.Parent)
		}
		return c, err
	case "usage":
		return c, exact(0)
	case "mkdir":
		c.Name = strings.TrimSpace(strings.Join(p.pos, " "))
		if c.Name == "" {
			return c, usageErr(syn, "a folder needs a name")
		}
		if strings.ContainsAny(c.Name, "/\\") {
			return c, usageErr(syn, "a folder name cannot hold a slash")
		}
		c.Parent = p.str("parent")
		if c.Parent != "" {
			err = checkLibraryID(syn, c.Parent)
		}
		return c, err
	case "upload":
		if err := need(1, "the files to upload"); err != nil {
			return c, err
		}
		c.Paths = p.pos
		return c, nil
	}
	// The rest start with one or more Library ids.
	if err := need(1, "an id (gpttui library list shows them)"); err != nil {
		return c, err
	}
	switch sub {
	case "trash":
		c.IDs = dedupe(p.pos)
	case "rename":
		if err := need(2, "the new name"); err != nil {
			return c, err
		}
		if err := exact(2); err != nil {
			return c, err
		}
		c.IDs, c.Name = p.pos[:1], strings.TrimSpace(p.pos[1])
		if c.Name == "" || strings.ContainsAny(c.Name, "/\\") {
			return c, usageErr(syn, "a file name cannot be empty or hold a slash")
		}
	case "move":
		if err := need(2, "the target folder id"); err != nil {
			return c, err
		}
		if err := exact(2); err != nil {
			return c, err
		}
		c.IDs, c.Folder = p.pos[:1], p.pos[1]
		if err := checkLibraryID(syn, c.Folder); err != nil {
			return c, err
		}
	default:
		if err := exact(1); err != nil {
			return c, err
		}
		c.IDs = p.pos[:1]
	}
	for _, id := range c.IDs {
		if sub == "unfavorite" && favoriteIDRE.MatchString(id) {
			continue // the mark's own id, as "favorite" prints it
		}
		if err := checkLibraryID(syn, id); err != nil {
			return c, err
		}
	}
	switch sub {
	case "forever":
		if !p.has("yes") {
			return c, usageErr(syn, "this deletes the file %s for good, it cannot be restored: add --yes to confirm", c.ID())
		}
	case "rmdir":
		if !p.has("yes") {
			return c, usageErr(syn, "this deletes the folder %s with every file and subfolder in it, for good: add --yes to confirm", c.ID())
		}
	case "download":
		c.Out = p.str("out")
		if p.has("out") && c.Out == "" {
			return c, usageErr(syn, "--out needs a folder")
		}
	}
	return c, nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// libraryLister is what the lookups need; the engine is one.
type libraryLister interface {
	Library(q engine.LibraryQuery) ([]engine.LibraryItem, string, error)
}

// trashWait is how long to wait between looks at the Trash: ChatGPT's list
// takes a few seconds to show a file that was just trashed.
var trashWait = 2 * time.Second

// findInTrash is findLibraryItems over the Trash, looking again a few times
// when an item is not there yet.
func findInTrash(l libraryLister, ids []string, where string) ([]engine.LibraryItem, error) {
	var its []engine.LibraryItem
	var err error
	for try := 0; try < 4; try++ {
		if try > 0 {
			time.Sleep(trashWait)
		}
		if its, err = findLibraryItems(l, queriesTrash, ids, where); err == nil || !strings.HasPrefix(err.Error(), "not found") {
			return its, err
		}
	}
	return its, err
}

// findLibraryItems finds the items for ids (a Library id or a file id each)
// by walking the listings in queries, page by page, until every id is
// found. It returns them in the order of ids, or an error that names the
// ones it did not find. The Library has no "get one" request, so this is
// how the commands that need a file's FileID, ParentID, Name or FavoriteID
// get them.
func findLibraryItems(l libraryLister, queries []engine.LibraryQuery, ids []string, where string) ([]engine.LibraryItem, error) {
	found := map[string]engine.LibraryItem{}
	missing := func() bool {
		for _, id := range ids {
			if _, ok := found[id]; !ok {
				return true
			}
		}
		return false
	}
walk:
	for _, q := range queries {
		cursor := ""
		for page := 0; page < maxPages && missing(); page++ {
			q.Cursor = cursor
			items, next, err := l.Library(q)
			if err != nil {
				return nil, err
			}
			for _, it := range items {
				for _, id := range ids {
					if _, ok := found[id]; !ok && (it.ID == id || (it.FileID != "" && it.FileID == id)) {
						found[id] = it
					}
				}
			}
			if next == "" || next == cursor || len(items) == 0 {
				break
			}
			cursor = next
		}
		if !missing() {
			break walk
		}
	}
	out := make([]engine.LibraryItem, 0, len(ids))
	var lost []string
	for _, id := range ids {
		if it, ok := found[id]; ok {
			out = append(out, it)
		} else {
			lost = append(lost, id)
		}
	}
	if len(lost) > 0 {
		return nil, fmt.Errorf("not found %s: %s", where, strings.Join(lost, ", "))
	}
	return out, nil
}

// Where each lookup walks: a file can be in any folder, and the flat
// listings by source reach all of them.
var (
	queriesAnywhere = []engine.LibraryQuery{{Source: "uploaded"}, {Source: "generated"}}
	queriesTrash    = []engine.LibraryQuery{{Trash: true}}
	queriesFavs     = []engine.LibraryQuery{{Favorites: true}}
)

func formatLibraryLine(it engine.LibraryItem) string {
	when := it.Updated
	if when.IsZero() {
		when = it.Created
	}
	kind := it.Kind
	if kind == "" {
		kind = "file"
	}
	return strings.Join([]string{it.ID, formatDate(when), it.Name, kind, strconv.FormatInt(it.Size, 10)}, "\t")
}

// formatLibraryUsage is "key<TAB>value" lines, then one line per file type
// (type, bytes, count), sorted by type.
func formatLibraryUsage(u engine.LibraryUsage) string {
	var b strings.Builder
	fmt.Fprintf(&b, "plan\t%s\nused_bytes\t%d\nlimit_bytes\t%d\nuploaded_bytes\t%d\ngenerated_bytes\t%d\n", u.Plan, u.UsedBytes, u.LimitBytes, u.Uploaded, u.Generated)
	types := make([]string, 0, len(u.ByType))
	for t := range u.ByType {
		types = append(types, t)
	}
	sort.Strings(types)
	for _, t := range types {
		fmt.Fprintf(&b, "type\t%s\t%d\t%d\n", t, u.ByType[t].Bytes, u.ByType[t].Count)
	}
	return b.String()
}

// downloadName is a safe file name for an item: no folders, never empty.
func downloadName(it engine.LibraryItem) string {
	n := filepath.Base(strings.ReplaceAll(strings.TrimSpace(it.Name), "\\", "/"))
	if n == "." || n == ".." || n == "/" || n == "" {
		n = it.FileID
	}
	if n == "" {
		n = it.ID
	}
	return n
}

// numberedName is name for n == 0, else "stem (n).ext".
func numberedName(name string, n int) string {
	if n == 0 {
		return name
	}
	ext := filepath.Ext(name)
	return fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), n, ext)
}

// writeNew writes data to dir/name, or to the first "name (N)" that does
// not exist yet; it never overwrites. It returns the path used.
func writeNew(dir, name string, data []byte) (string, error) {
	for n := 0; n < 1000; n++ {
		path := filepath.Join(dir, numberedName(name, n))
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if _, err := f.Write(data); err != nil {
			f.Close()
			os.Remove(path)
			return "", err
		}
		return path, f.Close()
	}
	return "", fmt.Errorf("too many files named %s in %s", name, dir)
}

// library is "gpttui library ...".
func library(args []string) {
	c, err := parseLibrary(args)
	if err != nil {
		exitFor(err)
	}
	if c.Help {
		fmt.Print(libraryUsage)
		return
	}
	withEngine(func(e *engine.Engine) error { return runLibrary(e, c) })
}

func runLibrary(e *engine.Engine, c libraryCmd) error {
	switch c.Action {
	case "list":
		q := libraryViews[c.View]
		q.Folder, q.Search = c.Folder, c.Search
		items, err := collect(func(cur string) ([]engine.LibraryItem, string, error) {
			q.Cursor = cur
			return e.Library(q)
		}, c.Limit, c.All)
		if err != nil {
			return err
		}
		return printItems(items, c.JSON)
	case "folders":
		items, err := e.LibraryFolders(c.Parent)
		if err != nil {
			return err
		}
		return printItems(items, c.JSON)
	case "usage":
		u, err := e.LibraryUsage()
		if err != nil {
			return err
		}
		if c.JSON {
			return printJSON(u)
		}
		fmt.Print(formatLibraryUsage(u))
	case "mkdir":
		f, err := e.CreateLibraryFolder(c.Name, c.Parent)
		if err != nil {
			return err
		}
		if c.JSON {
			return printJSON(f)
		}
		fmt.Println(f.ID)
	case "rename":
		return e.RenameLibraryFile(c.ID(), c.Name)
	case "move":
		return e.MoveLibraryFile(c.ID(), c.Folder)
	case "favorite":
		fav, err := e.FavoriteLibraryFile(c.ID())
		if err != nil {
			return err
		}
		if c.JSON {
			return printJSON(map[string]string{"id": c.ID(), "favorite_id": fav})
		}
		fmt.Println(fav)
	case "unfavorite":
		if favoriteIDRE.MatchString(c.ID()) {
			return e.UnfavoriteLibraryFile(c.ID())
		}
		its, err := findLibraryItems(e, queriesFavs, c.IDs, "in the favorites")
		if err != nil {
			return err
		}
		if its[0].FavoriteID == "" {
			return fmt.Errorf("ChatGPT gave no favorite id for %s", c.ID())
		}
		return e.UnfavoriteLibraryFile(its[0].FavoriteID)
	case "trash":
		its, err := findLibraryItems(e, queriesAnywhere, c.IDs, "in the Library")
		if err != nil {
			return err
		}
		if err := e.TrashLibraryFiles(its); err != nil {
			return err
		}
		for _, it := range its {
			fmt.Printf("trashed %s (%s), kept 30 days in the Trash\n", it.Name, it.ID)
		}
	case "restore":
		its, err := findInTrash(e, c.IDs, "in the Trash")
		if err != nil {
			return err
		}
		if err := e.RestoreLibraryFile(its[0].ID); err != nil {
			return err
		}
		fmt.Printf("restored %s (%s)\n", its[0].Name, its[0].ID)
	case "forever":
		its, err := findInTrash(e, c.IDs, "in the Trash (only trashed files can be deleted for good)")
		if err != nil {
			return err
		}
		if err := e.DeleteLibraryFileForever(its[0]); err != nil {
			return err
		}
		fmt.Printf("deleted %s (%s) for good\n", its[0].Name, its[0].ID)
	case "rmdir":
		if err := e.DeleteLibraryFolder(c.ID()); err != nil {
			return err
		}
		fmt.Printf("deleted folder %s with everything in it, for good\n", c.ID())
	case "upload":
		for _, path := range c.Paths {
			fileID, err := e.UploadToLibrary(path)
			if err != nil {
				return err
			}
			fmt.Printf("uploaded %s\t%s\n", path, fileID)
		}
	case "download":
		return runDownload(e, c)
	}
	return nil
}

func printItems(items []engine.LibraryItem, asJSON bool) error {
	if asJSON {
		if items == nil {
			items = []engine.LibraryItem{}
		}
		return printJSON(items)
	}
	for _, it := range items {
		fmt.Println(formatLibraryLine(it))
	}
	return nil
}

// runDownload writes one file. A file id (file_...) is fetched as it is; a
// Library id is looked up first, for the name and the size.
func runDownload(e *engine.Engine, c libraryCmd) error {
	it := engine.LibraryItem{FileID: c.ID()}
	if !strings.HasPrefix(c.ID(), "file_") && !strings.HasPrefix(c.ID(), "file-") {
		its, err := findLibraryItems(e, queriesAnywhere, c.IDs, "in the Library")
		if err != nil {
			return err
		}
		it = its[0]
	}
	if it.IsFolder() || it.FileID == "" {
		return fmt.Errorf("%s is not a file that can be downloaded", c.ID())
	}
	if it.Size > maxDownload {
		return fmt.Errorf("%s is %d MB: files over %d MB are not downloaded", it.Name, it.Size>>20, maxDownload>>20)
	}
	dir := c.Out
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := e.DownloadLibraryFile(it.FileID)
	if err != nil {
		return err
	}
	if len(data) > maxDownload {
		return fmt.Errorf("the file is over %d MB: not saved", maxDownload>>20)
	}
	path, err := writeNew(dir, downloadName(it), data)
	if err != nil {
		return err
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if c.JSON {
		return printJSON(map[string]any{"path": path, "bytes": len(data)})
	}
	fmt.Println(path)
	return nil
}
