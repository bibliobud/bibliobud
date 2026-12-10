package auth

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Password-guessing limits. Each is a token bucket: Burst attempts at
// once, then one more every Refill.
const (
	// Per client address, charged on every login attempt.
	clientBurst  = 20
	clientRefill = 6 * time.Second
	// Per login name (and per user for password changes), charged only on
	// a wrong password. About 1,440 guesses a day against one account.
	loginBurst  = 10
	loginRefill = time.Minute
	// maxBuckets bounds each table. A full table stops tracking new keys
	// (fails open) rather than sharing a bucket, so filling it can't lock
	// everyone out; buckets that have refilled are swept away.
	maxBuckets = 10_000
)

// ErrTooManyAttempts means a login or password check was refused, without
// checking the password, because of too many recent attempts. Errors that
// match it are *RateLimitError.
var ErrTooManyAttempts = errors.New("too many attempts")

// RateLimitError is ErrTooManyAttempts with how long to wait.
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("too many attempts; try again in %v", e.RetryAfter.Round(time.Second))
}

func (e *RateLimitError) Unwrap() error { return ErrTooManyAttempts }

// RetryAfterSeconds formats RetryAfter for a Retry-After header: whole
// seconds, rounded up, at least 1.
func (e *RateLimitError) RetryAfterSeconds() string {
	return strconv.FormatInt(max(1, int64((e.RetryAfter+time.Second-1)/time.Second)), 10)
}

// bucket is a token bucket; tokens is as of last.
type bucket struct {
	tokens float64
	last   time.Time
}

// buckets is a table of token buckets with one burst and refill rate.
type buckets struct {
	burst  float64
	refill time.Duration

	mu        sync.Mutex
	m         map[string]*bucket
	lastSweep time.Time
}

func newBuckets(burst int, refill time.Duration) *buckets {
	return &buckets{burst: float64(burst), refill: refill, m: map[string]*bucket{}}
}

// tokensAt is b's balance at now, at most the burst.
func (bs *buckets) tokensAt(b *bucket, now time.Time) float64 {
	return math.Min(bs.burst, b.tokens+float64(now.Sub(b.last))/float64(bs.refill))
}

// wait reports how long until key has a token: 0 if it has one now.
func (bs *buckets) wait(key string, now time.Time) time.Duration {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	b := bs.m[key]
	if b == nil {
		return 0
	}
	t := bs.tokensAt(b, now)
	if t >= 1 {
		return 0
	}
	// Rounded to the millisecond to hide float error; never 0.
	return max(time.Millisecond, time.Duration((1-t)*float64(bs.refill)).Round(time.Millisecond))
}

// take spends a token of key's, if it has one.
func (bs *buckets) take(key string, now time.Time) {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	bs.sweep(now)
	b := bs.m[key]
	if b == nil {
		if len(bs.m) >= maxBuckets {
			return
		}
		b = &bucket{tokens: bs.burst, last: now}
		bs.m[key] = b
	}
	b.tokens = math.Max(0, bs.tokensAt(b, now)-1)
	b.last = now
}

// sweep drops buckets that are full again, at most once per refill
// period, so the table holds only recent attempts. bs.mu must be held.
func (bs *buckets) sweep(now time.Time) {
	if now.Sub(bs.lastSweep) < bs.refill {
		return
	}
	bs.lastSweep = now
	for k, b := range bs.m {
		if bs.tokensAt(b, now) >= bs.burst {
			delete(bs.m, k)
		}
	}
}

// throttle holds the login and password-change limits of a Service.
type throttle struct {
	client   *buckets // per client address
	login    *buckets // per login name
	password *buckets // per user, for ChangePassword
}

func newThrottle() *throttle {
	return &throttle{
		client:   newBuckets(clientBurst, clientRefill),
		login:    newBuckets(loginBurst, loginRefill),
		password: newBuckets(loginBurst, loginRefill),
	}
}

// refuse returns a *RateLimitError for the longest of waits, or nil if
// all are zero.
func refuse(waits ...time.Duration) error {
	var longest time.Duration
	for _, w := range waits {
		longest = max(longest, w)
	}
	if longest == 0 {
		return nil
	}
	return &RateLimitError{RetryAfter: longest}
}

// loginKey is the per-login bucket key: the login as it is looked up, so
// "Ada" and " ada " share one. Unknown logins get buckets too, so a 429
// doesn't reveal whether an account exists.
func loginKey(login string) string {
	return strings.ToLower(strings.TrimSpace(login))
}

// ClientAddr is the key for r's per-client login limit: the remote IP
// address, with IPv6 grouped by /64 (one host usually owns a whole /64).
// Forwarded headers are not trusted, so behind a reverse proxy every
// client shares the proxy's address and the per-login limit is what
// remains per account. It is "" if RemoteAddr isn't an IP address, and
// "" means no per-client limit.
func ClientAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return ""
	}
	ip = ip.Unmap().WithZone("")
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
}
