package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/db/dbtest"
)

func TestBuckets(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	bs := newBuckets(3, time.Minute)
	for i := range 3 {
		if w := bs.reserve("k", start); w != 0 {
			t.Fatalf("reserve %d waits %v", i+1, w)
		}
	}
	if w := bs.reserve("k", start); w != time.Minute {
		t.Fatalf("after the burst, wait = %v, want 1m", w)
	}
	if w := bs.reserve("other", start); w != 0 {
		t.Fatalf("another key waits %v", w)
	}
	if w := bs.reserve("k", start.Add(40*time.Second)); w != 20*time.Second {
		t.Fatalf("40s later, wait = %v, want 20s", w)
	}
	// A clock read earlier than the bucket's last update adds nothing
	// and takes nothing away.
	if w := bs.reserve("k", start.Add(10*time.Second)); w != 20*time.Second {
		t.Fatalf("stale clock: wait = %v, want 20s", w)
	}
	if w := bs.reserve("k", start.Add(time.Minute)); w != 0 {
		t.Fatalf("a minute later, wait = %v, want 0", w)
	}
	bs.refund("k")
	if w := bs.reserve("k", start.Add(time.Minute)); w != 0 {
		t.Fatalf("after a refund, wait = %v, want 0", w)
	}
	// Refused reserves don't go into debt.
	for range 5 {
		bs.reserve("k", start.Add(time.Minute))
	}
	if w := bs.reserve("k", start.Add(2*time.Minute)); w != 0 {
		t.Fatalf("one refill after emptying, wait = %v, want 0", w)
	}

	// Full buckets are swept away on a reserve after a refill period.
	bs.reserve("fresh", start.Add(time.Hour))
	if _, ok := bs.m["k"]; ok {
		t.Error("refilled bucket was not swept")
	}
}

// fillTable returns a table of maxBuckets keys that have each spent
// `spent` of 5 tokens at now.
func fillTable(spent int, now time.Time) *buckets {
	bs := newBuckets(5, time.Hour)
	for i := range maxBuckets {
		for range spent {
			bs.reserve("filler"+strconv.Itoa(i), now)
		}
	}
	return bs
}

// passes counts how many of n reserves of key are allowed.
func passes(bs *buckets, key string, n int, now time.Time) int {
	passed := 0
	for range n {
		if bs.reserve(key, now) == 0 {
			passed++
		}
	}
	return passed
}

// TestFullTableLimitsNewKey checks that a full table limits a new key,
// and that the new key takes over the tokens of the one it replaces.
func TestFullTableLimitsNewKey(t *testing.T) {
	now := newClock().t
	bs := fillTable(1, now)
	if got := passes(bs, "new", 10, now); got != 4 {
		t.Errorf("new key passed %d times, want 4", got)
	}
	if len(bs.m) != maxBuckets {
		t.Errorf("table has %d buckets, want %d", len(bs.m), maxBuckets)
	}
}

// TestFullTableKeepsSpentKey checks that a key that has used its burst
// isn't pushed out by many new keys.
func TestFullTableKeepsSpentKey(t *testing.T) {
	now := newClock().t
	bs := newBuckets(5, time.Hour)
	passes(bs, "ada", 5, now)
	for i := range maxBuckets + 200 {
		bs.reserve("name"+strconv.Itoa(i), now)
	}
	if w := bs.reserve("ada", now); w != time.Hour {
		t.Errorf("ada waits %v, want 1h", w)
	}
}

// TestFullTableAlternatingKeys checks that alternating guesses at one key
// with new keys gives it no extra guesses. Every other bucket has 2 of 5
// tokens left, so ada would be the fullest if it got a fresh burst.
func TestFullTableAlternatingKeys(t *testing.T) {
	now := newClock().t
	bs := fillTable(3, now)
	passed := 0
	for i := range 50 {
		passed += passes(bs, "ada", 1, now)
		bs.reserve("name"+strconv.Itoa(i), now)
	}
	if passed > 5 {
		t.Errorf("ada passed %d times, want at most its burst of 5", passed)
	}
}

