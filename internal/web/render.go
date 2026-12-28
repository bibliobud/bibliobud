package web

import (
	"bytes"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
)

// view is the value every template executes with. Page data from the
// handler is in Data; the rest is for the layout.
type view struct {
	Path string     // request path, for marking the current nav link
	User *auth.User // the signed-in user, or nil
	Data any
}

// errorData is the Data of the "error" page.
type errorData struct {
	Status  int
	Title   string
	Message string
}

// parseTemplates parses dir/layout.html and any dir/partials/*.html once
// as a shared base, then clones the base for each dir/pages/*.html. The
// result is keyed by page file name without extension ("book" for
// pages/book.html). Every page must define "title" and "content".
func parseTemplates(fsys fs.FS, dir string, funcs template.FuncMap) (map[string]*template.Template, error) {
	basePatterns := []string{dir + "/layout.html"}
	if partials, _ := fs.Glob(fsys, dir+"/partials/*.html"); len(partials) > 0 {
		basePatterns = append(basePatterns, dir+"/partials/*.html")
	}
	base, err := template.New("").Funcs(funcs).ParseFS(fsys, basePatterns...)
	if err != nil {
		return nil, fmt.Errorf("web: parse layout: %w", err)
	}

	files, err := fs.Glob(fsys, dir+"/pages/*.html")
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("web: no templates in %s/pages", dir)
	}
	pages := make(map[string]*template.Template, len(files))
	for _, file := range files {
		name := strings.TrimSuffix(path.Base(file), ".html")
		t, err := template.Must(base.Clone()).ParseFS(fsys, file)
		if err != nil {
			return nil, fmt.Errorf("web: parse page %s: %w", name, err)
		}
		for _, block := range []string{"title", "content"} {
			if t.Lookup(block) == nil {
				return nil, fmt.Errorf("web: page %s does not define %q", name, block)
			}
		}
		pages[name] = t
	}
	return pages, nil
}

// funcs are the template functions available to every template.
func (s *Web) funcs() template.FuncMap {
	return template.FuncMap{
		// asset returns the versioned URL of a file in static/.
		"asset": s.static.url,
		// navlink builds the data for the "navlink" template, marking the
		// link current when the request path is at or under href.
		"navlink": newNavLink,
		// field builds the data for the "field" template.
		"field": newFormField,
		// stars shows a rating of 3.5 as "★★★½☆", or "" for no rating.
		"stars": stars,
		// ratingText is a rating as a number of at most two decimals.
		"ratingText": ratingText,
		// label turns a value such as "very_good" into "Very good".
		"label": label,
		// Book helpers: a book page's path, the lookup and add-book links
		// for an ISBN, and author names as one string.
		"bookURL":    bookURL,
		"lookupURL":  lookupURL,
		"newBookURL": newBookURL,
		"authors":    func(a []string) string { return strings.Join(a, ", ") },
		// sourceLabel says where a book's metadata came from.
		"sourceLabel": s.sourceLabel,
		// Editions: "Ace 1965", and the same with the ISBN.
		"editionName":  editionName,
		"editionLabel": editionLabel,
		// The owner's pages: "3 people have", and the "same-book" button.
		"peopleHave": peopleHave,
		"sameBook":   newSameBook,
		// toggleSet builds the data for the "collection-toggles" template.
		"toggleSet": newToggleSet,
	}
}

// stars rounds to the nearest half star, but never to none. "½" is a half
// star: many fonts lack the character for one.
func stars(rating library.Rating) string {
	if rating == 0 {
		return ""
	}
	halves := max(1, int(math.Round(float64(rating)*2)))
	full, half := halves/2, halves%2
	return strings.Repeat("★", full) + strings.Repeat("½", half) + strings.Repeat("☆", library.MaxRating-full-half)
}

// ratingText cuts a rating such as 3.6666666666666665 to "3.67". Form values
// keep the whole number, so that saving doesn't change it.
func ratingText(rating library.Rating) string {
	hundredths := max(1, math.Round(float64(rating)*100)) // a rating is never shown as 0
	return strconv.FormatFloat(hundredths/100, 'f', -1, 64)
}

