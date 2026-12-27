package auth

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bibliobud/bibliobud/internal/realip"
)

// Password-guessing limits. Each is a token bucket: Burst attempts at
// once, then one more every Refill.
const (
	// Per client address, charged on every login attempt.
	clientBurst  = 20
	clientRefill = 6 * time.Second
	// Per login name (and per user for password changes), charged only on
	// a wrong password. About 2,880 guesses a day against one account.
	loginBurst  = 20
	loginRefill = 30 * time.Second
	// maxBuckets bounds each table. Buckets that have refilled are swept
	// away; if the table is still full, a new key replaces another
	// (see replaceFullest).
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

// tokensAt is b's balance at now, at most the burst. A now before b.last
// (a caller's clock read earlier) adds nothing.
func (bs *buckets) tokensAt(b *bucket, now time.Time) float64 {
	elapsed := max(0, now.Sub(b.last))
	return math.Min(bs.burst, b.tokens+float64(elapsed)/float64(bs.refill))
}

// untilToken is how long a balance of t (< 1) takes to reach one token,
// rounded to the millisecond to hide float error; never 0.
func (bs *buckets) untilToken(t float64) time.Duration {
	return max(time.Millisecond, time.Duration((1-t)*float64(bs.refill)).Round(time.Millisecond))
}

// reserve spends one of key's tokens and returns 0, or, if it has none,
// spends nothing and returns how long until it will have one. Checking
// and spending under one lock means concurrent requests can't all pass
// on the last token. A key not in the table is never refused.
func (bs *buckets) reserve(key string, now time.Time) time.Duration {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	bs.sweep(now)
	b := bs.m[key]
	if b == nil {
		tokens := bs.burst
		if len(bs.m) >= maxBuckets {
			tokens = bs.replaceFullest(now)
		}
		b = &bucket{tokens: tokens, last: now}
		bs.m[key] = b
	}
	t := bs.tokensAt(b, now)
	if now.After(b.last) {
		b.last = now
	}
	b.tokens = t
	if t < 1 {
		return bs.untilToken(t)
	}
	b.tokens--
	return 0
}

// replaceFullest makes room in a full table: it drops the bucket with the
// most tokens and returns the tokens the new key starts with. bs.mu must
// be held.
//
// The new key takes over the dropped bucket's tokens. With a fresh burst
// instead, an attacker could push out the login they are guessing at by
// trying other names, and get all its guesses back. This way a login
// returns with no more tokens than it would have had by staying.
//
// The exception is that a new key always gets at least one token, so
// filling the table can't lock anyone out.
func (bs *buckets) replaceFullest(now time.Time) float64 {
	var fullest string
	most := -1.0
	for k, b := range bs.m {
		if t := bs.tokensAt(b, now); t > most {
			fullest, most = k, t
		}
	}
	delete(bs.m, fullest)
	return max(1, most)
}

// wait reports how long until key has a token, spending nothing: 0 if it
// has one now or isn't tracked.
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
	return bs.untilToken(t)
}

// refund gives back a token reserve spent, for an attempt that turned
// out not to count.
func (bs *buckets) refund(key string) {
	bs.mu.Lock()
	defer bs.mu.Unlock()
	if b := bs.m[key]; b != nil {
		b.tokens = math.Min(bs.burst, b.tokens+1)
	}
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

// loginKey is the per-login bucket key: a hash of the login as it is
// looked up, so "Ada" and " ada " share one and a huge login costs no
// more memory than a short one. Unknown logins get buckets too, so a 429
// doesn't reveal whether an account exists.
func loginKey(login string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(login))))
	return string(sum[:])
}

// ClientAddr is the key for r's per-client login limit: the client's IP
// address as realip.From resolves it (behind a trusted proxy, from
// X-Forwarded-For), with IPv6 grouped by /64 (one host usually owns a
// whole /64). It is "" if there is no IP address, and "" means no
// per-client limit.
func ClientAddr(r *http.Request) string {
	ip := realip.From(r).Addr
	if !ip.IsValid() {
		return ""
	}
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
}