// TestFullTableLocksNobodyOut checks that a new key gets an attempt even
// when every bucket is empty, and gets it back if it doesn't count.
func TestFullTableLocksNobodyOut(t *testing.T) {
	now := newClock().t
	bs := fillTable(5, now)
	for i := range 20 {
		key := "new" + strconv.Itoa(i)
		if w := bs.reserve(key, now); w != 0 {
			t.Fatalf("%s: first attempt waits %v", key, w)
		}
		bs.refund(key)
		if w := bs.reserve(key, now); w != 0 {
			t.Fatalf("%s: attempt after a refund waits %v", key, w)
		}
		if w := bs.reserve(key, now); w == 0 {
			t.Fatalf("%s: second counted attempt was allowed", key)
		}
	}
}

// TestFullTableConcurrent checks that simultaneous new keys never take
// the table past its limit.
func TestFullTableConcurrent(t *testing.T) {
	now := newClock().t
	bs := newBuckets(5, time.Hour)
	for i := range maxBuckets - 10 {
		bs.reserve("filler"+strconv.Itoa(i), now)
	}
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() {
			key := "new" + strconv.Itoa(i)
			if w := bs.reserve(key, now); w != 0 {
				t.Errorf("%s waits %v", key, w)
			}
			bs.mu.Lock()
			defer bs.mu.Unlock()
			if len(bs.m) > maxBuckets {
				t.Errorf("table has %d buckets, want at most %d", len(bs.m), maxBuckets)
			}
		})
	}
	wg.Wait()
	if len(bs.m) != maxBuckets {
		t.Errorf("table ended with %d buckets, want %d", len(bs.m), maxBuckets)
	}
}

// TestLoginLimitFullTable checks logins while the table of logins is
// full: the right password works and wrong ones are limited.
func TestLoginLimitFullTable(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	c := newClock()
	s.now = c.now
	mustSignup(t, s, "ada", "")
	for i := range maxBuckets {
		s.throttle.login.reserve(loginKey("user"+strconv.Itoa(i)), c.t)
	}
	if _, err := s.Login(t.Context(), "ada", pw, ""); err != nil {
		t.Fatalf("right password: %v", err)
	}
	for range loginBurst {
		s.Login(t.Context(), "ada", "wrong", "")
	}
	_, err := s.Login(t.Context(), "ada", pw, "")
	wantLimited(t, err)
}

func TestLoginKey(t *testing.T) {
	if loginKey("Ada") != loginKey(" ada ") {
		t.Error("spellings of one login have different keys")
	}
	if loginKey("ada") == loginKey("bob") {
		t.Error("different logins share a key")
	}
	if n := len(loginKey(strings.Repeat("x", 64<<10))); n != 32 {
		t.Errorf("key for a 64 KiB login is %d bytes, want 32", n)
	}
}

