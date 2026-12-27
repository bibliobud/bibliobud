// Library page: GET /library, the user's books with status, shelf and
// tag filters. The book page is in bookpage.go.

package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/library"
)

// statusTab is one filter tab on the library page.
type statusTab struct {
	Label, Href string
	Current     bool
}

type libraryData struct {
	Tabs  []statusTab
	Items []library.Entry
	// Filter is the current filter; its Cursor is "".
	Filter libraryFilter
	// Shelves and Tags fill the filter form's menus.
	Shelves []library.Collection
	Tags    []library.Collection
	// Older is the link to the next page, or "" on the last page.
	Older string
	// Removed says that a book was just removed.
	Removed bool
}

// libraryFilter is the query of a library page link.
type libraryFilter struct {
	Status string // "", a status, or "none"
	Shelf  int64  // 0 for any
	Tag    int64  // 0 for any
	Cursor string
}

func (f libraryFilter) href() string {
	q := url.Values{}
	if f.Status != "" {
		q.Set("status", f.Status)
	}
	if f.Shelf != 0 {
		q.Set("shelf", strconv.FormatInt(f.Shelf, 10))
	}
	if f.Tag != 0 {
		q.Set("tag", strconv.FormatInt(f.Tag, 10))
	}
	if f.Cursor != "" {
		q.Set("cursor", f.Cursor)
	}
	if len(q) == 0 {
		return "/library"
	}
	return "/library?" + q.Encode()
}

// ClearHref is the library with this status filter but any shelf or tag.
func (f libraryFilter) ClearHref() string {
	return libraryFilter{Status: f.Status}.href()
}

// libraryPage serves GET /library?status=&shelf=&tag=&cursor=: the
// user's books, newest first, filtered by status, shelf and tag. An empty
// shelf or tag (from the filter form's "Any") means no filter.
func (s *Web) libraryPage(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	q := r.URL.Query()
	f := libraryFilter{Status: q.Get("status")}
	shelf, ok1 := parseFilterID(q.Get("shelf"))
	tag, ok2 := parseFilterID(q.Get("tag"))
	if !ok1 || !ok2 {
		s.renderError(w, r, http.StatusBadRequest, "That library filter or page link isn't valid.")
		return
	}
	f.Shelf, f.Tag = shelf, tag
	items, next, err := s.lib.List(r.Context(), u.ID, library.ListOptions{
		Status: f.Status, Shelf: f.Shelf, Tag: f.Tag, Cursor: q.Get("cursor"),
	})
	var verr *library.ValidationError
	switch {
	case errors.As(err, &verr) || errors.Is(err, library.ErrInvalidCursor):
		s.renderError(w, r, http.StatusBadRequest, "That library filter or page link isn't valid.")
		return
	case errors.Is(err, library.ErrShelfNotFound) || errors.Is(err, library.ErrTagNotFound):
		s.notFound(w, r)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}

	data := libraryData{Items: items, Filter: f, Removed: q.Get("notice") == "removed"}
	if data.Shelves, err = s.lib.Collections(r.Context(), u.ID, library.Shelf); err != nil {
		s.serverError(w, r, err)
		return
	}
	if data.Tags, err = s.lib.Collections(r.Context(), u.ID, library.Tag); err != nil {
		s.serverError(w, r, err)
		return
	}
	tabs := []struct{ value, label string }{{"", "All"}}
	for _, st := range library.Statuses {
		tabs = append(tabs, struct{ value, label string }{string(st), st.Label()})
	}
	tabs = append(tabs, struct{ value, label string }{library.StatusFilterNone, "No status"})
	for _, t := range tabs {
		tf := f
		tf.Status = t.value
		data.Tabs = append(data.Tabs, statusTab{Label: t.label, Href: tf.href(), Current: t.value == f.Status})
	}
	if next != "" {
		nf := f
		nf.Cursor = next
		data.Older = nf.href()
	}
	s.render(w, r, http.StatusOK, "library", data)
}
