package books

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Search limits.
const (
	DefaultSearchLimit = 20
	MaxSearchLimit     = 50
	maxSearchWords     = 10
)

// columnNames are the books columns in the order Scan reads them.
var columnNames = []string{"id", "work_id", "isbn13", "title", "authors", "publisher",
	"published_year", "page_count", "cover_url", "source", "openlibrary_work", "created_at"}

// Columns returns the books columns Scan reads, comma-separated, each
// qualified with alias ("b" gives "b.id, b.work_id, ..."). An empty alias
// leaves them unqualified. alias goes into the SQL as it is, so it must be
// a constant identifier, never user input.
func Columns(alias string) string {
	if alias == "" {
		return strings.Join(columnNames, ", ")
	}
	cols := make([]string, len(columnNames))
	for i, c := range columnNames {
		cols[i] = alias + "." + c
	}
	return strings.Join(cols, ", ")
}

// Scan reads a books row selected with Columns, followed by extra
// destinations for any columns after it. It decodes the nullable fields
// and the authors JSON. row is typically a *sql.Row or *sql.Rows.
func Scan(row interface{ Scan(dest ...any) error }, extra ...any) (Book, error) {
	var (
		b       Book
		isbn    sql.NullString
		authors string
		year    sql.NullInt64
		pages   sql.NullInt64
	)
	dest := append([]any{&b.ID, &b.WorkID, &isbn, &b.Title, &authors, &b.Publisher, &year, &pages, &b.CoverURL, &b.Source, &b.OpenLibraryWork, &b.CreatedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return Book{}, err
	}
	b.ISBN13 = isbn.String
	b.PublishedYear = int(year.Int64)
	b.PageCount = int(pages.Int64)
	if err := json.Unmarshal([]byte(authors), &b.Authors); err != nil {
		return Book{}, fmt.Errorf("books: book %d has malformed authors: %w", b.ID, err)
	}
	if b.Authors == nil {
		b.Authors = []string{}
	}
	return b, nil
}

// ByID returns the book with id, or ErrNotFound.
func (s *Service) ByID(ctx context.Context, id int64) (Book, error) {
	b, err := Scan(s.db.QueryRowContext(ctx, `SELECT `+Columns("")+` FROM books WHERE id = $1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Book{}, ErrNotFound
	}
	if err != nil {
		return Book{}, fmt.Errorf("books: get %d: %w", id, err)
	}
	return b, nil
}

// ByISBN returns the stored book with isbn, which may be an ISBN-10 or
// ISBN-13. It never asks Open Library; use Lookup for that. An invalid
// ISBN gives ErrInvalidISBN, and an unknown one ErrNotFound.
func (s *Service) ByISBN(ctx context.Context, isbn string) (Book, error) {
	isbn13, err := NormalizeISBN(isbn)
	if err != nil {
		return Book{}, err
	}
	b, err := Scan(s.db.QueryRowContext(ctx, `SELECT `+Columns("")+` FROM books WHERE isbn13 = $1`, isbn13))
	if errors.Is(err, sql.ErrNoRows) {
		return Book{}, ErrNotFound
	}
	if err != nil {
		return Book{}, fmt.Errorf("books: get isbn %s: %w", isbn13, err)
	}
	return b, nil
}

// Add validates nb and stores it as a new book, the only edition of a new
// work. Text fields are trimmed and empty authors dropped. A book with the
// same ISBN is never changed: Add returns an *ExistsError naming it
// instead. Bad input gives a *ValidationError.
func (s *Service) Add(ctx context.Context, nb NewBook) (Book, error) {
	b, err := s.validate(nb)
	if err != nil {
		return Book{}, err
	}
	b.CreatedAt = s.now().UTC()
	err = s.insert(ctx, &b)
	if errors.Is(err, errISBNTaken) {
		existing, gerr := s.ByISBN(ctx, b.ISBN13)
		if gerr != nil {
			return Book{}, fmt.Errorf("books: isbn %s conflicts but can't be read: %w", b.ISBN13, gerr)
		}
		return Book{}, &ExistsError{ID: existing.ID}
	}
	if err != nil {
		return Book{}, fmt.Errorf("books: insert: %w", err)
	}
	return b, nil
}

// errISBNTaken means insert found a stored book with the same ISBN.
var errISBNTaken = errors.New("isbn is taken")

// insert stores b, already validated, with a new work for it, and sets
// b.ID and b.WorkID. It stores neither if the ISBN is taken.
func (s *Service) insert(ctx context.Context, b *Book) error {
	authors, err := encodeStrings(b.Authors)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if b.WorkID, err = NewWork(ctx, tx, b.CreatedAt); err != nil {
		return err
	}
	// ON CONFLICT DO NOTHING returns no row when the ISBN is taken, which
	// also covers two lookups of the same new ISBN racing each other.
	err = tx.QueryRowContext(ctx, `
		INSERT INTO books (work_id, isbn13, title, authors, publisher, published_year, page_count, cover_url, source, openlibrary_work, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (isbn13) DO NOTHING
		RETURNING id`,
		b.WorkID, nullString(b.ISBN13), b.Title, authors, b.Publisher, nullInt(b.PublishedYear), nullInt(b.PageCount),
		b.CoverURL, b.Source, b.OpenLibraryWork, b.CreatedAt,
	).Scan(&b.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return errISBNTaken
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

// validate checks nb and returns it as a Book, trimmed and normalized.
func (s *Service) validate(nb NewBook) (Book, error) {
	b := Book{
		Title:         strings.TrimSpace(nb.Title),
		Publisher:     strings.TrimSpace(nb.Publisher),
		PublishedYear: nb.PublishedYear,
		PageCount:     nb.PageCount,
		CoverURL:      strings.TrimSpace(nb.CoverURL),
		Source:        nb.Source,
		Authors:       []string{},
	}
	if workIDRE.MatchString(nb.OpenLibraryWork) {
		b.OpenLibraryWork = nb.OpenLibraryWork
	}
	if raw := strings.TrimSpace(nb.ISBN); raw != "" {
		isbn, err := NormalizeISBN(raw)
		if err != nil {
			return Book{}, &ValidationError{"isbn", "must be a valid ISBN-10 or ISBN-13"}
		}
		b.ISBN13 = isbn
	}
	switch {
	case b.Title == "":
		return Book{}, &ValidationError{"title", "is required"}
	case utf8.RuneCountInString(b.Title) > MaxTitleLen:
		return Book{}, &ValidationError{"title", fmt.Sprintf("must be at most %d characters", MaxTitleLen)}
	}
	for _, a := range nb.Authors {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if utf8.RuneCountInString(a) > MaxAuthorLen {
			return Book{}, &ValidationError{"authors", fmt.Sprintf("must each be at most %d characters", MaxAuthorLen)}
		}
		b.Authors = append(b.Authors, a)
	}
	if len(b.Authors) > MaxAuthors {
		return Book{}, &ValidationError{"authors", fmt.Sprintf("can list at most %d names", MaxAuthors)}
	}
	if utf8.RuneCountInString(b.Publisher) > MaxPublisherLen {
		return Book{}, &ValidationError{"publisher", fmt.Sprintf("must be at most %d characters", MaxPublisherLen)}
	}
	if maxYear := s.now().Year() + 1; b.PublishedYear < 0 || b.PublishedYear > maxYear {
		return Book{}, &ValidationError{"published_year", fmt.Sprintf("must be from 1 to %d", maxYear)}
	}
	if b.PageCount < 0 || b.PageCount > MaxPageCount {
		return Book{}, &ValidationError{"page_count", fmt.Sprintf("must be from 1 to %d", MaxPageCount)}
	}
	if b.CoverURL != "" && !IsCover(b.CoverURL) {
		return Book{}, &ValidationError{"cover_url", "must be an Open Library cover"}
	}
	switch b.Source {
	case SourceOpenLibrary, SourceManual, SourceGoodreads, SourceHardcover:
	default:
		return Book{}, &ValidationError{"source", "must be openlibrary, manual, goodreads or hardcover"}
	}
	return b, nil
}

// encodeStrings returns list, such as a book's authors, as a JSON array,
// without HTML escaping so the stored text stays searchable.
func encodeStrings(list []string) (string, error) {
	if len(list) == 0 {
		return "[]", nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(list); err != nil {
		return "", fmt.Errorf("books: encode list: %w", err)
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// Lookup returns the book with isbn (an ISBN-10 or ISBN-13). A stored
// book is returned as it is. Otherwise Lookup takes it from the local copy
// of Open Library if that is complete, or asks Open Library, and
// stores the result, and created is true. Errors are ErrInvalidISBN,
// ErrNotFound (Open Library doesn't know it either) and ErrUnavailable,
// which can be ErrBusy.
func (s *Service) Lookup(ctx context.Context, isbn string) (b Book, created bool, err error) {
	return s.lookup(ctx, isbn, false)
}

// LookupWithAuthor is Lookup for someone who can fill in what is missing: if
// no author is found for a new book, it stores nothing and returns a
// *NoAuthorError.
func (s *Service) LookupWithAuthor(ctx context.Context, isbn string) (Book, error) {
	b, _, err := s.lookup(ctx, isbn, true)
	return b, err
}

func (s *Service) lookup(ctx context.Context, isbn string, needAuthor bool) (b Book, created bool, err error) {
	isbn13, err := NormalizeISBN(isbn)
	if err != nil {
		return Book{}, false, err
	}
	b, err = s.ByISBN(ctx, isbn13)
	if !errors.Is(err, ErrNotFound) {
		return b, false, err
	}
	nb, err := s.keptEdition(ctx, isbn13)
	if err == nil {
		s.ol.metrics.count(endpointBooks, outcomeKept)
	} else {
		if !errors.Is(err, ErrNotFound) {
			s.log.Error("reading a kept edition failed", "err", err)
		}
		if nb, err = s.ol.edition(ctx, isbn13); err != nil {
			return Book{}, false, err
		}
		ctx = context.WithoutCancel(ctx) // don't waste the answer if the person left
	}
	if needAuthor && len(nb.Authors) == 0 {
		return Book{}, false, &NoAuthorError{Book: nb}
	}
	b, err = s.Add(ctx, nb)
	var exists *ExistsError
	if errors.As(err, &exists) {
		// Another lookup stored it first.
		b, err = s.ByID(ctx, exists.ID)
		return b, false, err
	}
	if err != nil {
		return Book{}, false, err
	}
	return b, true, nil
}

// Search returns stored books matching q, at most limit of them (zero
// means DefaultSearchLimit; more than MaxSearchLimit is capped). A q that
// is a valid ISBN matches that ISBN. Otherwise every word of q must
// appear, ignoring ASCII case, in the title or an author's name; the
// characters " [ ] , and \ separate words. Results are ordered by title.
func (s *Service) Search(ctx context.Context, q string, limit int) ([]Book, error) {
	limit = clampLimit(limit)
	where, args := searchWhere(q, "title", "authors")
	if where == "" {
		return []Book{}, nil
	}
	args = append(args, limit)
	query := `SELECT ` + Columns("") + ` FROM books WHERE ` + where +
		fmt.Sprintf(` ORDER BY lower(title), id LIMIT $%d`, len(args))
	return scanBooks(s.db.QueryContext(ctx, query, args...))
}

// SearchWorks is Search with one result per work: its oldest edition that
// matches q. The library package calls it, and swaps in the edition that
// the user's library shows.
func SearchWorks(ctx context.Context, db querier, q string, limit int) ([]Book, error) {
	limit = clampLimit(limit)
	where, args := searchWhere(q, "title", "authors")
	if where == "" {
		return []Book{}, nil
	}
	args = append(args, limit)
	return scanBooks(db.QueryContext(ctx, `SELECT `+Columns("")+` FROM books
		WHERE id IN (SELECT min(id) FROM books WHERE `+where+` GROUP BY work_id)`+
		fmt.Sprintf(` ORDER BY lower(title), id LIMIT $%d`, len(args)), args...))
}

// searchWhere is the condition of Search with its arguments, numbered from
// $1. columns are where each word can be. It is "" if q has nothing to search
// for.
func searchWhere(q string, columns ...string) (string, []any) {
	var (
		where []string
		args  []any
	)
	if isbn, err := NormalizeISBN(strings.TrimSpace(q)); err == nil {
		return "isbn13 = $1", []any{isbn}
	}
	// authors is JSON text, so JSON punctuation in a word would match
	// the array syntax of every book rather than a name.
	var words []string
	for _, w := range strings.Fields(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`"[],\`, r) {
			return ' '
		}
		return r
	}, q)) {
		if len(words) < maxSearchWords {
			words = append(words, w)
		}
	}
	for _, w := range words {
		args = append(args, "%"+escapeLike(asciiLower(w))+"%")
		var in []string
		for _, c := range columns {
			in = append(in, fmt.Sprintf(`lower(%s) LIKE $%d ESCAPE '\'`, c, len(args)))
		}
		where = append(where, "("+strings.Join(in, " OR ")+")")
	}
	return strings.Join(where, " AND "), args
}

