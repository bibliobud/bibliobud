package books

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// fakeClock is a clock whose sleep advances time instead of waiting.
type fakeClock struct {
	mu     sync.Mutex
	t      time.Time
	slept  []time.Duration
	cancel bool // sleep fails as if ctx ended
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)} }

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (c *fakeClock) sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slept = append(c.slept, d)
	if c.cancel {
		return context.Canceled
	}
	c.t = c.t.Add(d)
	return nil
}

func TestLimiterSpacing(t *testing.T) {
	c := newFakeClock()
	l := newLimiter(time.Second, c.now, c.sleep)
	ctx := context.Background()

	// Back-to-back calls are spaced exactly one interval apart.
	for i, want := range []time.Duration{0, time.Second, time.Second} {
		got, err := l.acquire(ctx)
		if err != nil || got != want {
			t.Fatalf("call %d: waited %v, %v; want %v", i, got, err, want)
		}
	}
	// After a quiet spell there is no wait.
	c.advance(5 * time.Second)
	if got, err := l.acquire(ctx); err != nil || got != 0 {
		t.Fatalf("after idle: waited %v, %v", got, err)
	}
}

func TestLimiterMaxWait(t *testing.T) {
	c := newFakeClock()
	l := newLimiter(time.Second, c.now, func(context.Context, time.Duration) error { return nil }) // sleep doesn't advance: callers queue up
	ctx := context.Background()
	for i, want := range []time.Duration{0, time.Second, 2 * time.Second} {
		if got, err := l.acquire(ctx); err != nil || got != want {
			t.Fatalf("call %d: waited %v, %v; want %v", i, got, err, want)
		}
	}
	// The next slot is 3 s away, past maxWait: refused without reserving.
	if _, err := l.acquire(ctx); !errors.Is(err, errRateLimited) || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("over max wait err = %v", err)
	}
	c.advance(time.Second)
	if got, err := l.acquire(ctx); err != nil || got != 2*time.Second {
		t.Fatalf("after refusal: waited %v, %v; want 2s", got, err)
	}
}

func TestLimiterCancel(t *testing.T) {
	c := newFakeClock()
	l := newLimiter(time.Second, c.now, c.sleep)
	if _, err := l.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.cancel = true
	_, err := l.acquire(context.Background())
	if !errors.Is(err, ErrUnavailable) || errors.Is(err, errRateLimited) {
		t.Fatalf("cancelled wait err = %v", err)
	}
	// The abandoned slot was given back: the next caller waits 1 s, not 2 s.
	c.cancel = false
	if got, err := l.acquire(context.Background()); err != nil || got != time.Second {
		t.Fatalf("after cancel: waited %v, %v; want 1s", got, err)
	}
}

func TestLimiterBackoff(t *testing.T) {
	c := newFakeClock()
	l := newLimiter(time.Second, c.now, c.sleep)
	ctx := context.Background()
	l.backoff(30 * time.Second)
	l.backoff(10 * time.Second) // a shorter one doesn't shorten it
	c.advance(29 * time.Second)
	if _, err := l.acquire(ctx); !errors.Is(err, errRateLimited) {
		t.Fatalf("during backoff err = %v", err)
	}
	c.advance(time.Second)
	if _, err := l.acquire(ctx); err != nil {
		t.Fatalf("after backoff err = %v", err)
	}

	l.backoff(24 * time.Hour) // capped
	c.advance(maxBackoff)
	if _, err := l.acquire(ctx); err != nil {
		t.Fatalf("after capped backoff err = %v", err)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		h    string
		want time.Duration
		ok   bool
	}{
		{"30", 30 * time.Second, true},
		{" 0 ", 0, true},
		{"999999999999", maxBackoff, true},
		{now.Add(90 * time.Second).Format(http.TimeFormat), 90 * time.Second, true},
		{now.Add(-time.Minute).Format(http.TimeFormat), 0, true},
		{"", 0, false},
		{"-5", 0, false},
		{"soon", 0, false},
	}
	for _, tt := range tests {
		got, ok := retryAfter(tt.h, now)
		if got != tt.want || ok != tt.ok {
			t.Errorf("retryAfter(%q) = %v, %v; want %v, %v", tt.h, got, ok, tt.want, tt.ok)
		}
	}
}

func TestNegCache(t *testing.T) {
	c := newFakeClock()
	nc := newNegCache(time.Hour, 3, c.now)
	nc.add("a")
	if !nc.has("a") || nc.has("b") {
		t.Fatal("membership wrong")
	}
	c.advance(time.Hour - time.Nanosecond)
	if !nc.has("a") {
		t.Fatal("expired early")
	}
	c.advance(time.Nanosecond)
	if nc.has("a") {
		t.Fatal("didn't expire")
	}

	// Past max, the oldest entry goes.
	for _, k := range []string{"a", "b", "c", "d"} {
		nc.add(k)
		c.advance(time.Minute)
	}
	if nc.has("a") || !nc.has("b") || !nc.has("d") || nc.len() != 3 {
		t.Fatalf("eviction wrong: len %d", nc.len())
	}
	// Adding sweeps expired entries.
	c.advance(time.Hour)
	nc.add("e")
	if nc.len() != 1 || len(nc.queue) != 1 {
		t.Fatalf("after sweep: len %d, queue %d", nc.len(), len(nc.queue))
	}
}

