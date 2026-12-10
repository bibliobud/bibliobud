// Package routing holds what the web and API routers share: ParseID for
// ids in paths and queries, and Allowed, which lets their catch-all
// handlers answer 405 Method Not Allowed.
//
// The usual trick, a method-less pattern per route path, makes ServeMux
// panic when a literal path sits beside a wildcard ("GET /books/new" next
// to "GET /books/{id}"): the method-less "/books/new" matches more methods
// but has the more specific path. Instead, the catch-all asks the mux
// whether the path matches a route under another method.
package routing

import (
	"net/http"
	"strings"
)

// Allowed returns the Allow header value for r: the methods of the routes
// whose path matches r's, or "" if none does. patterns are the routes'
// "METHOD /path" patterns as registered on mux, in the order Allow should
// list them. GET implies HEAD, as it does in ServeMux. Call it from a
// catch-all handler, so it runs only for requests no route took.
func Allowed(mux *http.ServeMux, r *http.Request, patterns []string) string {
	matched := map[string]bool{}
	tried := map[string]bool{}
	for _, p := range patterns {
		method, _, _ := strings.Cut(p, " ")
		if tried[method] {
			continue
		}
		tried[method] = true
		probe := *r // mux.Handler only reads the request
		probe.Method = method
		_, pat := mux.Handler(&probe)
		matched[pat] = true
	}

	var allow []string
	seen := map[string]bool{}
	add := func(m string) {
		if !seen[m] {
			seen[m] = true
			allow = append(allow, m)
		}
	}
	for _, p := range patterns {
		if !matched[p] {
			continue
		}
		method, _, _ := strings.Cut(p, " ")
		add(method)
		if method == http.MethodGet {
			add(http.MethodHead)
		}
	}
	return strings.Join(allow, ", ")
}
