package books

import (
	"context"
	"fmt"
	"net/mail"
	"strings"
	"time"
)

// olState is one Service's Open Library client state: the rate limiter,
// the negative cache and the metrics. Open Library limits the whole
// process (by IP and User-Agent), so a process builds one Service and
// shares it between the web UI and the API.
type olState struct {
	now     func() time.Time
	limiter *limiter
	misses  *negCache
	metrics *metrics
}

func newState(interval time.Duration, now func() time.Time, sleep func(context.Context, time.Duration) error) *olState {
	return &olState{
		now:     now,
		limiter: newLimiter(interval, now, sleep),
		misses:  newNegCache(negCacheTTL, negCacheMax, now),
		metrics: newMetrics(),
	}
}

// intervalFor is Open Library's published limit for a client with or
// without a contact email.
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

// userAgentFor is UserAgent with the contact email, if there is one.
func userAgentFor(contact string) string {
	if contact == "" {
		return UserAgent
	}
	return strings.TrimSuffix(UserAgent, ")") + "; contact: " + contact + ")"
}