// TestGetOutcomes drives get against a fake server with a fake clock and
// checks the limiter, backoff, negative cache and metrics together.
func TestGetOutcomes(t *testing.T) {
	var (
		mu     sync.Mutex
		status = http.StatusOK
		header = ""
		hits   int
	)
	clock := newFakeClock()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		hits++
		clock.advance(300 * time.Millisecond) // upstream latency
		if header != "" {
			w.Header().Set("Retry-After", header)
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	st := newState(time.Second, clock.now, clock.sleep)
	o := &openLibrary{base: srv.URL, client: srv.Client(), now: clock.now, state: st}
	ctx := context.Background()
	set := func(s int, h string) { mu.Lock(); status, header = s, h; mu.Unlock() }
	search := func() error { _, err := o.search(ctx, "fox", 5); return err }

	// Unknown ISBN: one request, then the cache answers.
	for range 2 {
		if _, err := o.edition(ctx, "9780306406157"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("edition err = %v", err)
		}
	}
	if hits != 1 {
		t.Fatalf("hits = %d, want 1", hits)
	}
	// A 503 with Retry-After backs off too.
	set(http.StatusServiceUnavailable, "5")
	if err := search(); !errors.Is(err, ErrUnavailable) || errors.Is(err, errRateLimited) {
		t.Fatalf("503 err = %v", err)
	}
	set(http.StatusOK, "")
	if err := search(); !errors.Is(err, errRateLimited) {
		t.Fatalf("during 503 backoff err = %v", err)
	}
	clock.advance(5 * time.Second)
	// 429 with no Retry-After: the default backoff.
	set(http.StatusTooManyRequests, "")
	if err := search(); !errors.Is(err, errRateLimited) {
		t.Fatalf("429 err = %v", err)
	}
	set(http.StatusOK, "")
	clock.advance(defaultBackoff - time.Second)
	if err := search(); !errors.Is(err, errRateLimited) {
		t.Fatalf("before default backoff ends err = %v", err)
	}
	clock.advance(time.Second)
	if err := search(); err != nil {
		t.Fatalf("after backoff err = %v", err)
	}
	// The next call right away waits its turn on the fake clock.
	if err := search(); err != nil {
		t.Fatal(err)
	}

	s := st.metrics.snapshot()
	want := map[string]int64{
		"books.not_found": 1, "books.cached_not_found": 1,
		"search.unavailable": 1, "search.rate_limited": 3, "search.ok": 2,
	}
	for k, v := range want {
		if s.Requests[k] != v {
			t.Errorf("Requests[%q] = %d, want %d (all: %v)", k, s.Requests[k], v, s.Requests)
		}
	}
	if len(s.Requests) != len(want) {
		t.Errorf("Requests = %v", s.Requests)
	}
	lat := s.Latency[endpointSearch]
	if lat.Count != 4 || lat.MaxMS != 300 || lat.Buckets["le_500ms"] != 4 {
		t.Errorf("search latency = %+v", lat)
	}
	if s.LimiterWait.MaxMS != 700 {
		t.Errorf("limiter wait = %+v; want max 700ms (1s interval minus 300ms latency)", s.LimiterWait)
	}
}

func TestNewInterval(t *testing.T) {
	tests := []struct {
		name string
		opts Options
		want time.Duration
	}{
		{"anonymous", Options{}, anonymousInterval},
		{"contact", Options{Contact: "admin@example.org"}, identifiedInterval},
		{"explicit wins", Options{Contact: "admin@example.org", RequestInterval: time.Millisecond}, time.Millisecond},
	}
	for _, tt := range tests {
		s, err := New(nil, tt.opts)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.ol.state.limiter.interval; got != tt.want {
			t.Errorf("%s: interval = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestTooManyRequestsZeroRetryAfter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	clock := newFakeClock()
	st := newState(time.Second, clock.now, clock.sleep)
	o := &openLibrary{base: srv.URL, client: srv.Client(), now: clock.now, state: st}
	if _, err := o.search(context.Background(), "x", 5); !errors.Is(err, errRateLimited) {
		t.Fatalf("429 err = %v", err)
	}
	clock.advance(defaultBackoff - time.Second)
	if _, err := o.search(context.Background(), "x", 5); !errors.Is(err, errRateLimited) {
		t.Fatalf("Retry-After: 0 didn't back off: %v", err)
	}
}
