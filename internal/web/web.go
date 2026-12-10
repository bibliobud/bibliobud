// Package web serves the HTML user interface: server-rendered pages from
// embedded templates, plus the embedded static files (CSS, HTMX).
//
// Handlers only parse requests and render responses; the rules and SQL
// live in the auth, books and library packages.
package web

import (
	"embed"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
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
	static *staticFiles
	pages  map[string]*template.Template
}

// New loads the static files and parses every template. It fails if any
// template does not parse, so a broken template stops the server at
// startup instead of on the first request. The handlers serve the given
// services, which the caller builds once and shares with the API.
func New(logger *slog.Logger, authSvc *auth.Service, booksSvc *books.Service, libSvc *library.Service) (*Web, error) {
	return newWeb(logger, authSvc, booksSvc, libSvc, templateFS, staticFS)
}

func newWeb(logger *slog.Logger, authSvc *auth.Service, booksSvc *books.Service, libSvc *library.Service, templates, static fs.FS) (*Web, error) {
	sf, err := loadStatic(static, "static")
	if err != nil {
		return nil, err
	}
	s := &Web{log: logger, auth: authSvc, books: booksSvc, lib: libSvc, static: sf}
	s.pages, err = parseTemplates(templates, "templates", s.funcs())
	if err != nil {
		return nil, err
	}
	return s, nil
}

// access says who may use a route.
type access int

const (
	public   access = iota // anyone; the page still knows who is signed in
	signedIn               // signed-in users; others go to the login page
	asset                  // static files: no session lookup at all
)

type route struct {
	method  string
	path    string
	handler http.HandlerFunc
	access  access
}

func (s *Web) routes() []route {
	rs := []route{
		{"GET", "/{$}", s.home, signedIn},
		{"GET", "/login", s.loginPage, public},
		{"POST", "/login", s.login, public},
		{"GET", "/signup", s.signupPage, public},
		{"POST", "/signup", s.signup, public},
		{"POST", "/logout", s.logout, public},
		{"GET", "/scan", s.scanPage, signedIn},
		{"GET", "/search", s.searchPage, signedIn},
		{"POST", "/books", s.createBook, signedIn},
		{"GET", "/books/{id}", s.bookPage, signedIn}, // and /books/new
		{"GET", "/settings", s.settingsPage, signedIn},

		// Library: edits on the book page (GET /books/{id} above). Don't
		// add another GET /books/<literal>: with the method-less 405
		// pattern in Register, it and GET /books/{id} conflict and ServeMux
		// panics, so /books/new is served by bookPage.
		{"GET", "/library", s.libraryPage, signedIn},
		{"POST", "/books/{id}/library", s.addToLibrary, signedIn},
		{"POST", "/books/{id}/library/delete", s.removeFromLibrary, signedIn},
		{"POST", "/books/{id}/entry", s.updateEntry, signedIn},
		{"POST", "/books/{id}/copies", s.addCopy, signedIn},
		{"POST", "/books/{id}/copies/{copy_id}", s.updateCopy, signedIn},
		{"POST", "/books/{id}/copies/{copy_id}/delete", s.deleteCopy, signedIn},
	}
	// Shelves and tags: their own pages, and toggles on the book page.
	for _, k := range []*collectionKind{s.shelfKind(), s.tagKind()} {
		rs = append(rs,
			route{"GET", k.Base, s.collectionsPage(k), signedIn},
			route{"POST", k.Base, s.createCollection(k), signedIn},
			route{"POST", k.Base + "/{id}", s.renameCollection(k), signedIn},
			route{"POST", k.Base + "/{id}/delete", s.deleteCollection(k), signedIn},
			route{"POST", "/books/{id}" + k.Base, s.addToNamed(k), signedIn},
			route{"POST", "/books/{id}" + k.Base + "/{" + k.Param + "_id}", s.toggleCollection(k), signedIn},
		)
	}
	return append(rs, []route{

		{"POST", "/settings/password", s.changePassword, signedIn},
		{"GET", "/static/{path...}", s.serveStatic, asset},
		{"GET", "/favicon.ico", s.favicon, asset},
	}...)
}

// Register adds the HTML routes to mux. A registered path requested with
// another method gets the HTML 405 page with an Allow header. The
// catch-all "/" answers every path no more specific pattern claims with
// the HTML 404 page; longer prefixes such as /api/v1/ keep their own
// handlers.
func (s *Web) Register(mux *http.ServeMux) {
	routes := s.routes()
	allow := map[string][]string{}
	var paths []string
	for _, rt := range routes {
		var h http.Handler = rt.handler
		switch rt.access {
		case signedIn:
			h = s.auth.Middleware(s.requireUser(h), s.serverError)
		case public:
			h = s.auth.Middleware(h, s.serverError)
		}
		mux.Handle(rt.method+" "+rt.path, h)

		if _, ok := allow[rt.path]; !ok {
			paths = append(paths, rt.path)
		}
		allow[rt.path] = append(allow[rt.path], rt.method)
		if rt.method == http.MethodGet {
			allow[rt.path] = append(allow[rt.path], http.MethodHead)
		}
	}
	// A method-less pattern is less specific than "METHOD /path", so it
	// only catches the methods no route handles.
	for _, p := range paths {
		mux.Handle(p, s.auth.Middleware(s.methodNotAllowed(strings.Join(allow[p], ", ")), s.serverError))
	}
	mux.Handle("/", s.auth.Middleware(http.HandlerFunc(s.notFound), s.serverError))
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
