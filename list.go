package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gitlab.com/koushamad/gpttui/engine"
	"gitlab.com/koushamad/gpttui/listcache"
)

// cachePath is the conversation list saved on disk, shared by the window
// and "gpttui list".
func cachePath() string { return filepath.Join(engine.DataDir(), "conversations.json") }

// lister is what listPage needs; the engine is one.
type lister interface {
	Conversations(offset, limit int) ([]engine.Conversation, error)
}

// listPage is every list request gpttui makes: each is logged, so how
// often the rate-limited endpoint is asked can be checked afterwards.
func listPage(e lister, offset, limit int) ([]engine.Conversation, error) {
	cs, err := e.Conversations(offset, limit)
	switch {
	case err == nil:
		logf("list request offset %d: 200", offset)
	case errors.Is(err, engine.ErrRateLimited):
		logf("list request offset %d: 429", offset)
	default:
		logf("list request offset %d: failed: %v", offset, err)
	}
	return cs, err
}

const cliListSize = 100

// cliList is "gpttui list": the saved list when it was read less than a
// minute ago, else one request (through fetch, which may start the
// browser), saved for next time. On a 429 the saved list is printed with
// a note on stderr.
func cliList(path string, now time.Time, fetch func(func(lister) error) error) ([]engine.Conversation, error) {
	cached, cacheErr := listcache.Load(path)
	if cacheErr == nil && cached.Fresh(now) {
		return fromCache(cached), nil
	}
	var page []engine.Conversation
	err := fetch(func(e lister) error {
		var err error
		page, err = listPage(e, 0, cliListSize)
		return err
	})
	if err != nil {
		if errors.Is(err, engine.ErrRateLimited) && cacheErr == nil {
			fmt.Fprintln(os.Stderr, "gpttui: ChatGPT is limiting requests; this is the saved list and may be out of date")
			return fromCache(cached), nil
		}
		return nil, err
	}
	items := make([]listcache.Item, 0, len(page))
	for _, c := range page {
		if !c.Archived {
			items = append(items, listcache.Item{ID: c.ID, Title: c.Title, Updated: c.Updated, Pinned: c.Pinned})
		}
	}
	more := len(page) >= cliListSize
	if cacheErr == nil {
		items = listcache.MergeTop(cached.Items, items, len(page) >= cliListSize)
		more = more || (len(cached.Items) > len(page) && cached.More)
	}
	if err := listcache.Save(path, listcache.File{Fetched: now, More: more, Items: items}); err != nil {
		logf("error saving the list: %v", err)
	}
	return page, nil
}

func fromCache(f listcache.File) []engine.Conversation {
	out := make([]engine.Conversation, len(f.Items))
	for i, it := range f.Items {
		out[i] = engine.Conversation{ID: it.ID, Title: it.Title, Updated: it.Updated, Pinned: it.Pinned}
	}
	return out
}
