package books

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	if _, err := l.acquire(ctx); !errors.Is(err, ErrBusy) || !errors.Is(err, ErrUnavailable) {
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
	if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrBusy) {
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
	if _, err := l.acquire(ctx); !errors.Is(err, ErrBusy) {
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

// newTestClient returns a client on clock whose requests go to handler,
// one second apart.
func newTestClient(t *testing.T, clock *fakeClock, handler http.HandlerFunc) *openLibrary {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return newOpenLibrary(Options{OpenLibraryURL: srv.URL, HTTPClient: srv.Client(), RequestInterval: time.Second},
		clock.now, clock.sleep)
}

// TestAnswers checks what each kind of answer from Open Library leads to:
// the error, the outcome counted, and how long we stop asking.
func TestAnswers(t *testing.T) {
	for _, tt := range []struct {
		name       string
		status     int
		retryAfter string
		wantErr    error // nil, or matched with errors.Is
		outcome    string
		backoff    time.Duration
	}{
		{"ok", http.StatusOK, "", nil, outcomeOK, 0},
		{"500", http.StatusInternalServerError, "", ErrUnavailable, outcomeUnavailable, 0},
		{"503", http.StatusServiceUnavailable, "", ErrBusy, outcomeBusy, 0},
		{"503 with Retry-After", http.StatusServiceUnavailable, "5", ErrBusy, outcomeBusy, 5 * time.Second},
		{"429 with Retry-After", http.StatusTooManyRequests, "30", ErrBusy, outcomeBusy, 30 * time.Second},
		{"429 without Retry-After", http.StatusTooManyRequests, "", ErrBusy, outcomeBusy, defaultBackoff},
		{"429 with Retry-After 0", http.StatusTooManyRequests, "0", ErrBusy, outcomeBusy, defaultBackoff},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clock := newFakeClock()
			var hits atomic.Int64
			o := newTestClient(t, clock, func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if tt.retryAfter != "" {
					w.Header().Set("Retry-After", tt.retryAfter)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{}`))
			})
			search := func() error { _, err := o.search(t.Context(), endpointSearch, "fox", 5); return err }

			if err := search(); !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if n := o.metrics.requests["search."+tt.outcome]; n != 1 {
				t.Errorf("counted %v, want one search.%s", o.metrics.requests, tt.outcome)
			}
			if tt.backoff > 0 {
				clock.advance(tt.backoff - time.Nanosecond)
				if err := search(); !errors.Is(err, ErrBusy) || hits.Load() != 1 {
					t.Errorf("just before the backoff ends: err = %v, %d requests sent; want 1", err, hits.Load())
				}
				clock.advance(time.Nanosecond)
			}
			if err := search(); !errors.Is(err, tt.wantErr) || hits.Load() != 2 {
				t.Errorf("next search: err = %v, %d requests sent; want 2", err, hits.Load())
			}
			// Without a backoff, the second search waited its turn.
			if tt.backoff == 0 && o.metrics.maxWait != time.Second {
				t.Errorf("recorded wait = %v, want 1s", o.metrics.maxWait)
			}
		})
	}
}

func TestUnknownISBNAskedOnce(t *testing.T) {
	var hits atomic.Int64
	o := newTestClient(t, newFakeClock(), func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`[]`))
	})
	for range 2 {
		if _, err := o.edition(t.Context(), "9780306406157"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("edition err = %v", err)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("%d requests sent, want 1", hits.Load())
	}
	if want := map[string]int64{"books.not_found": 1, "books.cached_not_found": 1}; !maps.Equal(o.metrics.requests, want) {
		t.Errorf("counted %v, want %v", o.metrics.requests, want)
	}
}

func TestMetricsSummary(t *testing.T) {
	m := newMetrics()
	m.count(endpointBooks, outcomeCachedNotFound)
	if got := m.summary(); got != nil {
		t.Errorf("summary after only a cache hit = %v, want nil", got)
	}
	for _, d := range []time.Duration{100 * time.Millisecond, 300 * time.Millisecond} {
		m.count(endpointBooks, outcomeOK)
		m.observeLatency(endpointBooks, d)
		m.observeWait(2 * d)
	}
	want := []any{"total", int64(2), "books.cached_not_found", int64(1), "books.ok", int64(2),
		"books.latency_avg_ms", int64(200), "books.latency_max_ms", int64(300), "limiter_wait_max_ms", int64(600)}
	if got := m.summary(); !slices.Equal(got, want) {
		t.Errorf("summary = %v\nwant %v", got, want)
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
		if got := s.ol.limiter.interval; got != tt.want {
			t.Errorf("%s: interval = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// roundTripper is a transport made of a function.
type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// A lookup and a search each send one request, with a time limit.
func TestOneRequestWithTimeout(t *testing.T) {
	for name, call := range map[string]func(*openLibrary) error{
		"lookup": func(o *openLibrary) error { _, err := o.edition(t.Context(), "9780306406157"); return err },
		"search": func(o *openLibrary) error { _, err := o.search(t.Context(), endpointSearch, "fox", 5); return err },
	} {
		var timeouts []time.Duration
		transport := roundTripper(func(req *http.Request) (*http.Response, error) {
			end, _ := req.Context().Deadline()
			timeouts = append(timeouts, time.Until(end))
			body := `{"docs": [], "records": {"/books/OL1M": {"details": {"details": {"title": "No author"}}}}}`
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		})
		clock := newFakeClock()
		o := newOpenLibrary(Options{HTTPClient: &http.Client{Transport: transport}}, clock.now, clock.sleep)
		if err := call(o); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if len(timeouts) != 1 || timeouts[0] <= requestTimeout-time.Second || timeouts[0] > requestTimeout {
			t.Errorf("%s: requests may take %v, want one of %v", name, timeouts, requestTimeout)
		}
	}
}

func TestWithISBN(t *testing.T) {
	for q, want := range map[string]string{
		"weyward emilia hart": "weyward emilia hart isbn:*",
		"9780306406157":       "9780306406157 isbn:*",
		`"weyward`:            `"weyward`,
		"weyward (a novel":    "weyward (a novel",
		"WHY NOT":             "WHY NOT",
		"beowulf OR":          "beowulf OR",
		"dune OR emma":        "dune OR emma",
		"dune or emma":        "dune or emma isbn:*",
		"ORLANDO woolf":       "ORLANDO woolf isbn:*",
		"fox -":               "fox -",
		"KNOT":                "KNOT isbn:*",
		"catch-22":            "catch-22 isbn:*",
	} {
		if got := withISBN(q); got != want {
			t.Errorf("withISBN(%q) = %q, want %q", q, got, want)
		}
	}
}

func TestLimiterPaused(t *testing.T) {
	clock := newFakeClock()
	l := newLimiter(time.Second, clock.now, clock.sleep)
	if l.paused() {
		t.Error("paused before any failure")
	}
	l.failed()
	clock.advance(autoPause - time.Second)
	if !l.paused() {
		t.Error("not paused just before the minute is over")
	}
	clock.advance(time.Second)
	if l.paused() {
		t.Error("still paused after a minute")
	}
	l.failed()
	l.backoff(5 * time.Minute)
	clock.advance(autoPause)
	if !l.paused() {
		t.Error("not paused, although Open Library asked for longer")
	}
}
