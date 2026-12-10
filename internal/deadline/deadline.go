// Package deadline bounds how long a client may take to send a request
// body or to receive a large response, so a slow client can't hold a
// connection open by trickling bytes.
//
// Middleware gives every request body a short deadline; Upload and
// Download give the routes that move large files a longer one, after
// they have checked the caller. net/http clears the read deadline once
// the body has been read (before its background read starts) and the
// write deadline after each response, so neither limits how long a
// handler may work, and neither leaks into the connection's next
// request. The rules are in "Timeouts" in docs/design.md.
package deadline

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"time"
)

// Policy holds the time limits.
type Policy struct {
	// Body bounds how long a client may take to send a request body,
	// counted from when the handler chain starts.
	Body time.Duration
	// Transfer bounds a large transfer: the rest of an upload once
	// Upload is called, or a response once Download is called.
	Transfer time.Duration
}

// Default is the policy the server uses. Body fits the largest form or
// JSON body (64 KiB) at about 56 kbit/s. Transfer fits a 16 MiB import
// at about 450 kbit/s.
var Default = Policy{Body: 30 * time.Second, Transfer: 5 * time.Minute}

type contextKey struct{}

// Middleware sets a read deadline of p.Body on every request with a
// body, and records p in the request context for Upload and Download.
// ResponseWriters between it and the server must implement Unwrap.
// Where deadlines can't be set (httptest.ResponseRecorder) it does
// nothing more than record p.
func Middleware(p Policy, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody {
			http.NewResponseController(w).SetReadDeadline(time.Now().Add(p.Body))
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})
}

// Upload gives the rest of the request body the policy's Transfer time,
// counted from now. Call it before reading a large upload, after
// checking that the client may send one. Without Middleware it does
// nothing.
func Upload(w http.ResponseWriter, r *http.Request) {
	if p, ok := r.Context().Value(contextKey{}).(Policy); ok {
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(p.Transfer))
	}
}

// Download gives the response the policy's Transfer time to be written,
// counted from now. Call it just before writing a large response.
// Without Middleware it does nothing.
func Download(w http.ResponseWriter, r *http.Request) {
	if p, ok := r.Context().Value(contextKey{}).(Policy); ok {
		http.NewResponseController(w).SetWriteDeadline(time.Now().Add(p.Transfer))
	}
}

// Expired reports whether err comes from a read or write deadline
// passing.
func Expired(err error) bool {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
