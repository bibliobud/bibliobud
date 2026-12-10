package books

import (
	"errors"
	"expvar"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

// Open Library endpoints, as metric labels.
const (
	endpointBooks  = "books"  // /api/books (ISBN lookup)
	endpointSearch = "search" // /search.json
)

// Request outcomes, as metric labels.
const (
	outcomeOK             = "ok"
	outcomeNotFound       = "not_found"
	outcomeUnavailable    = "unavailable"
	outcomeRateLimited    = "rate_limited"     // refused by our limiter, or 429
	outcomeCachedNotFound = "cached_not_found" // answered by the negative cache
)

// LatencyBounds are the upper bounds of the latency histogram buckets.
// One more bucket counts everything slower.
var LatencyBounds = []time.Duration{
	100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond,
	time.Second, 2500 * time.Millisecond, 5 * time.Second,
}

// Snapshot is a copy of one Open Library client's counters since the
// process started.
type Snapshot struct {
	// Requests counts calls by "<endpoint>.<outcome>", such as "books.ok"
	// or "search.rate_limited".
	Requests map[string]int64 `json:"requests"`
	// Latency is the time Open Library took to answer, by endpoint. It
	// covers only requests that were sent.
	Latency map[string]Durations `json:"latency"`
	// LimiterWait is the time requests queued in the rate limiter.
	LimiterWait Durations `json:"limiter_wait"`
}

// Durations summarises a set of durations.
type Durations struct {
	Count   int64   `json:"count"`
	TotalMS float64 `json:"total_ms"`
	MaxMS   float64 `json:"max_ms"`
	// Buckets counts durations by "le_<bound>" for each of LatencyBounds,
	// plus "gt_<last bound>".
	Buckets map[string]int64 `json:"buckets"`
}

type durStats struct {
	count      int64
	total, max time.Duration
	buckets    []int64 // len(LatencyBounds)+1
}

func (s *durStats) observe(d time.Duration) {
	if s.buckets == nil {
		s.buckets = make([]int64, len(LatencyBounds)+1)
	}
	s.count++
	s.total += d
	s.max = max(s.max, d)
	i, _ := slices.BinarySearch(LatencyBounds, d)
	s.buckets[i]++
}

func (s *durStats) snapshot() Durations {
	out := Durations{
		Count:   s.count,
		TotalMS: float64(s.total) / float64(time.Millisecond),
		MaxMS:   float64(s.max) / float64(time.Millisecond),
		Buckets: map[string]int64{},
	}
	for i, n := range s.buckets {
		if i < len(LatencyBounds) {
			out.Buckets["le_"+LatencyBounds[i].String()] = n
		} else {
			out.Buckets["gt_"+LatencyBounds[len(LatencyBounds)-1].String()] = n
		}
	}
	return out
}

// metrics holds one Open Library client's counters.
type metrics struct {
	mu       sync.Mutex
	requests map[string]int64
	latency  map[string]*durStats
	wait     durStats
	logged   int64 // total requests at the last LogStats
}

func newMetrics() *metrics {
	return &metrics{requests: map[string]int64{}, latency: map[string]*durStats{}}
}

// outcome classifies the result of an Open Library call.
func outcome(err error) string {
	switch {
	case err == nil:
		return outcomeOK
	case isRateLimited(err):
		return outcomeRateLimited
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
	s := m.latency[endpoint]
	if s == nil {
		s = &durStats{}
		m.latency[endpoint] = s
	}
	s.observe(d)
}

func (m *metrics) observeWait(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.wait.observe(d)
}

func (m *metrics) snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Snapshot{Requests: maps.Clone(m.requests), Latency: map[string]Durations{}, LimiterWait: m.wait.snapshot()}
	for ep, d := range m.latency {
		s.Latency[ep] = d.snapshot()
	}
	return s
}

// total counts calls that reached the limiter: everything except
// negative-cache hits, which send nothing.
func (s Snapshot) total() int64 {
	var n int64
	for k, c := range s.Requests {
		if !strings.HasSuffix(k, "."+outcomeCachedNotFound) {
			n += c
		}
	}
	return n
}

// OpenLibraryStats returns the counters of the Open Library client this
// Service uses. Services with the same Open Library URL share a client.
func (s *Service) OpenLibraryStats() Snapshot { return s.ol.state.metrics.snapshot() }

// LogStats logs one summary line for each Open Library client that made
// requests since the last call. The counts are totals since start.
func LogStats(logger *slog.Logger) {
	registryMu.Lock()
	bases := slices.Sorted(maps.Keys(registry))
	states := make([]*olState, len(bases))
	for i, b := range bases {
		states[i] = registry[b]
	}
	registryMu.Unlock()

	for i, st := range states {
		snap := st.metrics.snapshot()
		total := snap.total()
		st.metrics.mu.Lock()
		changed := total != st.metrics.logged
		st.metrics.logged = total
		st.metrics.mu.Unlock()
		if !changed {
			continue
		}
		attrs := []any{"base", bases[i], "total", total}
		for _, k := range slices.Sorted(maps.Keys(snap.Requests)) {
			attrs = append(attrs, k, snap.Requests[k])
		}
		for _, ep := range slices.Sorted(maps.Keys(snap.Latency)) {
			d := snap.Latency[ep]
			attrs = append(attrs,
				ep+".latency_avg_ms", int64(d.TotalMS/float64(max(d.Count, 1))),
				ep+".latency_max_ms", int64(d.MaxMS))
		}
		attrs = append(attrs, "limiter_wait_max_ms", int64(snap.LimiterWait.MaxMS))
		logger.Info("open library traffic since start", attrs...)
	}
}

var publishOnce sync.Once

// publishExpvar exposes every client's Snapshot as the expvar
// "openlibrary", keyed by base URL. The server doesn't serve /debug/vars;
// this keeps the values ready for an exporter. Importing expvar registers
// /debug/vars (with cmdline and memstats) on http.DefaultServeMux, so the
// server must never serve DefaultServeMux.
func publishExpvar() {
	publishOnce.Do(func() {
		expvar.Publish("openlibrary", expvar.Func(func() any {
			registryMu.Lock()
			defer registryMu.Unlock()
			out := make(map[string]Snapshot, len(registry))
			for base, st := range registry {
				out[base] = st.metrics.snapshot()
			}
			return out
		}))
	})
}