// SearchOpenLibrary searches Open Library for q and returns at most limit
// results (clamped like Search). A search asked within searchCacheTTL isn't
// asked again. Results are kept in the local copy of Open Library, not stored
// as books: each has an ISBN, and Lookup on it stores that edition. The
// results are shared: don't change them. Works with no ISBN are left
// out, since they can't be looked up, and an ISBN that Open Library has
// under two works is listed once, so there can be fewer than limit. It can
// fail with ErrUnavailable, which can be ErrBusy.
func (s *Service) SearchOpenLibrary(ctx context.Context, q string, limit int) ([]Result, error) {
	return s.searchOpenLibrary(ctx, endpointSearch, q, limit)
}

// ErrPaused is a kind of ErrUnavailable: AutoSearch asked nothing.
var ErrPaused = fmt.Errorf("%w: automatic searches are paused", ErrUnavailable)

// AutoSearch is SearchOpenLibrary for a search that nobody pressed a button
// for. It fails with ErrPaused for autoPause after any request failed, and
// while Open Library asked to be left alone.
func (s *Service) AutoSearch(ctx context.Context, q string, limit int) ([]Result, error) {
	return s.searchOpenLibrary(ctx, endpointAuto, q, limit)
}

func (s *Service) searchOpenLibrary(ctx context.Context, endpoint, q string, limit int) ([]Result, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return []Result{}, nil
	}
	limit = clampLimit(limit)
	results, asked, err := s.searches.get(ctx, fmt.Sprintf("%d %s", limit, searchKey(q)), func() ([]Result, error) {
		if endpoint == endpointAuto && s.ol.limiter.paused() {
			return nil, ErrPaused
		}
		found, err := s.ol.search(ctx, endpoint, q, limit)
		if err == nil {
			if err := s.keepSearch(context.WithoutCancel(ctx), found); err != nil {
				s.log.Error("keeping search results failed", "err", err)
			}
		}
		return found, err
	})
	if !asked && err == nil {
		s.ol.metrics.count(endpoint, outcomeKept)
	}
	return results, err
}

