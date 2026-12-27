// The owner's pages for correcting which editions belong together: joining
// two books, separating an edition, and the list of possible duplicates.
// Joining and separating change other people's libraries, so each has a page
// that says how many people it affects before anything happens.

package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
	"github.com/bibliobud/bibliobud/internal/routing"
)

const changedMessage = "Nothing was changed, because the editions or the people who have them are not the same as this page showed before. Check them, then try again."

type joinData struct {
	library.JoinPreview
	Book, SameAs books.Book
	Origin       string // the page this started from: "scan", "duplicates" or ""
	Error        string
}

// Back is the page to return to without joining.
func (d joinData) Back() string {
	switch d.Origin {
	case "duplicates":
		return "/duplicates"
	case "scan":
		return bookURL(d.Book.ID) + "?from=scan"
	}
	return bookURL(d.Book.ID)
}

// joinPage serves GET /books/{id}/join?same_as=: what joining the two books
// would do.
func (s *Web) joinPage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	s.showJoinPage(w, r, id, r.URL.Query(), http.StatusOK, "")
}

// showJoinPage shows the page for the book id. q has same_as and from.
func (s *Web) showJoinPage(w http.ResponseWriter, r *http.Request, id int64, q url.Values, status int, problem string) {
	sameAs, ok := routing.ParseID(q.Get("same_as"))
	if !ok {
		s.notFound(w, r)
		return
	}
	p, err := s.lib.PreviewJoin(r.Context(), id, sameAs)
	if err != nil {
		s.libraryErr(w, r, err)
		return
	}
	if p.From.ID == p.Into.ID {
		http.Redirect(w, r, bookURL(id), http.StatusSeeOther)
		return
	}
	s.render(w, r, status, "join", joinData{
		JoinPreview: p, Book: edition(p.From, id), SameAs: edition(p.Into, sameAs), Origin: q.Get("from"), Error: problem,
	})
}

// joinBooks serves POST /books/{id}/join: it moves every edition of the
// book to the work of the book same_as.
func (s *Web) joinBooks(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	sameAs, ok := routing.ParseID(r.PostForm.Get("same_as"))
	if !ok {
		s.notFound(w, r)
		return
	}
	both, err := strconv.Atoi(r.PostForm.Get("both"))
	if err != nil {
		both = -1 // refused, like a form without the editions
	}
	err = s.lib.JoinWorks(r.Context(), id, sameAs, &library.JoinShown{Editions: shownEditions(r), Both: both})
	switch {
	case errors.Is(err, library.ErrChanged):
		s.showJoinPage(w, r, id, r.PostForm, http.StatusConflict, changedMessage)
	case err != nil:
		s.libraryErr(w, r, err)
	case r.PostForm.Get("from") == "duplicates":
		http.Redirect(w, r, "/duplicates?notice=joined", http.StatusSeeOther)
	default:
		to := bookURL(id) + "?notice=joined"
		if r.PostForm.Get("from") == "scan" {
			to += "&from=scan"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

type separateData struct {
	library.SeparatePreview
	Book  books.Book
	Error string
}

// separatePage serves GET /books/{id}/separate: what giving this edition a
// work of its own would do.
func (s *Web) separatePage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	s.showSeparatePage(w, r, id, http.StatusOK, "")
}

func (s *Web) showSeparatePage(w http.ResponseWriter, r *http.Request, id int64, status int, problem string) {
	p, err := s.lib.PreviewSeparate(r.Context(), id)
	if err != nil {
		s.libraryErr(w, r, err)
		return
	}
	if len(p.Work.Editions) == 1 {
		http.Redirect(w, r, bookURL(id), http.StatusSeeOther)
		return
	}
	s.render(w, r, status, "separate", separateData{SeparatePreview: p, Book: edition(p.Work, id), Error: problem})
}

// separateEdition serves POST /books/{id}/separate.
func (s *Web) separateEdition(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	err := s.lib.SeparateEdition(r.Context(), id, shownEditions(r))
	switch {
	case errors.Is(err, library.ErrChanged):
		s.showSeparatePage(w, r, id, http.StatusConflict, changedMessage)
	case err != nil:
		s.libraryErr(w, r, err)
	default:
		http.Redirect(w, r, bookURL(id)+"?notice=separated", http.StatusSeeOther)
	}
}

type duplicatesData struct {
	Joined bool // two books were just joined
	Rows   []library.Duplicate
}

// duplicatesPage serves GET /duplicates: books that may be on the server
// twice.
func (s *Web) duplicatesPage(w http.ResponseWriter, r *http.Request) {
	rows, err := s.lib.Duplicates(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "duplicates", duplicatesData{Joined: r.URL.Query().Get("notice") == "joined", Rows: rows})
}

// shownEditions returns the editions that the posted page showed. It is
// never nil, so a form without them is refused rather than not checked.
func shownEditions(r *http.Request) []int64 {
	ids := []int64{}
	for _, v := range r.PostForm["edition"] {
		id, _ := routing.ParseID(v) // 0 matches no edition
		ids = append(ids, id)
	}
	return ids
}

// edition returns the edition id of a work that has it.
func edition(work books.Work, id int64) books.Book {
	for _, b := range work.Editions {
		if b.ID == id {
			return b
		}
	}
	return work.Editions[0]
}

// peopleHave starts a sentence: "Nobody has", "1 person has", "3 people have".
func peopleHave(n int) string {
	switch n {
	case 0:
		return "Nobody has"
	case 1:
		return "1 person has"
	}
	return fmt.Sprintf("%d people have", n)
}

// sameBook is a "Same book" button: it links the book on the page to Match.
type sameBook struct {
	Page  int64
	Match books.Book
	// Confirm means the link affects other people's libraries, so the
	// button opens the page that says so.
	Confirm   bool
	From      string // "scan" or ""
	Secondary bool
}

func newSameBook(page int64, match books.Book, confirm, scanned, secondary bool) sameBook {
	b := sameBook{Page: page, Match: match, Confirm: confirm, Secondary: secondary}
	if scanned {
		b.From = "scan"
	}
	return b
}

// Name tells several of these buttons apart.
func (b sameBook) Name() string {
	return b.Match.Title + ", " + editionName(b.Match)
}
