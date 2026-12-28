// The local copy of Open Library: every work and edition that a search or a
// list of editions returned, kept for good. See "The local copy of Open
// Library" in docs/design.md.

package books

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// listMaxAge is when a kept list of editions is asked for again, so that new
// editions appear.
const listMaxAge = 365 * 24 * time.Hour

// keepSearch keeps the results of a search.
func (s *Service) keepSearch(ctx context.Context, results []Result) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range results {
		if !workIDRE.MatchString(r.Work) {
			continue
		}
		authors, err := encodeStrings(r.Authors)
		if err != nil {
			return err
		}
		ids, err := encodeStrings(r.authorIDs)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO openlibrary_works (id, title, authors, author_ids, editions) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (id) DO UPDATE SET title = excluded.title, authors = excluded.authors,
				author_ids = excluded.author_ids, editions = excluded.editions`,
			r.Work, r.workTitle, authors, ids, r.Editions); err != nil {
			return err
		}
		r.authorIDs = nil // those are the work's
		if err := s.keepEdition(ctx, tx, r, sql.NullInt64{}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// keepList keeps part of a work's list of editions, starting at offset. size
// is the length of the whole list. The list of a work that no search has
// found isn't kept: it doesn't name the authors.
func (s *Service) keepList(ctx context.Context, work string, offset, size int, editions []Result) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE openlibrary_works SET editions = $1 WHERE id = $2`, size, work)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	// The list may have shifted or become shorter since it was last kept.
	end := offset + len(editions)
	if _, err := tx.ExecContext(ctx, `UPDATE openlibrary_editions SET place = NULL WHERE work_id = $1 AND place >= $2 AND (place < $3 OR place >= $4)`,
		work, offset, end, size); err != nil {
		return err
	}
	for i, r := range editions {
		if err := s.keepEdition(ctx, tx, r, sql.NullInt64{Int64: int64(offset + i), Valid: true}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// keepEdition keeps one edition. place is where it is in its work's list, or
// null if it came from a search, which never replaces what a list said.
func (s *Service) keepEdition(ctx context.Context, tx *sql.Tx, r Result, place sql.NullInt64) error {
	if !editionIDRE.MatchString(r.id) {
		return nil
	}
	ids, err := encodeStrings(r.authorIDs)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO openlibrary_editions (id, work_id, place, from_list, isbn13, title, author_ids, several_works,
			publisher, published_year, page_count, format, language, cover_url, fetched_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (id, work_id) DO UPDATE SET place = excluded.place, from_list = excluded.from_list,
			isbn13 = excluded.isbn13, title = excluded.title, author_ids = excluded.author_ids,
			several_works = excluded.several_works, publisher = excluded.publisher, published_year = excluded.published_year, page_count = excluded.page_count, format = excluded.format,
			language = excluded.language, cover_url = excluded.cover_url, fetched_at = excluded.fetched_at
		WHERE excluded.from_list OR NOT openlibrary_editions.from_list`,
		r.id, r.Work, place, place.Valid, nullString(r.ISBN13), r.Title, ids, r.severalWorks, r.Publisher,
		nullInt(r.PublishedYear), nullInt(r.PageCount), r.Format, r.language, r.CoverURL, s.now().UTC())
	return err
}

// keptList returns the part of a work's list of editions that starts at
// offset, and the length of the whole list. fresh reports whether all of that
// part was kept within listMaxAge.
func (s *Service) keptList(ctx context.Context, work string, offset int) (editions []Result, size int, fresh bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT editions FROM openlibrary_works WHERE id = $1`, work).Scan(&size)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT isbn13, title, publisher, published_year, page_count, format, cover_url, fetched_at
		FROM openlibrary_editions WHERE work_id = $1 AND place >= $2 AND place < $3 ORDER BY place`,
		work, offset, offset+EditionsPageSize)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()
	fresh = true
	for rows.Next() {
		var (
			r           = Result{Work: work}
			isbn        sql.NullString
			year, pages sql.NullInt64
			fetched     time.Time
		)
		if err := rows.Scan(&isbn, &r.Title, &r.Publisher, &year, &pages, &r.Format, &r.CoverURL, &fetched); err != nil {
			return nil, 0, false, err
		}
		r.ISBN13, r.PublishedYear, r.PageCount = isbn.String, int(year.Int64), int(pages.Int64)
		fresh = fresh && s.now().Sub(fetched) < listMaxAge
		editions = append(editions, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}
	complete := len(editions) > 0 && len(editions) == min(EditionsPageSize, size-offset)
	return editions, size, fresh && complete, nil
}

// keptEdition returns the edition with isbn13 if what was kept is all that a
// lookup would find, and ErrNotFound if it isn't. A stored book is never
// corrected later, so there must be no doubt: one edition with this ISBN, of
// one work, from a list within listMaxAge, and a name for every author on it.
// Only a search gives the
// names, for the authors of the work.
func (s *Service) keptEdition(ctx context.Context, isbn13 string) (NewBook, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.from_list, e.several_works, e.fetched_at, e.title, e.author_ids, e.publisher, e.published_year, e.page_count, e.cover_url,
			w.id, w.authors, w.author_ids
		FROM openlibrary_editions e JOIN openlibrary_works w ON w.id = e.work_id
		WHERE e.isbn13 = $1`, isbn13)
	if err != nil {
		return NewBook{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		return NewBook{}, errors.Join(rows.Err(), ErrNotFound)
	}
	var (
		nb                           = NewBook{ISBN: isbn13, Source: SourceOpenLibrary}
		fromList, severalWorks       bool
		fetched                      time.Time
		year, pages                  sql.NullInt64
		editionIDs, names, authorIDs string
	)
	if err := rows.Scan(&fromList, &severalWorks, &fetched, &nb.Title, &editionIDs, &nb.Publisher, &year, &pages, &nb.CoverURL,
		&nb.OpenLibraryWork, &names, &authorIDs); err != nil {
		return NewBook{}, err
	}
	if rows.Next() || !fromList || severalWorks || nb.Title == "" || s.now().Sub(fetched) >= listMaxAge {
		return NewBook{}, errors.Join(rows.Err(), ErrNotFound)
	}
	nb.PublishedYear, nb.PageCount = int(year.Int64), int(pages.Int64)

	var own, workNames, workIDs []string
	if err := errors.Join(json.Unmarshal([]byte(editionIDs), &own), json.Unmarshal([]byte(names), &workNames),
		json.Unmarshal([]byte(authorIDs), &workIDs)); err != nil {
		return NewBook{}, fmt.Errorf("kept edition %s: %w", isbn13, err)
	}
	if len(workIDs) == 0 || len(workIDs) != len(workNames) {
		return NewBook{}, ErrNotFound
	}
	// In the order of a lookup: the edition's authors, then the work's.
	for _, id := range slices.Concat(own, workIDs) {
		i := slices.Index(workIDs, id)
		if i < 0 {
			return NewBook{}, ErrNotFound
		}
		nb.Authors = addAuthor(nb.Authors, workNames[i])
	}
	return nb, nil
}

// SearchKept returns the works in the local copy that match q, as Search does
// for books, with at most limit of them, those with the most editions first.
// The title can also be that of any edition, such as a translation. Each work
// comes with one matching edition: if possible one with the work's title, an
// ISBN and a cover.
func (s *Service) SearchKept(ctx context.Context, q string, limit int) ([]Result, error) {
	where, args := searchWhere(q, "e.title", "w.title", "w.authors")
	if where == "" {
		return nil, nil
	}
	args = append(args, clampLimit(limit))
	rows, err := s.db.QueryContext(ctx, `
		SELECT work_id, authors, editions, isbn13, title, publisher, published_year, cover_url FROM (
			SELECT e.work_id, w.authors, w.editions, e.isbn13, e.title, e.publisher, e.published_year, e.cover_url,
				row_number() OVER (PARTITION BY e.work_id ORDER BY
					CASE WHEN lower(e.title) = lower(w.title) THEN 0 ELSE 1 END,
					CASE WHEN e.isbn13 IS NULL THEN 1 ELSE 0 END,
					CASE WHEN e.cover_url = '' THEN 1 ELSE 0 END, e.id) AS n
			FROM openlibrary_editions e JOIN openlibrary_works w ON w.id = e.work_id
			WHERE `+where+`) AS matches
		WHERE n = 1 ORDER BY editions DESC, work_id LIMIT `+fmt.Sprintf("$%d", len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("books: search the local copy: %w", err)
	}
	defer rows.Close()
	var out []Result
	for rows.Next() {
		var (
			r       Result
			authors string
			isbn    sql.NullString
			year    sql.NullInt64
		)
		if err := rows.Scan(&r.Work, &authors, &r.Editions, &isbn, &r.Title, &r.Publisher, &year, &r.CoverURL); err != nil {
			return nil, fmt.Errorf("books: search the local copy: %w", err)
		}
		if err := json.Unmarshal([]byte(authors), &r.Authors); err != nil {
			return nil, fmt.Errorf("books: authors of %s: %w", r.Work, err)
		}
		r.ISBN13, r.PublishedYear = isbn.String, int(year.Int64)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Stored returns the stored book for each result: the one with its ISBN, or
// else the oldest one of its Open Library work. A book that isn't stored is
// the zero Book.
func (s *Service) Stored(ctx context.Context, results []Result) ([]Book, error) {
	out := make([]Book, len(results))
	for i, r := range results {
		found, err := scanBooks(s.db.QueryContext(ctx, `SELECT `+Columns("")+` FROM books
			WHERE isbn13 = $1 OR openlibrary_work <> '' AND openlibrary_work = $2
			ORDER BY CASE WHEN isbn13 = $1 THEN 0 ELSE 1 END, id LIMIT 1`, r.ISBN13, r.Work))
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			out[i] = found[0]
		}
	}
	return out, nil
}
