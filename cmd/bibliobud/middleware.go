package main

import (
	"log/slog"
	"maps"
	"net/http"
	"runtime/debug"
	"strings"

	"github.com/bibliobud/bibliobud/internal/api"
	"github.com/bibliobud/bibliobud/internal/deadline"
)

// contentSecurityPolicy allows only our own scripts, styles, requests and
// forms, plus cover images: covers.openlibrary.org redirects to
// archive.org and then to an iaNNN.us.archive.org host, and CSP checks
// every hop. There is no inline script or style anywhere; htmx is told not
// to inject its indicator <style> or to eval (see the htmx-config meta tag
// in layout.html).
const contentSecurityPolicy = "default-src 'none'; " +
	"script-src 'self'; " +
	"style-src 'self'; " +
	"img-src 'self' https://covers.openlibrary.org https://archive.org https://*.archive.org; " +
	"connect-src 'self'; " +
	"form-action 'self'; " +
	"frame-ancestors 'none'; " +
	"base-uri 'none'"

// csp sets the Content-Security-Policy on every response.
func csp(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// wrap adds the per-request middleware around h (the CSRF-protected
// routes), outermost first:
//   - request logging;
//   - the security headers (HSTS, CSP);
//   - request deadlines (limits);
//   - panic recovery.
//
// Recovery sits inside the logger, so the log records its 500. It sits
// inside the security headers, so its 500 keeps them. It sits inside the
// deadlines, so a panic still gets the request's deadlines. Its writer
// implements Unwrap, so deadline.Upload and Download reach the
// connection through it.
func wrap(logger *slog.Logger, limits deadline.Policy, apiError, webError http.HandlerFunc, h http.Handler) http.Handler {
	h = recoverPanics(logger, apiError, webError, h)
	h = deadline.Middleware(limits, h)
	return logRequests(logger, hsts(csp(h)))
}

// recoverPanics turns a handler panic into a 500: JSON for paths under
// the API prefix (apiError), the HTML error page for the rest (webError).
// It logs the panic with its stack. http.ErrAbortHandler passes through
// untouched. If the handler had already started its response, a clean 500
// is impossible, so the connection is aborted instead of ending a
// truncated response as if it were complete.
func recoverPanics(logger *slog.Logger, apiError, webError http.HandlerFunc, next http.Handler) http.Handler {
	return panicRecovery{logger: logger, apiError: apiError, webError: webError, next: next}
}

type panicRecovery struct {
	logger             *slog.Logger
	apiError, webError http.HandlerFunc
	next               http.Handler
}

func (p panicRecovery) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Headers set so far belong to outer middleware (HSTS, CSP). The
	// handler's own (Content-Length, Set-Cookie, HX-*) are dropped on a
	// panic.
	outer := maps.Clone(w.Header())
	tw := &trackingWriter{ResponseWriter: w}
	defer func() {
		if v := recover(); v != nil {
			p.answer(tw, r, outer, v)
		}
	}()
	p.next.ServeHTTP(tw, r)
}

// answer handles the panic value v: it logs it and writes the 500 with
// the outer headers restored, or aborts the connection when it can't.
func (p panicRecovery) answer(tw *trackingWriter, r *http.Request, outer http.Header, v any) {
	if v == http.ErrAbortHandler {
		panic(v)
	}
	// The request log has no line for an aborted request; this one
	// records it.
	p.logger.Error("handler panic", "method", r.Method, "path", r.URL.Path,
		"panic", v, "started", tw.started, "stack", string(debug.Stack()))
	if tw.started {
		panic(http.ErrAbortHandler)
	}
	w := tw.ResponseWriter
	clear(w.Header())
	maps.Copy(w.Header(), outer)
	if strings.HasPrefix(r.URL.Path, api.Prefix+"/") {
		p.apiError(w, r)
		return
	}
	p.webError(w, r)
}

// trackingWriter records whether the response has started.
type trackingWriter struct {
	http.ResponseWriter
	started bool
}

func (t *trackingWriter) WriteHeader(code int) {
	// 1xx informational headers don't start the final response.
	if code >= 200 {
		t.started = true
	}
	t.ResponseWriter.WriteHeader(code)
}

func (t *trackingWriter) Write(p []byte) (int, error) {
	t.started = true
	return t.ResponseWriter.Write(p)
}

func (t *trackingWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// FlushError marks the response started: a flush sends the headers. It
// keeps http.ResponseController from reaching past this writer through
// Unwrap and flushing behind its back.
func (t *trackingWriter) FlushError() error {
	t.started = true
	return http.NewResponseController(t.ResponseWriter).Flush()
}
