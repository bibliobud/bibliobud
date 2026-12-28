// Package web serves the HTML user interface: server-rendered pages from
// embedded templates, plus the embedded static files (CSS, HTMX).
//
// Handlers only parse requests and render responses; the rules and SQL
// live in the auth, books, library and importer packages.
package web

import (
	"embed"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/library"
	"github.com/bibliobud/bibliobud/internal/routing"
)

//go:embed templates
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Web holds the parsed templates, static files and shared dependencies of
// the HTML handlers.
type Web struct {
	log    *slog.Logger
	auth   *auth.Service
	books  *books.Service
	lib    *library.Service
	imp    *importer.Service
	static *staticFiles
	pages  map[string]*template.Template
}

// New loads the static files and parses every template. It fails if any
// template does not parse, so a broken template stops the server at
// startup instead of on the first request. The handlers serve the given
// services, which the caller builds once and shares with the API.
func New(logger *slog.Logger, authSvc *auth.Service, booksSvc *books.Service, libSvc *library.Service, imp *importer.Service) (*Web, error) {
	return newWeb(logger, authSvc, booksSvc, libSvc, imp, templateFS, staticFS)
}

func newWeb(logger *slog.Logger, authSvc *auth.Service, booksSvc *books.Service, libSvc *library.Service, imp *importer.Service, templates, static fs.FS) (*Web, error) {
	sf, err := loadStatic(static, "static")
	if err != nil {
		return nil, err
	}
	s := &Web{log: logger, auth: authSvc, books: booksSvc, lib: libSvc, imp: imp, static: sf}
	s.pages, err = parseTemplates(templates, "templates", s.funcs())
	if err != nil {
		return nil, err
	}
	return s, nil
}

// access says who may use a route.
type access int

const (
	public    access = iota // anyone; the page still knows who is signed in
	signedIn                // signed-in users; others go to the login page
	ownerOnly               // the server's owner; signed-out visitors go to the login page
	asset                   // static files: no session lookup at all
)

type route struct {
	method  string
	path    string
	handler http.HandlerFunc
	access  access
}

