// Editions on the book page: the answer to "do I have this?", likely
// matches, and linking an edition to a book that is already here. The rules
// are in "The answer" and "Likely matches" in docs/style-guide.md.

package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/library"
	"github.com/bibliobud/bibliobud/internal/routing"
)

// answer is the box under a book's title.
type answer struct {
	Owned   bool // yellow: the user has a copy, of any edition
	Heading string
	Text    string // a sentence under it, or ""
	// Lead introduces the first likely match: "It looks like". Its title
	// and Detail follow. "" if there is none to name.
	Lead   string
	Match  string
	Detail string
	// Buy shows "I bought it", and Add "Add to library".
	Buy, Add bool
}

// matchView is a book that an edition could be linked to.
type matchView struct {
	Book     books.Book // the edition that stands for it
	Detail   string     // what the user has of it: "hardcover, Ace 1965", or ""
	Editions int
	// JoinsEntries means that both are in the user's library, so linking
	// makes two entries one.
	JoinsEntries bool
}

// newAnswer picks the first case of the style guide that fits. editions is
// every edition of the book on the page, and matches is only used when the
// user owns none of them.
func newAnswer(b books.Book, inLibrary bool, d library.Detail, editions []books.Book, matches []library.Match) answer {
	var here, others []library.Copy
	for _, c := range d.Copies {
		if c.BookID == b.ID {
			here = append(here, c)
		} else {
			others = append(others, c)
		}
	}
	var a answer
	switch {
	case len(here) > 0:
		a = answer{Owned: true, Heading: "You own this", Text: countCopies(here)}
		if len(others) > 0 {
			a.Text += ". Also: " + copiesText(others, editions)
		}
		return a
	case len(others) > 0:
		return answer{Owned: true, Heading: "You own another edition", Text: upperFirst(copiesText(others, editions)), Buy: true}
	case inLibrary:
		a = answer{Heading: "You don't own this", Text: "It is in your library.", Buy: true}
		if d.Status != library.StatusNone {
			a.Text = "It is in your library: " + d.Status.Label()
		}
	default:
		a = answer{Heading: "Not in your library", Add: true}
	}
	if len(matches) == 0 {
		return a
	}
	m := matches[0]
	a.Match, a.Detail = m.Shown.Title, copiesText(m.Copies, m.Editions)
	switch {
	case len(m.Copies) > 0 && inLibrary:
		a.Lead = "You may own another edition:"
	case len(m.Copies) > 0:
		a.Heading, a.Lead = "You may own another edition", "It looks like"
	case m.InLibrary && inLibrary:
		a.Lead = "Another edition may be in your library too:"
	case m.InLibrary:
		a.Heading, a.Lead = "This may already be in your library", "It looks like"
	default:
		a.Lead = "It may be another edition of a book on this server:"
	}
	return a
}

// countCopies is "2 copies: hardcover, ebook".
func countCopies(copies []library.Copy) string {
	s := "1 copy"
	if len(copies) != 1 {
		s = fmt.Sprintf("%d copies", len(copies))
	}
	if f := formatsText(copies); f != "" {
		s += ": " + f
	}
	return s
}