func label(value string) string {
	s := strings.ReplaceAll(value, "_", " ")
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

type formField struct {
	Name, Label, Type, Value, Autocomplete, Error string
	Required                                      bool
}

func newFormField(name, label, typ, value, autocomplete string, errs fieldErrors, required bool) formField {
	return formField{
		Name: name, Label: label, Type: typ, Value: value,
		Autocomplete: autocomplete, Error: errs[name], Required: required,
	}
}

type navLink struct {
	Href, Label string
	Class       string // CSS class of the list item, or ""
	Current     bool
}

func newNavLink(current, href, label, class string) navLink {
	cur := current == href
	if href != "/" && strings.HasPrefix(current, strings.TrimSuffix(href, "/")+"/") {
		cur = true
	}
	return navLink{Href: href, Label: label, Class: class, Current: cur}
}

// isFragment reports whether r wants only the page's content rather than
// the whole document. HTMX sets HX-Request on its requests; boosted links
// and history restores replace the whole body, so they get full pages.
func isFragment(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" &&
		r.Header.Get("HX-Boosted") != "true" &&
		r.Header.Get("HX-History-Restore-Request") != "true"
}

// render writes page name with status. A normal request gets the full
// document ("layout"); an HTMX request gets just the page's "fragment"
// (its <title> and "content"). The page is rendered to a buffer first, so
// a template error produces a clean 500 page, never half a page.
func (s *Web) render(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	block := "layout"
	if isFragment(r) {
		block = "fragment"
	}
	s.renderBlock(w, r, status, name, block, data)
}

// renderBlock writes one named template from page name's set, without the
// layout: for HTMX responses that replace a small part of a page, such as
// a status button. Like render, it never writes a partial response.
func (s *Web) renderBlock(w http.ResponseWriter, r *http.Request, status int, name, block string, data any) {
	buf, err := s.execute(s.newView(r, r.URL.Path, data), name, block)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeHTML(w, status, buf)
}

// newView builds the view for a request. path is the request path the
// layout uses to mark the current nav link ("" for none).
func (s *Web) newView(r *http.Request, path string, data any) view {
	v := view{Path: path, Data: data}
	if u, ok := auth.UserFrom(r.Context()); ok {
		v.User = &u
	}
	return v
}

// execute renders one block of page name into a buffer.
func (s *Web) execute(v view, name, block string) (*bytes.Buffer, error) {
	t, ok := s.pages[name]
	if !ok {
		return nil, fmt.Errorf("web: no page template %q", name)
	}
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, block, v); err != nil {
		return nil, fmt.Errorf("web: render %s/%s: %w", name, block, err)
	}
	return &buf, nil
}

// serverError logs err and writes the HTML 500 page. The error itself is
// not shown to the user.
func (s *Web) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("web handler failed", "method", r.Method, "path", r.URL.Path, "err", err)
	s.InternalError(w, r)
}

// renderError writes the "error" page with status. If even that page
// fails to render, it falls back to plain text.
func (s *Web) renderError(w http.ResponseWriter, r *http.Request, status int, message string) {
	block := "layout"
	if isFragment(r) {
		block = "fragment"
	}
	data := errorData{Status: status, Title: http.StatusText(status), Message: message}
	// No path: an error page is not "in" any nav section.
	buf, err := s.execute(s.newView(r, "", data), "error", block)
	if err != nil {
		s.log.Error("render error page", "status", status, "err", err)
		http.Error(w, http.StatusText(status), status)
		return
	}
	writeHTML(w, status, buf)
}

func writeHTML(w http.ResponseWriter, status int, buf *bytes.Buffer) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(buf.Len()))
	h.Set("X-Content-Type-Options", "nosniff")
	// Pages carry per-user data and have no validators, so caching buys
	// nothing; no-store also keeps signed-in pages out of the disk and
	// back/forward caches after logout.
	h.Set("Cache-Control", "no-store")
	// The same URL renders differently for these headers; see isFragment.
	h.Add("Vary", "HX-Request, HX-Boosted, HX-History-Restore-Request")
	w.WriteHeader(status)
	// A write error means the client went away; there is nothing to do.
	_, _ = w.Write(buf.Bytes())
}
