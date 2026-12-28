package books

import (
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// Open Library endpoints, as they appear in the log.
const (
	endpointBooks    = "books"       // /api/volumes (ISBN lookup)
	endpointSearch   = "search"      // /search.json
	endpointAuto     = "auto_search" // the same, but nobody pressed a button for it
	endpointEditions = "editions"    // /works/<id>/editions.json
)

// Request outcomes, as they appear in the log.
const (
	outcomeOK             = "ok"
	outcomeNotFound       = "not_found"
	outcomeUnavailable    = "unavailable"
	outcomeBusy           = "busy"             // refused by our limiter, or 429 or 503
	outcomeCachedNotFound = "cached_not_found" // answered by the negative cache
	outcomeKept           = "kept"             // answered from what Open Library said before
)

// latency summarises how long Open Library took to answer.
type latency struct {
	count      int64
	total, max time.Duration
}

// metrics holds one Open Library client's counters since it was built.
// They are only logged; see LogStats.
type metrics struct {
	mu       sync.Mutex
	requests map[string]int64    // by "<endpoint>.<outcome>", such as "books.ok"
	latency  map[string]*latency // by endpoint, for requests that were sent
	maxWait  time.Duration       // longest wait in the rate limiter
	logged   int64               // reachedLimiter() at the last summary
}

func newMetrics() *metrics {
	return &metrics{requests: map[string]int64{}, latency: map[string]*latency{}}
}

// outcome classifies the result of an Open Library call.
func outcome(err error) string {
	switch {
	case err == nil:
		return outcomeOK
	case errors.Is(err, ErrBusy):
		return outcomeBusy
	case errors.Is(err, ErrNotFound):
		return outcomeNotFound
	default:
		return outcomeUnavailable
	}
}

func (m *metrics) count(endpoint, outcome string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[endpoint+"."+outcome]++
}

func (m *metrics) observeLatency(endpoint string, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.latency[endpoint]
	if l == nil {
		l = &latency{}
		m.latency[endpoint] = l
	}
	l.count++
	l.total += d
	l.max = max(l.max, d)
}

func (m *metrics) observeWait(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.maxWait = max(m.maxWait, d)
}

// reachedLimiter counts every call except those answered without asking. m.mu must be held.
func (m *metrics) reachedLimiter() int64 {
	var n int64
	for k, c := range m.requests {
		if !strings.HasSuffix(k, "."+outcomeCachedNotFound) && !strings.HasSuffix(k, "."+outcomeKept) {
			n += c
		}
	}
	return n
}

// summary returns the counters as log attributes, or nil if no call has
// reached the limiter since the last summary.
func (m *metrics) summary() []any {
	m.mu.Lock()
	defer m.mu.Unlock()
	total := m.reachedLimiter()
	if total == m.logged {
		return nil
	}
	m.logged = total
	attrs := []any{"total", total}
	for _, k := range slices.Sorted(maps.Keys(m.requests)) {
		attrs = append(attrs, k, m.requests[k])
	}
	for _, ep := range slices.Sorted(maps.Keys(m.latency)) {
		l := m.latency[ep]
		attrs = append(attrs,
			ep+".latency_avg_ms", (l.total / time.Duration(l.count)).Milliseconds(),
			ep+".latency_max_ms", l.max.Milliseconds())
	}
	return append(attrs, "limiter_wait_max_ms", m.maxWait.Milliseconds())
}

// LogStats logs one summary line of Open Library traffic, if there were
// requests since the last call. The counts are totals since start.
func (s *Service) LogStats(logger *slog.Logger) {
	if attrs := s.ol.metrics.summary(); attrs != nil {
		logger.With("base", s.ol.base).Info("open library traffic since start", attrs...)
	}
}
