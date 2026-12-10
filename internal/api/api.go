// Package api serves the JSON API under /api/v1.
//
// Handlers only parse requests and render responses; the rules and SQL
// live in the auth, books and library packages.
package api

import (
	"database/sql"
	"log/slog"
	"net/http"
	"strings"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
)

// Prefix is the path prefix for every route in this version of the API.
const Prefix = "/api/v1"

// API holds the dependencies shared by the JSON handlers.
type API struct {
	log   *slog.Logger
	db    *sql.DB
	auth  *auth.Service
	books *books.Service
	lib   *library.Service
}

// New returns an API that logs to logger, stores data in db (which must
// already be migrated) and signs users in with authSvc. Book metadata
// comes from Open Library; tests swap in a fake by setting books.
func New(logger *slog.Logger, db *sql.DB, authSvc *auth.Service) *API {
	return &API{log: logger, db: db, auth: authSvc, books: books.New(db, books.Options{}), lib: library.New(db)}
}

// publicRoutes are the routes that work without signing in. Every other
// route answers 401 unauthorized to a request without a valid session.
var publicRoutes = map[string]bool{
	"POST /session": true,
}

// route is one endpoint. path is relative to Prefix.
type route struct {
	method  string
	path    string
	handler http.HandlerFunc
}

// routes is the route list from docs/design.md; keep the two in step.
func (a *API) routes() []route {
	return []route{
		// Session
		{"POST", "/session", a.createSession},
		{"DELETE", "/session", a.deleteSession},
		{"GET", "/me", a.me},

		// Books
		{"GET", "/books/isbn/{isbn}", a.lookupISBN},
		{"GET", "/books/search", a.searchBooks},
		{"POST", "/books", a.createBook},

		// Library
		{"GET", "/library", a.listLibrary},
		{"GET", "/library/{book_id}", a.getEntry},
		{"PUT", "/library/{book_id}", a.putEntry},
		{"DELETE", "/library/{book_id}", a.deleteEntry},

		// Copies
		{"POST", "/library/{book_id}/copies", a.addCopy},
		{"PATCH", "/copies/{id}", a.updateCopy},
		{"DELETE", "/copies/{id}", a.deleteCopy},

		// Shelves
		{"GET", "/shelves", a.listShelves},
		{"POST", "/shelves", a.createShelf},
		{"PATCH", "/shelves/{id}", a.updateShelf},
		{"DELETE", "/shelves/{id}", a.deleteShelf},
		{"PUT", "/shelves/{id}/books/{book_id}", a.addShelfBook},
		{"DELETE", "/shelves/{id}/books/{book_id}", a.removeShelfBook},

		// Tags
		{"GET", "/tags", a.listTags},
		{"POST", "/tags", a.createTag},
		{"PATCH", "/tags/{id}", a.updateTag},
		{"DELETE", "/tags/{id}", a.deleteTag},
		{"PUT", "/library/{book_id}/tags/{tag_id}", a.addBookTag},
		{"DELETE", "/library/{book_id}/tags/{tag_id}", a.removeBookTag},

		// Portability
		{"POST", "/import/goodreads", a.importGoodreads},
		{"GET", "/export", a.export},
	}
}

// Register adds every /api/v1 route to mux, plus JSON fallbacks for the
// requests ServeMux would otherwise answer in plain text: a known path
// with the wrong method gets 405 method_not_allowed (with an Allow
// header), and any other path under the prefix gets 404 not_found.
//
// Every route goes through the auth middleware; all but publicRoutes also
// require a signed-in user. The 404 and 405 fallbacks need no session.
func (a *API) Register(mux *http.ServeMux) {
	routes := a.routes()
	for _, rt := range routes {
		var h http.Handler = rt.handler
		if !publicRoutes[rt.method+" "+rt.path] {
			h = a.requireUser(h)
		}
		mux.Handle(rt.method+" "+Prefix+rt.path, a.auth.Middleware(h, a.serverError))
	}

	// A method-less pattern is less specific than "METHOD /path", so it
	// only catches the methods no route handles.
	for _, p := range allowedMethods(routes) {
		mux.HandleFunc(Prefix+p.path, a.methodNotAllowed(strings.Join(p.methods, ", ")))
	}
	mux.HandleFunc(Prefix+"/", a.notFound)
}

type pathMethods struct {
	path    string
	methods []string
}

// allowedMethods groups routes by path, in first-seen order. GET implies
// HEAD, as it does in ServeMux.
func allowedMethods(routes []route) []pathMethods {
	var out []pathMethods
	index := map[string]int{}
	for _, rt := range routes {
		i, ok := index[rt.path]
		if !ok {
			i = len(out)
			index[rt.path] = i
			out = append(out, pathMethods{path: rt.path})
		}
		out[i].methods = append(out[i].methods, rt.method)
		if rt.method == http.MethodGet {
			out[i].methods = append(out[i].methods, http.MethodHead)
		}
	}
	return out
}