// TestLoginLimitConcurrent checks that concurrent guesses can't all pass
// on a login's last token.
func TestLoginLimitConcurrent(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	s.now = newClock().now
	mustSignup(t, s, "ada", "")
	for range loginBurst - 1 {
		s.Login(t.Context(), "ada", "wrong", "")
	}
	const n = 20
	results := make(chan error, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			_, err := s.Login(t.Context(), "ada", "wrong", "")
			results <- err
		})
	}
	wg.Wait()
	close(results)
	checked := 0
	for err := range results {
		switch {
		case errors.Is(err, ErrInvalidCredentials):
			checked++
		case !errors.Is(err, ErrTooManyAttempts):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if checked != 1 {
		t.Errorf("%d concurrent guesses were checked, want 1", checked)
	}
}

// TestCreateUserKeepsLoginLimit checks that adding a user gives nobody
// new guesses at a login that has used its up.
func TestCreateUserKeepsLoginLimit(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	s.now = newClock().now
	mustSignup(t, s, "ada", "")
	for range loginBurst {
		s.Login(t.Context(), "bob", "wrong", "")
	}
	if _, err := s.CreateUser(t.Context(), "bob", "", pw); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login(t.Context(), "bob", pw, ""); !errors.Is(err, ErrTooManyAttempts) {
		t.Errorf("login err = %v, want ErrTooManyAttempts", err)
	}
}

func TestClientAddr(t *testing.T) {
	for remote, want := range map[string]string{
		"192.0.2.1:1234":             "192.0.2.1",
		"[::ffff:192.0.2.1]:1234":    "192.0.2.1",
		"[2001:db8:1:2:3:4:5:6]:443": "2001:db8:1:2::/64",
		"[2001:db8:1:2::9]:443":      "2001:db8:1:2::/64",
		"[fe80::1%eth0]:80":          "fe80::/64",
		"192.0.2.1":                  "192.0.2.1",
		"@":                          "",
		"":                           "",
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		if got := ClientAddr(r); got != want {
			t.Errorf("ClientAddr(%q) = %q, want %q", remote, got, want)
		}
	}
}

// TestClientAddrBehindProxy checks the per-client key is the forwarded
// client only when the peer is a trusted proxy.
func TestClientAddrBehindProxy(t *testing.T) {
	for _, tt := range []struct {
		name, proxies, xff, want string
	}{
		{"untrusted peer, spoofed header", "none", "203.0.113.9", "192.0.2.1"},
		{"trusted peer", "192.0.2.1", "203.0.113.9", "203.0.113.9"},
		{"trusted peer, IPv6 client", "192.0.2.0/24", "2001:db8:1:2::9", "2001:db8:1:2::/64"},
		{"trusted peer, no header", "192.0.2.1", "", "192.0.2.1"},
	} {
		r := httptest.NewRequest(http.MethodPost, "/login", nil) // RemoteAddr 192.0.2.1:1234
		if tt.xff != "" {
			r.Header.Set("X-Forwarded-For", tt.xff)
		}
		if got := ClientAddr(throughProxies(r, tt.proxies)); got != tt.want {
			t.Errorf("%s: ClientAddr = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// clock is a settable time source for a Service.
type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }
func newClock() *clock                   { return &clock{time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)} }
func wantLimited(t *testing.T, err error) *RateLimitError {
	t.Helper()
	var rl *RateLimitError
	if !errors.As(err, &rl) || !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("err = %v, want a *RateLimitError", err)
	}
	return rl
}

func TestLoginLimitPerLogin(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	c := newClock()
	s.now = c.now
	mustSignup(t, s, "ada", "")

	// Successes don't count.
	for range loginBurst + 5 {
		if _, err := s.Login(t.Context(), "ada", pw, ""); err != nil {
			t.Fatal(err)
		}
	}
	for i := range loginBurst {
		if _, err := s.Login(t.Context(), "ada", "wrong", ""); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("failure %d: %v", i+1, err)
		}
	}
	// Now even the right password is refused, unchecked, under any spelling.
	for _, login := range []string{"ada", " ADA "} {
		rl := wantLimited(t, func() error { _, err := s.Login(t.Context(), login, pw, ""); return err }())
		if rl.RetryAfter != loginRefill {
			t.Errorf("RetryAfter = %v, want %v", rl.RetryAfter, loginRefill)
		}
	}
	// Other logins are unaffected, and ada stays limited from any client.
	mustSignup(t, s, "bob", "")
	if _, err := s.Login(t.Context(), "bob", pw, "192.0.2.9"); err != nil {
		t.Fatalf("bob: %v", err)
	}
	wantLimited(t, func() error { _, err := s.Login(t.Context(), "ada", pw, "192.0.2.9"); return err }())

	c.advance(loginRefill)
	if _, err := s.Login(t.Context(), "ada", pw, ""); err != nil {
		t.Fatalf("after a refill: %v", err)
	}
}

// TestLoginLimitUnknownLogin checks that unknown logins are limited like
// real ones, so a 429 doesn't reveal which accounts exist.
func TestLoginLimitUnknownLogin(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	s.now = newClock().now
	for range loginBurst {
		if _, err := s.Login(t.Context(), "nobody", pw, ""); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	wantLimited(t, func() error { _, err := s.Login(t.Context(), "nobody", pw, ""); return err }())
}

func TestLoginLimitPerClient(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	c := newClock()
	s.now = c.now
	mustSignup(t, s, "ada", "")

	// Every attempt counts, successes too, spread over many logins.
	for i := range clientBurst {
		login := "user" + strconv.Itoa(i)
		if i%2 == 0 {
			login = "ada"
		}
		pass := "wrong"
		if login == "ada" {
			pass = pw
		}
		if _, err := s.Login(t.Context(), login, pass, "192.0.2.1"); errors.Is(err, ErrTooManyAttempts) {
			t.Fatalf("attempt %d refused", i+1)
		}
	}
	rl := wantLimited(t, func() error { _, err := s.Login(t.Context(), "ada", pw, "192.0.2.1"); return err }())
	if rl.RetryAfter != clientRefill {
		t.Errorf("RetryAfter = %v, want %v", rl.RetryAfter, clientRefill)
	}
	if _, err := s.Login(t.Context(), "ada", pw, "192.0.2.2"); err != nil {
		t.Fatalf("another client: %v", err)
	}
	c.advance(clientRefill)
	if _, err := s.Login(t.Context(), "ada", pw, "192.0.2.1"); err != nil {
		t.Fatalf("after a refill: %v", err)
	}
}

func TestChangePasswordLimit(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	c := newClock()
	s.now = c.now
	ada := mustSignup(t, s, "ada", "")
	token, _, _ := s.CreateSession(t.Context(), ada.ID)
	change := func(cur string) error {
		var err error
		h := s.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			err = s.ChangePassword(r.Context(), cur, "a new password")
		}), nil)
		h.ServeHTTP(httptest.NewRecorder(), bearer(token))
		return err
	}
	for range loginBurst {
		wantField(t, change("wrong"), "current_password")
	}
	wantLimited(t, change(pw))
	c.advance(loginRefill)
	if err := change(pw); err != nil {
		t.Fatalf("after a refill: %v", err)
	}
}

