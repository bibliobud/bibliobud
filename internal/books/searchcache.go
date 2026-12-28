package books

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

// Open Library isn't asked for the same search again within searchCacheTTL.
// At most searchCacheMax searches are remembered.
const (
	searchCacheTTL = 7 * 24 * time.Hour
	searchCacheMax = 200
)

// searchCache remembers recent searches in memory, those without results too.
type searchCache struct {
	now func() time.Time

	mu      sync.Mutex
	entries map[string]*cachedSearch
	keys    []string // oldest first
}

// cachedSearch is one search. The other fields are set before done is closed.
type cachedSearch struct {
	done      chan struct{}
	at        time.Time
	results   []Result
	err       error
	abandoned bool // whoever asked left before the request was sent
}

func newSearchCache(now func() time.Time) *searchCache {
	return &searchCache{now: now, entries: map[string]*cachedSearch{}}
}

// get returns the results for key, and calls ask only if they aren't
// remembered. Callers with the same key at the same time share one ask. A
// failure isn't remembered. The results are shared: don't change them.
func (c *searchCache) get(ctx context.Context, key string, ask func() ([]Result, error)) (_ []Result, asked bool, err error) {
	for {
		e, mine := c.entry(key)
		if mine {
			e.err = ErrUnavailable // stays if ask panics
			defer func() {
				if e.err != nil {
					c.forget(key)
				}
				close(e.done)
			}()
			e.results, e.err = ask()
			e.abandoned = e.err != nil && ctx.Err() != nil
			return e.results, true, e.err
		}
		select {
		case <-e.done:
		case <-ctx.Done():
			return nil, false, ErrUnavailable
		}
		if !e.abandoned {
			return e.results, false, e.err
		}
	}
}

// entry returns the search for key. If there is none, or it is too old, it
// starts one, and mine is true: the caller must finish it.
func (c *searchCache) entry(key string) (e *cachedSearch, mine bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if e := c.entries[key]; e != nil && now.Sub(e.at) < searchCacheTTL {
		return e, false
	}
	c.drop(key)
	if len(c.keys) >= searchCacheMax {
		c.drop(c.keys[0])
	}
	e = &cachedSearch{done: make(chan struct{}), at: now}
	c.entries[key] = e
	c.keys = append(c.keys, key)
	return e, true
}

func (c *searchCache) forget(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop(key)
}

// drop removes key. c.mu must be held.
func (c *searchCache) drop(key string) {
	delete(c.entries, key)
	c.keys = slices.DeleteFunc(c.keys, func(k string) bool { return k == key })
}

// searchKey is q without the differences that don't matter to Open Library:
// case and spaces. AND, OR and NOT only work in capitals, so they stay.
func searchKey(q string) string {
	words := strings.Fields(q)
	for i, w := range words {
		if w != "AND" && w != "OR" && w != "NOT" {
			words[i] = strings.ToLower(w)
		}
	}
	return strings.Join(words, " ")
}
