package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/deadline"
	"github.com/bibliobud/bibliobud/internal/routing"
)

// maxJSONBody bounds JSON request bodies.
const maxJSONBody = 64 << 10

// decodeJSON reads a JSON object of at most maxJSONBody bytes into v,
// rejecting unknown fields and trailing data. An empty body is an empty
// object. On failure it writes a 408 request_timeout, 413
// request_too_large or 400 invalid_json response and returns false.
// Every route with a JSON body uses it.
func (a *API) decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == io.EOF {
		return true // no body: every field omitted
	}
	if err == nil {
		if _, terr := dec.Token(); terr != io.EOF {
			err = terr
			if err == nil {
				err = errors.New("unexpected data after the JSON object")
			}
		}
	}
	if deadline.Expired(err) {
		a.requestTimeout(w)
		return false
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		a.writeError(w, http.StatusRequestEntityTooLarge, "request_too_large",
			"body must be at most "+strconv.Itoa(maxJSONBody)+" bytes")
		return false
	}
	if err != nil {
		a.writeError(w, http.StatusBadRequest, "invalid_json", "body must be a JSON object of the documented shape: "+err.Error())
		return false
	}
	return true
}

// errorBody is the shape of every error response:
//
//	{"error": {"code": "not_found", "message": "..."}}
type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// list is the shape of every list response. Build it with newList.
//
// items is always an array, never null. next_cursor is an opaque string,
// or null on the last page.
type list[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

// newList returns a list response. An empty next means there are no more
// pages.
func newList[T any](items []T, next string) list[T] {
	if items == nil {
		items = []T{}
	}
	l := list[T]{Items: items}
	if next != "" {
		l.NextCursor = &next
	}
	return l
}

// orNull returns nil for the zero value, else a pointer to v: for JSON
// fields that are null when unknown, such as a book's isbn13 or an
// entry's rating.
func orNull[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

func (a *API) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		a.log.Error("write json response", "err", err)
	}
}

// writeError writes the standard error envelope. code is a short, stable
// snake_case string; the status carries the HTTP meaning.
func (a *API) writeError(w http.ResponseWriter, status int, code, message string) {
	a.writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message}})
}

func (a *API) notFound(w http.ResponseWriter, r *http.Request) {
	a.writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
}

func (a *API) methodNotAllowed(allow string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", allow)
		a.writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			r.Method+" is not allowed here; allowed: "+allow)
	}
}

// serverError logs err and writes a 500 internal_error response. The
// error itself is not shown to the client.
func (a *API) serverError(w http.ResponseWriter, r *http.Request, err error) {
	a.log.Error("api handler failed", "method", r.Method, "path", r.URL.Path, "err", err)
	a.InternalError(w, r)
}

// requestTimeout writes 408 request_timeout, for a body that didn't
// arrive in time (see internal/deadline). net/http closes the connection
// after it.
func (a *API) requestTimeout(w http.ResponseWriter) {
	a.writeError(w, http.StatusRequestTimeout, "request_timeout", "the request body took too long to arrive")
}

// unauthorized writes 401 unauthorized.
func (a *API) unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="bibliobud"`)
	a.writeError(w, http.StatusUnauthorized, "unauthorized", "sign in first: send an Authorization: Bearer token from POST /session")
}

// requireUser answers 401 unauthorized unless auth.Middleware found a
// signed-in user.
func (a *API) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.UserFrom(r.Context()); !ok {
			a.unauthorized(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requireOwner answers 403 owner_only unless the signed-in user is the
// server's owner. Register puts requireUser in front of it.
func (a *API) requireOwner(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u, _ := auth.UserFrom(r.Context()); !u.IsOwner {
			a.writeError(w, http.StatusForbidden, "owner_only", "only this server's owner can do this")
			return
		}
		next(w, r)
	}
}

// DenyCrossOrigin answers a request rejected by http.CrossOriginProtection.
// Install it with CrossOriginProtection.SetDenyHandler for API paths.
func (a *API) DenyCrossOrigin(w http.ResponseWriter, r *http.Request) {
	a.writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
}

// pathID parses the id in path value name (see routing.ParseID). On
// failure it writes a 400 invalid_id response and returns false.
func (a *API) pathID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, ok := routing.ParseID(r.PathValue(name))
	if !ok {
		a.writeError(w, http.StatusBadRequest, "invalid_id", name+" must be a positive integer")
		return 0, false
	}
	return id, true
}

// InternalError writes the 500 internal_error response without logging;
// for callers that have logged the cause, such as panic recovery.
func (a *API) InternalError(w http.ResponseWriter, r *http.Request) {
	a.writeError(w, http.StatusInternalServerError, "internal_error", "something went wrong on our side")
}
