// Package listcache keeps the conversation list on disk, so the window
// and "gpttui list" can show it at once and ask ChatGPT's rate-limited
// list endpoint as seldom as possible.
package listcache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Gap is the least time between two list requests: ChatGPT answers HTTP
// 429 to a list asked often, and its limit is not published.
const Gap = 60 * time.Second

// Item is one conversation of the list.
type Item struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Updated time.Time `json:"updated"`
	Pinned  bool      `json:"pinned,omitempty"`
}

// File is what is saved. Fetched is when the list was last read from
// ChatGPT (local changes do not move it); More says the last page read was
// full, so there may be more.
type File struct {
	Fetched time.Time `json:"fetched"`
	More    bool      `json:"more,omitempty"`
	Items   []Item    `json:"items"`
}

// Fresh says the list was read from ChatGPT less than Gap ago.
func (f File) Fresh(now time.Time) bool {
	return !f.Fetched.IsZero() && now.Sub(f.Fetched) < Gap
}

// Load reads the file at path; a missing file is an empty list and an error.
func Load(path string) (File, error) {
	var f File
	b, err := os.ReadFile(path)
	if err != nil {
		return File{}, err
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return File{}, err
	}
	return f, nil
}

// Save writes f to path (0600) in one step: a reader never sees half a file.
func Save(path string, f File) error {
	if f.Items == nil {
		f.Items = []Item{}
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".conversations-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// MergeTop puts a freshly read first page in front of what was known: the
// page replaces the top, older items it does not hold stay after it.
func MergeTop(old, page []Item) []Item {
	seen := map[string]bool{}
	out := append([]Item{}, page...)
	for _, it := range page {
		seen[it.ID] = true
	}
	if len(old) > len(page) {
		for _, it := range old[len(page):] {
			if !seen[it.ID] {
				out = append(out, it)
			}
		}
	}
	return out
}
