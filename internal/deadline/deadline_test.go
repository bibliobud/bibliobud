package deadline

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// testPolicy is short so the tests are fast. Assertions allow generous
// slack above it, so a slow machine doesn't make them flaky.
var testPolicy = Policy{Body: 50 * time.Millisecond, Transfer: time.Second}

// slack bounds how long past a deadline a test waits for its effect.
const slack = 5 * time.Second

// readAll is a handler that reads the body (after Upload, if upload)
// and answers 200 with it, or 408 if it didn't arrive in time.
func readAll(upload bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if upload {
			Upload(w, r)
		}
		b, err := io.ReadAll(r.Body)
		switch {
		case Expired(err):
			w.WriteHeader(http.StatusRequestTimeout)
		case err != nil:
			w.WriteHeader(http.StatusBadRequest)
		default:
			w.Write(b)
		}
	}
}

func newServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(Middleware(testPolicy, h))
	t.Cleanup(srv.Close)
	return srv
}

// conn is a raw client connection, for sending a body slowly.
type conn struct {
	t  *testing.T
	c  net.Conn
	br *bufio.Reader
}

func dial(t *testing.T, srv *httptest.Server) *conn {
	t.Helper()
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return &conn{t: t, c: c, br: bufio.NewReader(c)}
}

func (c *conn) send(s string) {
	c.t.Helper()
	if _, err := io.WriteString(c.c, s); err != nil {
		c.t.Fatal(err)
	}
}

// post sends the head of a POST whose body is n bytes.
func (c *conn) post(path string, n int) {
	c.t.Helper()
	c.send("POST " + path + " HTTP/1.1\r\nHost: test\r\nContent-Length: " + strconv.Itoa(n) + "\r\n\r\n")
}

// response reads one response, or fails if none comes within slack.
func (c *conn) response() (*http.Response, string) {
	c.t.Helper()
	c.c.SetReadDeadline(time.Now().Add(slack))
	resp, err := http.ReadResponse(c.br, nil)
	if err != nil {
		c.t.Fatalf("no response: %v", err)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatalf("read response body: %v", err)
	}
	return resp, string(b)
}

func TestTrickledBodyTimesOut(t *testing.T) {
	c := dial(t, newServer(t, readAll(false)))
	start := time.Now()
	c.post("/", 100)
	c.send("0123456789") // then stall
	resp, _ := c.response()
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("status = %d, want 408", resp.StatusCode)
	}
	if d := time.Since(start); d < testPolicy.Body {
		t.Errorf("timed out after %v, before the %v deadline", d, testPolicy.Body)
	}
}

// TestReadBodyDoesNotLimitHandler checks the body deadline doesn't bound
// the handler: an expired read deadline during net/http's background
// read would cancel the request context. net/http clears the deadline
// before that read starts; this guards it.
func TestReadBodyDoesNotLimitHandler(t *testing.T) {
	srv := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case <-r.Context().Done():
			w.WriteHeader(http.StatusInternalServerError)
		case <-time.After(4 * testPolicy.Body):
			io.WriteString(w, "ok")
		}
	}))
	c := dial(t, srv)
	c.post("/", 2)
	c.send("hi")
	if resp, body := c.response(); resp.StatusCode != http.StatusOK || body != "ok" {
		t.Fatalf("status %d, body %q; the request context was cancelled", resp.StatusCode, body)
	}
}

// TestNoBodyNoDeadline checks a request without a body isn't limited:
// for one, the background read starts with the handler.
func TestNoBodyNoDeadline(t *testing.T) {
	srv := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			w.WriteHeader(http.StatusInternalServerError)
		case <-time.After(4 * testPolicy.Body):
			io.WriteString(w, "ok")
		}
	}))
	c := dial(t, srv)
	c.send("GET / HTTP/1.1\r\nHost: test\r\n\r\n")
	if resp, _ := c.response(); resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
}

func TestUploadExtends(t *testing.T) {
	c := dial(t, newServer(t, readAll(true)))
	c.post("/", 4)
	c.send("ab")
	time.Sleep(3 * testPolicy.Body) // past Body, within Transfer
	c.send("cd")
	if resp, body := c.response(); resp.StatusCode != http.StatusOK || body != "abcd" {
		t.Fatalf("status %d, body %q; want 200 abcd", resp.StatusCode, body)
	}
}

func TestUploadStillTimesOut(t *testing.T) {
	c := dial(t, newServer(t, readAll(true)))
	start := time.Now()
	c.post("/", 100)
	c.send("ab") // then stall
	resp, _ := c.response()
	if resp.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("status = %d, want 408", resp.StatusCode)
	}
	if d := time.Since(start); d < testPolicy.Transfer {
		t.Errorf("timed out after %v, before the %v upload deadline", d, testPolicy.Transfer)
	}
}

// TestDownloadDoesNotLeak checks the write deadline Download sets
// doesn't outlive its request, so it can't break the connection's next
// one. net/http clears it after each response; this guards that.
func TestDownloadDoesNotLeak(t *testing.T) {
	srv := newServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/download" {
			Download(w, r)
			io.WriteString(w, "big")
			return
		}
		time.Sleep(2 * testPolicy.Transfer)
		io.WriteString(w, "late")
	}))
	c := dial(t, srv)
	c.send("GET /download HTTP/1.1\r\nHost: test\r\n\r\n")
	if resp, body := c.response(); resp.StatusCode != http.StatusOK || body != "big" {
		t.Fatalf("download: status %d, body %q", resp.StatusCode, body)
	}
	c.send("GET /late HTTP/1.1\r\nHost: test\r\n\r\n")
	if resp, body := c.response(); resp.StatusCode != http.StatusOK || body != "late" {
		t.Fatalf("next request: status %d, body %q", resp.StatusCode, body)
	}
}

// TestUnsupportedWriter checks the middleware and helpers are harmless
// where deadlines can't be set, as with httptest.ResponseRecorder.
func TestUnsupportedWriter(t *testing.T) {
	h := Middleware(testPolicy, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		Upload(w, r)
		Download(w, r)
		readAll(false)(w, r)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/", strings.NewReader("hello")))
	if rec.Code != http.StatusOK || rec.Body.String() != "hello" {
		t.Fatalf("status %d, body %q", rec.Code, rec.Body.String())
	}
}

func TestHelpersWithoutMiddleware(t *testing.T) {
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/", strings.NewReader("x"))
	Upload(rec, r)
	Download(rec, r)
}

func TestExpired(t *testing.T) {
	if Expired(nil) || Expired(io.EOF) || Expired(context.DeadlineExceeded) {
		t.Error("Expired reports non-timeout errors")
	}
	if !Expired(os.ErrDeadlineExceeded) || !Expired(&net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}) {
		t.Error("Expired misses deadline errors")
	}
}