func (s *Web) routes() []route {
	return []route{
		{"GET", "/{$}", s.home, signedIn},
		{"GET", "/login", s.loginPage, public},
		{"POST", "/login", s.login, public},
		{"GET", "/signup", s.signupPage, public},
		{"POST", "/signup", s.signup, public},
		{"POST", "/logout", s.logout, public},
		{"GET", "/scan", s.scanPage, signedIn},
		{"GET", "/search", s.searchPage, signedIn},
		{"GET", "/search/editions/{work}", s.pickEditionPage, signedIn},
		{"POST", "/books", s.createBook, signedIn},
		{"GET", "/books/new", s.newBookPage, signedIn},
		{"GET", "/books/{id}", s.bookPage, signedIn},
		{"GET", "/settings", s.settingsPage, signedIn},
		{"GET", "/users", s.usersPage, ownerOnly},
		{"POST", "/users", s.createUser, ownerOnly},
		{"GET", "/duplicates", s.duplicatesPage, ownerOnly},
		{"GET", "/import", s.importPage, signedIn},
		{"POST", "/import/{source}", s.importUpload, signedIn},
		// The result page's address: Back to it sends a GET, which gets the form.
		{"GET", "/import/{source}", s.importPage, signedIn},

		// Library: edits on the book page (GET /books/{id} above).
		{"GET", "/library", s.libraryPage, signedIn},
		{"POST", "/books/{id}/library", s.addToLibrary, signedIn},
		{"POST", "/books/{id}/library/delete", s.removeFromLibrary, signedIn},
		{"POST", "/books/{id}/bought", s.buyBook, signedIn},
		{"POST", "/books/{id}/edition", s.showEdition, signedIn},
		{"POST", "/books/{id}/work", s.linkBook, signedIn},
		{"GET", "/books/{id}/match", s.matchPage, signedIn},
		{"GET", "/books/{id}/join", s.joinPage, ownerOnly},
		{"POST", "/books/{id}/join", s.joinBooks, ownerOnly},
		{"GET", "/books/{id}/separate", s.separatePage, ownerOnly},
		{"POST", "/books/{id}/separate", s.separateEdition, ownerOnly},
		{"POST", "/books/{id}/entry", s.updateEntry, signedIn},
		{"POST", "/books/{id}/read-again", s.readAgain, signedIn},
		{"POST", "/books/{id}/readings", s.addReading, signedIn},
		{"POST", "/books/{id}/readings/{reading_id}", s.updateReading, signedIn},
		{"POST", "/books/{id}/readings/{reading_id}/delete", s.deleteReading, signedIn},
		{"POST", "/books/{id}/copies", s.addCopy, signedIn},
		{"POST", "/books/{id}/copies/{copy_id}", s.updateCopy, signedIn},
		{"POST", "/books/{id}/copies/{copy_id}/delete", s.deleteCopy, signedIn},

		// Shelves and tags: their own pages, and toggles on the book page.
		{"GET", "/shelves", s.collectionsPage(library.Shelf), signedIn},
		{"POST", "/shelves", s.createCollection(library.Shelf), signedIn},
		{"POST", "/shelves/{id}", s.renameCollection(library.Shelf), signedIn},
		{"POST", "/shelves/{id}/delete", s.deleteCollection(library.Shelf), signedIn},
		{"POST", "/books/{id}/shelves", s.addToNamed(library.Shelf), signedIn},
		{"POST", "/books/{id}/shelves/{shelf_id}", s.toggleCollection(library.Shelf), signedIn},
		{"GET", "/tags", s.collectionsPage(library.Tag), signedIn},
		{"POST", "/tags", s.createCollection(library.Tag), signedIn},
		{"POST", "/tags/{id}", s.renameCollection(library.Tag), signedIn},
		{"POST", "/tags/{id}/delete", s.deleteCollection(library.Tag), signedIn},
		{"POST", "/books/{id}/tags", s.addToNamed(library.Tag), signedIn},
		{"POST", "/books/{id}/tags/{tag_id}", s.toggleCollection(library.Tag), signedIn},

		{"POST", "/settings/password", s.changePassword, signedIn},
		{"GET", "/static/{path...}", s.serveStatic, asset},
		{"GET", "/favicon.ico", s.favicon, asset},
	}
}

// Register adds the HTML routes to mux. The catch-all "/" answers every
// path no more specific pattern claims: a route's path requested with
// another method gets the HTML 405 page with an Allow header, anything
// else the HTML 404 page. Longer prefixes such as /api/v1/ keep their own
// handlers.
func (s *Web) Register(mux *http.ServeMux) {
	var patterns []string
	for _, rt := range s.routes() {
		var h http.Handler = rt.handler
		switch rt.access {
		case signedIn:
			h = s.auth.Middleware(s.requireUser(h), s.serverError)
		case ownerOnly:
			h = s.auth.Middleware(s.requireUser(s.requireOwner(h)), s.serverError)
		case public:
			h = s.auth.Middleware(h, s.serverError)
		}
		p := rt.method + " " + rt.path
		mux.Handle(p, h)
		patterns = append(patterns, p)
	}
	mux.Handle("/", s.auth.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if allow := routing.Allowed(mux, r, patterns); allow != "" {
			s.methodNotAllowed(allow).ServeHTTP(w, r)
			return
		}
		s.notFound(w, r)
	}), s.serverError))
}

// DenyCrossOrigin answers a request rejected by http.CrossOriginProtection
// with the HTML 403 page. Install it with CrossOriginProtection.SetDenyHandler
// for non-API paths. CrossOriginProtection runs before the mux, so this
// looks up the session itself, to keep the nav showing who is signed in.
func (s *Web) DenyCrossOrigin(w http.ResponseWriter, r *http.Request) {
	s.auth.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.renderError(w, r, http.StatusForbidden,
			"This request came from another site, so it was blocked.")
	}), s.serverError).ServeHTTP(w, r)
}

// InternalError writes the HTML 500 page without logging; for callers
// that have logged the cause, such as panic recovery. It doesn't look up
// the session, so the nav shows no user: the session store may be what
// failed.
func (s *Web) InternalError(w http.ResponseWriter, r *http.Request) {
	s.renderError(w, r, http.StatusInternalServerError,
		"Something went wrong on our side. Try again in a moment.")
}
