// Package listcache keeps the conversation list on disk, so the window
// and "gpttui list" can show it at once and ask ChatGPT's rate-limited
// list endpoint as seldom as possible.
package listcache

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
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

// Merge puts a freshly read first page in front of what was known. A full
// page says there may be more, so older items it does not reach stay; an
// item that is newer than the page's oldest entry yet missing from it is
// gone from ChatGPT (deleted there) and is dropped. A page that is not
// full is the whole list.
func Merge[T any](old, page []T, id func(T) string, updated func(T) time.Time, full bool) []T {
	out := append([]T{}, page...)
	if !full {
		return out
	}
	seen := map[string]bool{}
	var oldest time.Time
	for _, it := range page {
		seen[id(it)] = true
		if u := updated(it); !u.IsZero() && (oldest.IsZero() || u.Before(oldest)) {
			oldest = u
		}
	}
	for _, it := range old {
		if seen[id(it)] {
			continue
		}
		if u := updated(it); !oldest.IsZero() && !u.IsZero() && !u.Before(oldest) {
			continue // inside the page's range, not in it: deleted
		}
		out = append(out, it)
	}
	return out
}

// MergeTop is Merge for the saved items.
func MergeTop(old, page []Item, full bool) []Item {
	return Merge(old, page, func(it Item) string { return it.ID }, func(it Item) time.Time { return it.Updated }, full)
}

// LoadPins reads the ids pinned in gpttui itself; ChatGPT limits its own
// pins, these have no limit. A missing file is no pins.
func LoadPins(path string) map[string]bool {
	pins := map[string]bool{}
	b, err := os.ReadFile(path)
	if err != nil {
		return pins
	}
	var ids []string
	if json.Unmarshal(b, &ids) != nil {
		return pins
	}
	for _, id := range ids {
		pins[id] = true
	}
	return pins
}

// SavePins writes the pinned ids (sorted) in one step.
func SavePins(path string, pins map[string]bool) error {
	ids := []string{}
	for id, on := range pins {
		if on {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	b, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pins-*")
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
