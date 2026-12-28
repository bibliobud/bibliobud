// Package api serves the JSON API under /api/v1.
//
// Handlers only parse requests and render responses; the rules and SQL
// live in the auth, books, library and importer packages.
package api

import (
	"log/slog"
	"net/http"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/library"
	"github.com/bibliobud/bibliobud/internal/routing"
)

// Prefix is the path prefix for every route in this version of the API.
const Prefix = "/api/v1"

// API holds the dependencies shared by the JSON handlers.
type API struct {
	log   *slog.Logger
	auth  *auth.Service
	books *books.Service
	lib   *library.Service
	imp   *importer.Service
}

// New returns an API that logs to logger and serves the given services.
// The caller builds them once and shares them with the web UI.
func New(logger *slog.Logger, authSvc *auth.Service, booksSvc *books.Service, libSvc *library.Service, imp *importer.Service) *API {
	return &API{log: logger, auth: authSvc, books: booksSvc, lib: libSvc, imp: imp}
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

		// Users
		{"POST", "/users", a.requireOwner(a.createUser)},

		// Books
		{"GET", "/books/isbn/{isbn}", a.lookupISBN},
		{"GET", "/books/search", a.searchBooks},
		{"POST", "/books", a.createBook},
		{"GET", "/books/matches/{book_id}", a.listMatches},
		{"PUT", "/books/{book_id}/work", a.setWork},
		{"POST", "/books/{book_id}/join", a.requireOwner(a.joinWorks)},

		// Library
		{"GET", "/library", a.listLibrary},
		{"GET", "/library/{book_id}", a.getEntry},
		{"PUT", "/library/{book_id}", a.putEntry},
		{"DELETE", "/library/{book_id}", a.deleteEntry},
		{"PUT", "/library/{book_id}/edition", a.showEdition},

		// Readings
		{"POST", "/library/{book_id}/readings", a.addReading},
		{"PUT", "/readings/{id}", a.putReading},
		{"DELETE", "/readings/{id}", a.deleteReading},

		// Copies
		{"POST", "/library/{book_id}/copies", a.addCopy},
		{"PATCH", "/copies/{id}", a.updateCopy},
		{"DELETE", "/copies/{id}", a.deleteCopy},

		// Shelves
		{"GET", "/shelves", a.listCollections(library.Shelf)},
		{"POST", "/shelves", a.createShelf},
		{"PATCH", "/shelves/{id}", a.updateCollection(library.Shelf)},
		{"DELETE", "/shelves/{id}", a.deleteCollection(library.Shelf)},
		{"PUT", "/shelves/{id}/books/{book_id}", a.addToShelf},
		{"DELETE", "/shelves/{id}/books/{book_id}", a.removeFromShelf},

		// Tags
		{"GET", "/tags", a.listCollections(library.Tag)},
		{"POST", "/tags", a.createTag},
		{"PATCH", "/tags/{id}", a.updateCollection(library.Tag)},
		{"DELETE", "/tags/{id}", a.deleteCollection(library.Tag)},
		{"PUT", "/library/{book_id}/tags/{tag_id}", a.tagBook},
		{"DELETE", "/library/{book_id}/tags/{tag_id}", a.untagBook},

		// Import and export
		{"POST", "/import/{source}", a.importLibrary},
		{"GET", "/export", a.export},
	}
}

// Register adds every /api/v1 route to mux, plus JSON fallbacks for the
// requests ServeMux would otherwise answer in plain text: a known path
// with the wrong method gets 405 method_not_allowed (with an Allow
// header), and any other path under the prefix gets 404 not_found.
//
// Every route goes through the auth middleware; all but publicRoutes also
// require a signed-in user, and routes() wraps the owner's in
// requireOwner. The 404 and 405 fallbacks need no session.
func (a *API) Register(mux *http.ServeMux) {
	var patterns []string
	for _, rt := range a.routes() {
		var h http.Handler = rt.handler
		if !publicRoutes[rt.method+" "+rt.path] {
			h = a.requireUser(h)
		}
		p := rt.method + " " + Prefix + rt.path
		mux.Handle(p, a.auth.Middleware(h, a.serverError))
		patterns = append(patterns, p)
	}

	mux.HandleFunc(Prefix+"/", func(w http.ResponseWriter, r *http.Request) {
		if allow := routing.Allowed(mux, r, patterns); allow != "" {
			a.methodNotAllowed(allow)(w, r)
			return
		}
		a.notFound(w, r)
	})
}
