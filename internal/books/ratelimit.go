package books

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Open Library's documented limits (openlibrary.org/developers/api): one
// request per second for anonymous clients, three for clients whose
// User-Agent carries a contact email.
const (
	anonymousInterval  = time.Second
	identifiedInterval = time.Second / 3

	// maxLimiterWait bounds how long a request queues for its turn. Past
	// that, the call fails at once and the user can enter the book by hand.
	maxLimiterWait = 2 * time.Second

	// defaultBackoff applies to a 429 without a usable Retry-After, and
	// maxBackoff caps any Retry-After so a broken header can't stop
	// lookups for hours.
	defaultBackoff = time.Minute
	maxBackoff     = 10 * time.Minute
)

// intervalFor is Open Library's published limit for a client with or
// without a contact email.
func intervalFor(contact string) time.Duration {
	if contact != "" {
		return identifiedInterval
	}
	return anonymousInterval
}

// limiter spaces requests at least interval apart (a token bucket with a
// burst of one) and honours backoffs that Open Library asks for.
type limiter struct {
	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error

	mu           sync.Mutex
	interval     time.Duration
	maxWait      time.Duration
	next         time.Time // earliest start of the next request
	blockedUntil time.Time // no requests before this
	pausedUntil  time.Time // no automatic requests before this
}

func newLimiter(interval time.Duration, now func() time.Time, sleep func(context.Context, time.Duration) error) *limiter {
	return &limiter{now: now, sleep: sleep, interval: interval, maxWait: maxLimiterWait}
}

// acquire waits for the caller's turn and returns how long it waited. It
// fails with ErrBusy, without waiting, during a backoff or when the
// turn is more than maxWait away, and with ErrUnavailable if ctx ends
// while it waits.
func (l *limiter) acquire(ctx context.Context) (time.Duration, error) {
	l.mu.Lock()
	now := l.now()
	if now.Before(l.blockedUntil) {
		until := l.blockedUntil
		l.mu.Unlock()
		return 0, fmt.Errorf("%w: backing off until %s", ErrBusy, until.Format(time.RFC3339))
	}
	slot := l.next
	if slot.Before(now) {
		slot = now
	}
	wait := slot.Sub(now)
	if wait > l.maxWait {
		l.mu.Unlock()
		return 0, fmt.Errorf("%w: next request slot is %s away", ErrBusy, wait.Round(time.Millisecond))
	}
	reserved := slot.Add(l.interval)
	l.next = reserved
	l.mu.Unlock()

	if wait > 0 {
		if err := l.sleep(ctx, wait); err != nil {
			// Give the slot back if no one has queued behind it, so an
			// abandoned wait doesn't push later callers past maxWait.
			l.mu.Lock()
			if l.next.Equal(reserved) {
				l.next = slot
			}
			l.mu.Unlock()
			return wait, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
	}
	return wait, nil
}

// autoPause is how long automatic requests stop after a failure.
const autoPause = time.Minute

// failed pauses automatic requests, because Open Library is in trouble.
func (l *limiter) failed() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.pausedUntil = l.now().Add(autoPause)
}

// paused reports whether automatic requests must wait: after a failure, or
// while Open Library asked for a backoff.
func (l *limiter) paused() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	return now.Before(l.pausedUntil) || now.Before(l.blockedUntil)
}

// backoff stops requests for d (capped at maxBackoff) from now. A longer
// backoff already in force is kept.
func (l *limiter) backoff(d time.Duration) {
	d = min(max(d, 0), maxBackoff)
	l.mu.Lock()
	defer l.mu.Unlock()
	if until := l.now().Add(d); until.After(l.blockedUntil) {
		l.blockedUntil = until
	}
}

// retryAfter parses a Retry-After header (delta-seconds or an HTTP-date)
// as a duration from now. ok is false if h is empty or malformed.
func retryAfter(h string, now time.Time) (d time.Duration, ok bool) {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0, false
	}
	if secs, err := strconv.ParseInt(h, 10, 64); err == nil {
		if secs < 0 {
			return 0, false
		}
		if secs > int64(maxBackoff/time.Second) {
			return maxBackoff, true
		}
		return time.Duration(secs) * time.Second, true
	}
	t, err := http.ParseTime(h)
	if err != nil {
		return 0, false
	}
	return max(t.Sub(now), 0), true
}

// sleepCtx sleeps for d or until ctx ends.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}
