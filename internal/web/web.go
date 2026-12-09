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
)

//go:embed templates
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Web holds the parsed templates, static files and shared dependencies of
// the HTML handlers.
type Web struct {
	log    *slog.Logger
	static *staticFiles
	pages  map[string]*template.Template
}

// New loads the static files and parses every template. It fails if any
// template does not parse, so a broken template stops the server at
// startup instead of on the first request.
func New(logger *slog.Logger) (*Web, error) {
	return newWeb(logger, templateFS, staticFS)
}

func newWeb(logger *slog.Logger, templates, static fs.FS) (*Web, error) {
	sf, err := loadStatic(static, "static")
	if err != nil {
		return nil, err
	}
	s := &Web{log: logger, static: sf}
	s.pages, err = parseTemplates(templates, "templates", s.funcs())
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Register adds the HTML routes to mux. The catch-all "/" answers every
// path no more specific pattern claims with the HTML 404 page; longer
// prefixes such as /api/v1/ keep their own handlers.
func (s *Web) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("GET /static/{path...}", s.serveStatic)
	mux.HandleFunc("GET /favicon.ico", s.favicon)
	mux.HandleFunc("/", s.notFound)
}

// DenyCrossOrigin answers a request rejected by http.CrossOriginProtection
// with the HTML 403 page. Install it with CrossOriginProtection.SetDenyHandler
// for non-API paths.
func (s *Web) DenyCrossOrigin(w http.ResponseWriter, r *http.Request) {
	s.renderError(w, r, http.StatusForbidden,
		"This request came from another site, so it was blocked.")
}