func TestRetryAfterSeconds(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Millisecond: "1", 6 * time.Second: "6", 1500 * time.Millisecond: "2", time.Minute: "60"} {
		if got := (&RateLimitError{RetryAfter: d}).RetryAfterSeconds(); got != want {
			t.Errorf("RetryAfterSeconds(%v) = %q, want %q", d, got, want)
		}
	}
}

// TestLoginLimitLongerWait checks that when the client limit refuses a
// login whose own limit is also spent, the longer wait is reported.
func TestLoginLimitLongerWait(t *testing.T) {
	s := newService(t, dbtest.Open(t), SignupOpen)
	s.now = newClock().now
	mustSignup(t, s, "ada", "")
	for range max(clientBurst, loginBurst) {
		s.Login(t.Context(), "ada", "wrong", "192.0.2.1")
	}
	rl := wantLimited(t, func() error { _, err := s.Login(t.Context(), "ada", pw, "192.0.2.1"); return err }())
	if rl.RetryAfter != loginRefill {
		t.Errorf("RetryAfter = %v, want the login's %v", rl.RetryAfter, loginRefill)
	}
}

// TestLoginLimitBehindProxy checks two clients behind one trusted proxy
// get separate per-client buckets, and that behind an untrusted one they
// share the proxy's.
func TestLoginLimitBehindProxy(t *testing.T) {
	key := func(proxies, xff string) string {
		r := httptest.NewRequest(http.MethodPost, "/login", nil) // RemoteAddr 192.0.2.1:1234
		r.Header.Set("X-Forwarded-For", xff)
		return ClientAddr(throughProxies(r, proxies))
	}
	for _, tt := range []struct {
		proxies      string
		wantSeparate bool
	}{
		{"192.0.2.1", true},
		{"none", false},
	} {
		s := newService(t, dbtest.Open(t), SignupOpen)
		s.now = newClock().now
		mustSignup(t, s, "ada", "")
		a, b := key(tt.proxies, "203.0.113.1"), key(tt.proxies, "203.0.113.2")
		for i := range clientBurst {
			if _, err := s.Login(t.Context(), "user"+strconv.Itoa(i), "wrong", a); errors.Is(err, ErrTooManyAttempts) {
				t.Fatalf("%s: attempt %d refused", tt.proxies, i+1)
			}
		}
		_, err := s.Login(t.Context(), "ada", pw, b)
		if separate := err == nil; separate != tt.wantSeparate {
			t.Errorf("proxies %q: second client's login err = %v; want separate buckets %v", tt.proxies, err, tt.wantSeparate)
		}
	}
}
