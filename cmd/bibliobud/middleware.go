package main

import (
	"log/slog"
	"maps"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/bibliobud/bibliobud/internal/api"
	"github.com/bibliobud/bibliobud/internal/deadline"
	"github.com/bibliobud/bibliobud/internal/realip"
	"github.com/bibliobud/bibliobud/internal/web"
)

// withMiddleware wraps routes in everything a request passes through
// before it reaches them. Sessions are not here: the Register methods of
// internal/api and internal/web add auth.Middleware, and the check for a
// signed-in user, to each route that needs them.
//
// Middleware that wraps the ResponseWriter must give its writer an Unwrap
// method: deadline.Upload and Download reach the connection through it.
func withMiddleware(logger *slog.Logger, proxies realip.Proxies, limits deadline.Policy, a *api.API, ui *web.Web, routes http.Handler) http.Handler {
	// Outermost first: a request goes down this list, its response back up.
	chain := []func(http.Handler) http.Handler{
		// First, so everything below agrees on who the client is: login
		// rate limits and Secure cookies depend on it.
		proxies.Middleware,
		// Outside panic recovery and cross-origin protection, to log the
		// 500s and 403s they answer with.
		logRequests(logger),
		// Outside the same two, so their answers carry these headers.
		hsts,
		csp,
		// Before anything reads the body.
		func(next http.Handler) http.Handler { return deadline.Middleware(limits, next) },
		// Outside everything that does real work.
		recoverPanics(logger, apiOrWeb(a.InternalError, ui.InternalError)),
		// Last, so no route sees a forged cross-site request (CSRF).
		crossOrigin(apiOrWeb(a.DenyCrossOrigin, ui.DenyCrossOrigin)),
	}
	h := routes
	for _, middleware := range slices.Backward(chain) {
		h = middleware(h)
	}
	return h
}

// apiOrWeb answers paths under the API prefix with apiHandler (JSON) and
// the rest with webHandler (HTML).
func apiOrWeb(apiHandler, webHandler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, api.Prefix+"/") {
			apiHandler(w, r)
			return
		}
		webHandler(w, r)
	}
}

// logRequests logs each request once it has been answered. An aborted
// request (http.ErrAbortHandler) gets no line.
func logRequests(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			logger.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"duration", time.Since(start),
			)
		})
	}
}

// statusRecorder captures the response status for logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// hsts tells browsers that reached us over TLS to use HTTPS only, for a
// year. Not includeSubDomains or preload: the host may share its domain
// with services we know nothing about. Behind a TLS proxy, r.TLS is nil
// and the proxy owns this header. Browsers ignore it over plain HTTP and
// on connections with certificate errors.
func hsts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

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

// recoverPanics turns a handler panic into a 500, written by
// internalError, and logs the panic with its stack. http.ErrAbortHandler
// passes through untouched. If the handler had already started its
// response, a clean 500 is impossible, so the connection is aborted
// instead of ending a truncated response as if it were complete.
func recoverPanics(logger *slog.Logger, internalError http.HandlerFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Headers set so far belong to outer middleware (HSTS, CSP).
			// The handler's own (Content-Length, Set-Cookie, HX-*) are
			// dropped on a panic.
			outer := maps.Clone(w.Header())
			tw := &trackingWriter{ResponseWriter: w}
			defer func() {
				v := recover()
				if v == nil {
					return
				}
				if v == http.ErrAbortHandler {
					panic(v)
				}
				// The request log has no line for an aborted request;
				// this one records it.
				logger.Error("handler panic", "method", r.Method, "path", r.URL.Path,
					"panic", v, "started", tw.started, "stack", string(debug.Stack()))
				if tw.started {
					panic(http.ErrAbortHandler)
				}
				clear(w.Header())
				maps.Copy(w.Header(), outer)
				internalError(w, r)
			}()
			next.ServeHTTP(tw, r)
		})
	}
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

// crossOrigin rejects state-changing requests that a browser sent from
// another site (CSRF); deny answers them.
func crossOrigin(deny http.HandlerFunc) func(http.Handler) http.Handler {
	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(deny)
	return cop.Handler
}