// copiesText names copies with their editions: "hardcover, Ace 1965; ebook,
// Gollancz 2007".
func copiesText(copies []library.Copy, editions []books.Book) string {
	var out []string
	for _, b := range editions {
		var of []library.Copy
		for _, c := range copies {
			if c.BookID == b.ID {
				of = append(of, c)
			}
		}
		if len(of) == 0 {
			continue
		}
		s := editionName(b)
		if f := formatsText(of); f != "" {
			s = f + ", " + s
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

// formatsText lists the formats of copies, each once: "hardcover, ebook".
func formatsText(copies []library.Copy) string {
	var out []string
	for _, c := range copies {
		if f := strings.ToLower(label(c.Format)); f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return strings.Join(out, ", ")
}

// editionName names one edition of a book by its publisher and year, or
// else by its ISBN.
func editionName(b books.Book) string {
	var parts []string
	if b.Publisher != "" {
		parts = append(parts, b.Publisher)
	}
	if b.PublishedYear != 0 {
		parts = append(parts, strconv.Itoa(b.PublishedYear))
	}
	switch {
	case len(parts) > 0:
		return strings.Join(parts, " ")
	case b.ISBN13 != "":
		return "ISBN " + b.ISBN13
	}
	return "edition without an ISBN"
}

// editionLabel is editionName with the ISBN, for lists where two editions
// can have the same publisher and year.
func editionLabel(b books.Book) string {
	name := upperFirst(editionName(b))
	if b.ISBN13 != "" && !strings.Contains(name, b.ISBN13) {
		name += ", ISBN " + b.ISBN13
	}
	return name
}

func upperFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// loadEditions fills the parts of the book page about editions: the answer,
// the likely matches and the list of editions. data has the book and the
// user's entry.
func (s *Web) loadEditions(r *http.Request, data *bookData) error {
	u, _ := auth.UserFrom(r.Context())
	data.Editions = data.Entry.Editions
	if !data.InLibrary {
		work, err := s.books.Editions(r.Context(), data.Book.WorkID)
		switch {
		case err == nil:
			data.Editions = work.Editions
		case errors.Is(err, books.ErrNotFound): // joined to another work just now
			data.Editions = []books.Book{data.Book}
		default:
			return err
		}
	}
	var err error
	data.Separate = u.IsOwner && len(data.Editions) > 1
	if data.MayLink, data.Confirm, err = s.mayLink(r, data.Book.ID); err != nil {
		return err
	}
	var matches []library.Match
	if len(data.Entry.Copies) == 0 {
		if matches, err = s.lib.Matches(r.Context(), u.ID, data.Book.ID); err != nil {
			return err
		}
	}
	data.Answer = newAnswer(data.Book, data.InLibrary, data.Entry, data.Editions, matches)
	data.Matches = matchViews(matches, data.InLibrary)
	return nil
}

// mayLink reports whether to show "Same book" for a book, and whether it
// first opens the page that says who is affected: only the server's owner
// may link an edition that others have, or that has editions of its own.
func (s *Web) mayLink(r *http.Request, bookID int64) (may, confirm bool, err error) {
	u, _ := auth.UserFrom(r.Context())
	free, err := s.lib.CanLink(r.Context(), u.ID, bookID)
	return free || u.IsOwner, !free, err
}

func matchViews(matches []library.Match, inLibrary bool) []matchView {
	var out []matchView
	for _, m := range matches {
		out = append(out, matchView{
			Book: m.Shown, Detail: copiesText(m.Copies, m.Editions), Editions: len(m.Editions),
			JoinsEntries: inLibrary && m.InLibrary,
		})
	}
	return out
}

// fromScan reports whether the user came to a book from the scan page, which
// offers "Scan another". The answer's buttons keep it in their address. An
// HTMX request says which page it was sent from.
func fromScan(r *http.Request) bool {
	q := r.URL.Query()
	if u, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil && isFragment(r) {
		q = u.Query()
	}
	return q.Get("from") == "scan"
}

// bookPageURL is a book's page with a notice ("" for none), keeping
// from=scan.
func bookPageURL(r *http.Request, bookID int64, notice string) string {
	var q []string
	if notice != "" {
		q = append(q, "notice="+notice)
	}
	if fromScan(r) {
		q = append(q, "from=scan")
	}
	if len(q) == 0 {
		return bookURL(bookID)
	}
	return bookURL(bookID) + "?" + strings.Join(q, "&")
}

// buyBook serves POST /books/{id}/bought, "I bought it": a copy of this
// edition without details. Sent twice, it still adds one.
func (s *Web) buyBook(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	added, err := s.lib.AddFirstCopy(r.Context(), u.ID, id)
	switch {
	case err != nil:
		s.libraryErr(w, r, err)
	case !isFragment(r):
		http.Redirect(w, r, bookPageURL(r, id, "bought"), http.StatusSeeOther)
	case added:
		s.afterBookPost(w, r, id, "copy-added")
	default:
		s.afterBookPost(w, r, id, "copies-changed")
	}
}

// showEdition serves POST /books/{id}/edition: the user's library shows
// this edition of the book from now on.
func (s *Web) showEdition(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	u, _ := auth.UserFrom(r.Context())
	if _, err := s.lib.ShowEdition(r.Context(), u.ID, id); err != nil {
		s.libraryErr(w, r, err)
		return
	}
	http.Redirect(w, r, bookPageURL(r, id, "shown"), http.StatusSeeOther)
}

// linkBook serves POST /books/{id}/work, "Same book": it makes this book an
// edition of the same work as the book same_as. The owner gets no more
// rights here than anyone else: a link that changes other people's libraries
// goes through joinPage, which says so first.
func (s *Web) linkBook(w http.ResponseWriter, r *http.Request) {
	id, ok := s.readBookForm(w, r)
	if !ok {
		return
	}
	sameAs, ok := routing.ParseID(r.PostForm.Get("same_as"))
	if !ok {
		s.notFound(w, r)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	err := s.lib.MoveEdition(r.Context(), u.ID, false, id, sameAs)
	switch {
	case errors.Is(err, library.ErrOwnerOnly) && u.IsOwner: // someone else just added the book
		to := fmt.Sprintf("/books/%d/join?same_as=%d", id, sameAs)
		if fromScan(r) {
			to += "&from=scan"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	case errors.Is(err, library.ErrOwnerOnly):
		s.showMatchPage(w, r, id, "", http.StatusConflict, "Not linked: this edition can't be linked now.")
	case err != nil:
		s.libraryErr(w, r, err)
	default:
		http.Redirect(w, r, bookPageURL(r, id, "linked"), http.StatusSeeOther)
	}
}

type matchData struct {
	Book    books.Book
	Q       string
	MayLink bool // as in bookData
	Confirm bool
	Error   string
	Rows    []matchView
	More    bool // Rows was cut off at books.MaxSearchLimit
}

// matchPage serves GET /books/{id}/match?q=: books on this server that this
// one could be another edition of. Without q it lists the likely matches.
func (s *Web) matchPage(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathID(w, r, "id")
	if !ok {
		return
	}
	s.showMatchPage(w, r, id, strings.TrimSpace(r.URL.Query().Get("q")), http.StatusOK, "")
}

func (s *Web) showMatchPage(w http.ResponseWriter, r *http.Request, id int64, q string, status int, problem string) {
	u, _ := auth.UserFrom(r.Context())
	data := matchData{Q: q, Error: problem}
	fail := func(err error) {
		if errors.Is(err, books.ErrNotFound) {
			err = library.ErrBookNotFound
		}
		s.libraryErr(w, r, err)
	}
	var err error
	if data.Book, err = s.books.ByID(r.Context(), id); err != nil {
		fail(err)
		return
	}
	if data.MayLink, data.Confirm, err = s.mayLink(r, id); err != nil {
		fail(err)
		return
	}
	_, err = s.lib.Get(r.Context(), u.ID, id)
	inLibrary := err == nil
	if err != nil && !errors.Is(err, library.ErrNotInLibrary) {
		fail(err)
		return
	}
	switch {
	case !data.MayLink: // nothing to choose
	case q == "":
		matches, err := s.lib.Matches(r.Context(), u.ID, id)
		if err != nil {
			fail(err)
			return
		}
		data.Rows = matchViews(matches, inLibrary)
	default:
		found, err := s.lib.Search(r.Context(), u.ID, q, books.MaxSearchLimit)
		if err != nil {
			fail(err)
			return
		}
		data.More = len(found) == books.MaxSearchLimit
		for _, f := range found {
			if f.Book.WorkID != data.Book.WorkID {
				data.Rows = append(data.Rows, matchView{Book: f.Book, Editions: f.Editions, JoinsEntries: inLibrary && f.InLibrary})
			}
		}
	}
	s.render(w, r, status, "match", data)
}
