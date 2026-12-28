package books

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

func TestSearchKey(t *testing.T) {
	for q, want := range map[string]string{
		" Dune  Herbert ": "dune herbert",
		"dune OR emma":    "dune OR emma",
		"dune or emma":    "dune or emma",
		"Fox AND NOT Dog": "fox AND NOT dog",
	} {
		if got := searchKey(q); got != want {
			t.Errorf("searchKey(%q) = %q, want %q", q, got, want)
		}
	}
}

func TestSearchCacheForgets(t *testing.T) {
	clock := newFakeClock()
	c := newSearchCache(clock.now)
	asks := func(key string) bool {
		t.Helper()
		_, asked, err := c.get(t.Context(), key, func() ([]Result, error) { return nil, nil })
		if err != nil {
			t.Fatal(err)
		}
		return asked
	}
	if !asks("a") || asks("a") {
		t.Error("the second search asked, or the first didn't")
	}
	clock.advance(searchCacheTTL)
	if !asks("a") {
		t.Error("an old search didn't ask again")
	}
	for i := range searchCacheMax {
		asks(fmt.Sprint(i))
	}
	if len(c.entries) != searchCacheMax || len(c.keys) != searchCacheMax {
		t.Errorf("%d entries, %d keys, want %d", len(c.entries), len(c.keys), searchCacheMax)
	}
	if !asks("a") {
		t.Error("the oldest search was still remembered")
	}
}

// The same search at the same time is asked once, unless whoever asked left
// before the request was sent.
func TestSearchCacheShares(t *testing.T) {
	for name, leaves := range map[string]bool{"stays": false, "leaves": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := newSearchCache(time.Now)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				asks := 0
				ask := func() ([]Result, error) {
					asks++
					time.Sleep(time.Second)
					if leaves && asks == 1 {
						cancel()
						return nil, ErrUnavailable
					}
					return []Result{{Title: "A"}}, nil
				}
				go func() { _, _, _ = c.get(ctx, "a", ask) }()
				synctest.Wait()
				got, asked, err := c.get(t.Context(), "a", ask)
				if err != nil || len(got) != 1 || asked != leaves {
					t.Errorf("second caller: %v, asked %v, %v", got, asked, err)
				}
			})
		})
	}
	c := newSearchCache(time.Now)
	if _, _, err := c.get(t.Context(), "a", func() ([]Result, error) { return nil, ErrBusy }); !errors.Is(err, ErrBusy) || len(c.entries) != 0 {
		t.Errorf("a failure: %v, %d remembered", err, len(c.entries))
	}
}

// After a panic, the next caller asks again instead of waiting for ever.
func TestSearchCachePanic(t *testing.T) {
	c := newSearchCache(time.Now)
	func() {
		defer func() { _ = recover() }()
		_, _, _ = c.get(t.Context(), "a", func() ([]Result, error) { panic("x") })
	}()
	if _, asked, err := c.get(t.Context(), "a", func() ([]Result, error) { return nil, nil }); !asked || err != nil {
		t.Errorf("after a panic: asked %v, %v", asked, err)
	}
}
