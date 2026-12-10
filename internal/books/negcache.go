package books

import (
	"sync"
	"time"
)

// A negative cache remembers ISBNs Open Library doesn't know, so a book
// scanned again (or a page reloaded) doesn't ask again within the TTL.
const (
	negCacheTTL = time.Hour
	negCacheMax = 1000
)

// negCache is a bounded set of keys that expire ttl after being added.
// Every entry has the same TTL, so insertion order is also expiry order
// and a FIFO queue finds both the expired and the oldest entries.
type negCache struct {
	now func() time.Time
	ttl time.Duration
	max int

	mu    sync.Mutex
	exp   map[string]time.Time
	queue []negEntry
}

type negEntry struct {
	key string
	exp time.Time
}

func newNegCache(ttl time.Duration, maxEntries int, now func() time.Time) *negCache {
	return &negCache{now: now, ttl: ttl, max: maxEntries, exp: map[string]time.Time{}}
}

// has reports whether key was added less than ttl ago.
func (c *negCache) has(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	exp, ok := c.exp[key]
	if !ok {
		return false
	}
	if !c.now().Before(exp) {
		delete(c.exp, key)
		return false
	}
	return true
}

// add remembers key for ttl, evicting expired entries and, past max, the
// oldest ones.
func (c *negCache) add(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	e := negEntry{key: key, exp: now.Add(c.ttl)}
	c.exp[key] = e.exp
	c.queue = append(c.queue, e)
	for len(c.queue) > 0 {
		front := c.queue[0]
		cur, ok := c.exp[front.key]
		switch {
		case !ok || !cur.Equal(front.exp):
			// Already deleted, or re-added later with a new expiry.
		case !now.Before(front.exp) || len(c.exp) > c.max:
			delete(c.exp, front.key)
		default:
			return
		}
		c.queue[0] = negEntry{}
		c.queue = c.queue[1:]
	}
}

func (c *negCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.exp)
}
