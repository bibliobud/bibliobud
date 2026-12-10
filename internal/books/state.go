package books

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"sync"
	"time"
)

// olState is what every Service talking to one Open Library base URL
// shares: the rate limiter, the negative cache and the metrics. The web
// UI and the API each build a Service, but Open Library limits the whole
// process (by IP and User-Agent), so they must share one budget.
type olState struct {
	fixedInterval bool // set by Options.RequestInterval; SetContact leaves it
	now           func() time.Time
	limiter       *limiter
	misses        *negCache
	metrics       *metrics
}

func newState(interval time.Duration, now func() time.Time, sleep func(context.Context, time.Duration) error) *olState {
	return &olState{
		now:     now,
		limiter: newLimiter(interval, now, sleep),
		misses:  newNegCache(negCacheTTL, negCacheMax, now),
		metrics: newMetrics(),
	}
}

var (
	registryMu sync.Mutex
	registry   = map[string]*olState{} // by base URL
	contact    string                  // guarded by registryMu
)

// stateFor returns the shared state for base, creating it on first use.
// A non-zero interval replaces Open Library's limit for that base; the
// first Service for a base decides.
func stateFor(base string, interval time.Duration) *olState {
	publishExpvar()
	registryMu.Lock()
	defer registryMu.Unlock()
	st := registry[base]
	if st == nil {
		if interval > 0 {
			st = newState(interval, time.Now, sleepCtx)
			st.fixedInterval = true
		} else {
			st = newState(intervalFor(contact), time.Now, sleepCtx)
		}
		registry[base] = st
	}
	return st
}

func intervalFor(contact string) time.Duration {
	if contact != "" {
		return identifiedInterval
	}
	return anonymousInterval
}

// ValidateContact checks a contact email for the Open Library User-Agent:
// empty, or a bare address such as admin@example.org.
func ValidateContact(addr string) error {
	if addr == "" {
		return nil
	}
	a, err := mail.ParseAddress(addr)
	if err != nil || a.Name != "" || a.Address != addr || strings.ContainsAny(addr, "()\\\"; \t\r\n") {
		return fmt.Errorf("%q is not a bare email address such as admin@example.org", addr)
	}
	return nil
}

// SetContact sets the contact email sent to Open Library in the
// User-Agent, or clears it with "". Open Library allows identified
// clients three requests a second instead of one, so this also raises
// the rate limit. It names whoever runs this server, so it is opt-in.
func SetContact(addr string) error {
	if err := ValidateContact(addr); err != nil {
		return err
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	contact = addr
	for _, st := range registry {
		if !st.fixedInterval {
			st.limiter.setInterval(intervalFor(addr))
		}
	}
	return nil
}

// userAgent is UserAgent with the contact email, if one is set.
func userAgent() string {
	registryMu.Lock()
	c := contact
	registryMu.Unlock()
	if c == "" {
		return UserAgent
	}
	return strings.TrimSuffix(UserAgent, ")") + "; contact: " + c + ")"
}