// OpenLibraryEditions lists the editions that Open Library has of a work,
// such as "OL27413855W", from offset on: at most EditionsPageSize of them, in
// its own order. They have no authors, and some have no ISBN. more reports
// whether others follow. A list that was kept is only asked for again after
// listMaxAge, and is still used if that fails. Errors are ErrNotFound and ErrUnavailable, which can
// be ErrBusy.
func (s *Service) OpenLibraryEditions(ctx context.Context, work string, offset int) (editions []Result, more bool, err error) {
	if !workIDRE.MatchString(work) {
		return nil, false, ErrNotFound
	}
	editions, size, fresh, err := s.keptList(ctx, work, offset)
	if err != nil {
		s.log.Error("reading a kept list of editions failed", "work", work, "err", err)
	}
	if fresh {
		s.ol.metrics.count(endpointEditions, outcomeKept)
	} else {
		found, foundSize, err := s.ol.editions(ctx, work, offset)
		switch {
		case err == nil:
			editions, size = found, foundSize
			if err := s.keepList(context.WithoutCancel(ctx), work, offset, size, editions); err != nil {
				s.log.Error("keeping a list of editions failed", "work", work, "err", err)
			}
		case len(editions) == 0:
			return nil, false, err
		}
	}
	return editions, len(editions) > 0 && offset+len(editions) < size, nil
}

func clampLimit(limit int) int {
	switch {
	case limit <= 0:
		return DefaultSearchLimit
	case limit > MaxSearchLimit:
		return MaxSearchLimit
	}
	return limit
}

// escapeLike escapes LIKE's wildcards for use with ESCAPE '\'.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// asciiLower lowercases ASCII letters only, matching SQLite's lower(), so
// a query and a column fold the same way.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, s)
}

func nullString(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }

func nullInt(n int) sql.NullInt64 { return sql.NullInt64{Int64: int64(n), Valid: n != 0} }
