package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Shelves and tags are both named lists of a user's books. "Collection"
// means either one. They differ in two ways: a shelf has a position, and
// it records when each book was put on it.

// CollectionKind says whether a collection is a shelf or a tag.
type CollectionKind string

// The two kinds of collection.
const (
	Shelf CollectionKind = "shelf"
	Tag   CollectionKind = "tag"
)

// CollectionID names one shelf or tag. It is a struct so that the
// compiler catches a shelf or tag id swapped with a book id.
type CollectionID struct {
	Kind CollectionKind
	ID   int64
}

// Collection is one of a user's shelves or tags. Shelves sort by
// Position, then name ignoring case; tags sort by name. A tag's Position
// is always 0.
type Collection struct {
	Kind      CollectionKind
	ID        int64
	Name      string
	Position  int
	BookCount int
}

// CollectionPatch changes some fields of a shelf or tag. A nil field is
// left as it is. Only a shelf can have a Position.
type CollectionPatch struct {
	Name     *string
	Position *int
}

var (
	// ErrShelfNotFound means the user has no shelf with the given id.
	ErrShelfNotFound = errors.New("no such shelf")
	// ErrShelfExists means the user already has a shelf with that name,
	// ignoring case.
	ErrShelfExists = errors.New("you already have a shelf with this name")
	// ErrTagNotFound means the user has no tag with the given id.
	ErrTagNotFound = errors.New("no such tag")
	// ErrTagExists means the user already has a tag with that name,
	// ignoring case.
	ErrTagExists = errors.New("you already have a tag with this name")
)

// Limits on shelf and tag names and shelf positions.
const (
	MaxNameLength = 100 // characters, after trimming
	MaxPosition   = 1000000
)

// kinds holds what differs between shelves and tags in the queries they
// share. The strings go into the SQL, so they are never user input.
var kinds = map[CollectionKind]struct {
	table    string
	links    string // the table linking works to the shelf or tag
	idColumn string // the shelf's or tag's id in links
	position string // the position to select
	notFound error
	exists   error
}{
	Shelf: {"shelves", "shelf_books", "shelf_id", "c.position", ErrShelfNotFound, ErrShelfExists},
	Tag:   {"tags", "book_tags", "tag_id", "0", ErrTagNotFound, ErrTagExists},
}

// normalizeName trims a shelf or tag name and checks it.
func normalizeName(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", &ValidationError{"name", "is not valid text"}
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", &ValidationError{"name", "must not be blank"}
	}
	if utf8.RuneCountInString(s) > MaxNameLength {
		return "", &ValidationError{"name", fmt.Sprintf("must be at most %d characters", MaxNameLength)}
	}
	if strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return "", &ValidationError{"name", "must not contain control characters such as line breaks"}
	}
	return s, nil
}

func validatePosition(kind CollectionKind, p int) error {
	if kind == Tag && p != 0 {
		return &ValidationError{"position", "is only for shelves"}
	}
	if p < 0 || p > MaxPosition {
		return &ValidationError{"position", fmt.Sprintf("must be a whole number from 0 to %d", MaxPosition)}
	}
	return nil
}

// selectCollections is the SELECT that scanCollection reads.
func selectCollections(kind CollectionKind) string {
	k := kinds[kind]
	return `SELECT c.id, c.name, ` + k.position + ` AS position,
		(SELECT count(*) FROM ` + k.links + ` l WHERE l.` + k.idColumn + ` = c.id)
		FROM ` + k.table + ` c`
}

func scanCollection(row scanner, kind CollectionKind) (Collection, error) {
	c := Collection{Kind: kind}
	err := row.Scan(&c.ID, &c.Name, &c.Position, &c.BookCount)
	return c, err
}

// Collections returns the user's shelves or tags with their book counts,
// in order. It is empty, not nil, when there are none.
func (s *Service) Collections(ctx context.Context, userID int64, kind CollectionKind) ([]Collection, error) {
	rows, err := s.db.QueryContext(ctx,
		selectCollections(kind)+` WHERE c.user_id = $1 ORDER BY position, lower(c.name), c.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("library: list %s: %w", kinds[kind].table, err)
	}
	out := []Collection{}
	err = eachRow(rows, func() error {
		c, err := scanCollection(rows, kind)
		out = append(out, c)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("library: list %s: %w", kinds[kind].table, err)
	}
	return out, nil
}

// collection reads one of the user's shelves or tags.
func (s *Service) collection(ctx context.Context, userID int64, c CollectionID) (Collection, error) {
	k := kinds[c.Kind]
	got, err := scanCollection(s.db.QueryRowContext(ctx,
		selectCollections(c.Kind)+` WHERE c.id = $1 AND c.user_id = $2`, c.ID, userID), c.Kind)
	if errors.Is(err, sql.ErrNoRows) {
		return Collection{}, k.notFound
	}
	if err != nil {
		return Collection{}, fmt.Errorf("library: get %s: %w", k.table, err)
	}
	return got, nil
}

// checkOwned returns ErrShelfNotFound or ErrTagNotFound unless the user
// has this shelf or tag.
func checkOwned(ctx context.Context, q queryer, userID int64, c CollectionID) error {
	k := kinds[c.Kind]
	var ok bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM `+k.table+` WHERE id = $1 AND user_id = $2)`, c.ID, userID).Scan(&ok)
	if err != nil {
		return fmt.Errorf("library: check %s: %w", k.table, err)
	}
	if !ok {
		return k.notFound
	}
	return nil
}

// CreateCollection adds a shelf or tag. The name is trimmed. position is
// 0 to MaxPosition for a shelf, and 0 for a tag. It returns a
// *ValidationError for a bad name or position, and ErrShelfExists or
// ErrTagExists if the user has one with that name, ignoring case.
func (s *Service) CreateCollection(ctx context.Context, userID int64, kind CollectionKind, name string, position int) (Collection, error) {
	name, err := normalizeName(name)
	if err != nil {
		return Collection{}, err
	}
	if err := validatePosition(kind, position); err != nil {
		return Collection{}, err
	}
	id, err := insertCollection(ctx, s.db, userID, kind, name, position)
	if err != nil {
		return Collection{}, err
	}
	return Collection{Kind: kind, ID: id, Name: name, Position: position}, nil
}

// insertCollection stores a new shelf or tag, already validated, and
// returns its id. A name the user already has, ignoring case, trips the
// unique index on (user_id, lower(name)); ON CONFLICT DO NOTHING then
// returns no row.
func insertCollection(ctx context.Context, q queryer, userID int64, kind CollectionKind, name string, position int) (int64, error) {
	var row *sql.Row
	if kind == Shelf {
		row = q.QueryRowContext(ctx,
			`INSERT INTO shelves (user_id, name, position) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING RETURNING id`,
			userID, name, position)
	} else {
		row = q.QueryRowContext(ctx,
			`INSERT INTO tags (user_id, name) VALUES ($1, $2) ON CONFLICT DO NOTHING RETURNING id`,
			userID, name)
	}
	var id int64
	err := row.Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, kinds[kind].exists
	}
	if err != nil {
		return 0, fmt.Errorf("library: create %s: %w", kinds[kind].table, err)
	}
	return id, nil
}

// UpdateCollection renames a shelf or tag, or moves a shelf. It returns a
// *ValidationError, ErrShelfNotFound or ErrTagNotFound, or ErrShelfExists
// or ErrTagExists if another of the user's has the new name.
func (s *Service) UpdateCollection(ctx context.Context, userID int64, c CollectionID, p CollectionPatch) (Collection, error) {
	k := kinds[c.Kind]
	var newName string
	if p.Name != nil {
		var err error
		if newName, err = normalizeName(*p.Name); err != nil {
			return Collection{}, err
		}
	}
	if p.Position != nil {
		if err := validatePosition(c.Kind, *p.Position); err != nil {
			return Collection{}, err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Collection{}, fmt.Errorf("library: begin update %s: %w", k.table, err)
	}
	defer tx.Rollback()
	if err := checkOwned(ctx, tx, userID, c); err != nil {
		return Collection{}, err
	}
	if p.Name != nil {
		// Another of the user's shelves or tags may have this name. The
		// same one may: renaming "sci-fi" to "Sci-Fi" is allowed.
		var taken bool
		err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM `+k.table+` WHERE user_id = $1 AND lower(name) = lower($2) AND id <> $3)`,
			userID, newName, c.ID).Scan(&taken)
		if err != nil {
			return Collection{}, fmt.Errorf("library: update %s: %w", k.table, err)
		}
		if taken {
			return Collection{}, k.exists
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE `+k.table+` SET name = $1 WHERE id = $2 AND user_id = $3`, newName, c.ID, userID); err != nil {
			return Collection{}, fmt.Errorf("library: rename %s: %w", k.table, err)
		}
	}
	if p.Position != nil && c.Kind == Shelf {
		if _, err := tx.ExecContext(ctx,
			`UPDATE shelves SET position = $1 WHERE id = $2 AND user_id = $3`, *p.Position, c.ID, userID); err != nil {
			return Collection{}, fmt.Errorf("library: move shelf: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Collection{}, fmt.Errorf("library: commit update %s: %w", k.table, err)
	}
	return s.collection(ctx, userID, c)
}

// DeleteCollection deletes a shelf or tag. Its links go with it (the
// foreign keys cascade); the books stay in the library. It returns
// ErrShelfNotFound or ErrTagNotFound if the user has no such shelf or tag.
func (s *Service) DeleteCollection(ctx context.Context, userID int64, c CollectionID) error {
	k := kinds[c.Kind]
	res, err := s.db.ExecContext(ctx, `DELETE FROM `+k.table+` WHERE id = $1 AND user_id = $2`, c.ID, userID)
	if err != nil {
		return fmt.Errorf("library: delete %s: %w", k.table, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("library: delete %s: %w", k.table, err)
	}
	if n == 0 {
		return k.notFound
	}
	return nil
}

// AddToCollection puts a book on a shelf or tags it, adding the book to
// the library first if it isn't there (the anchor rule). Adding it twice
// changes nothing. It returns ErrShelfNotFound, ErrTagNotFound or
// ErrBookNotFound.
func (s *Service) AddToCollection(ctx context.Context, userID int64, c CollectionID, bookID int64) error {
	table := kinds[c.Kind].table
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("library: begin add to %s: %w", table, err)
	}
	defer tx.Rollback()
	if err := checkOwned(ctx, tx, userID, c); err != nil {
		return err
	}
	workID, _, err := s.ensureEntry(ctx, tx, userID, bookID)
	if err != nil {
		return err
	}
	if err := s.insertLink(ctx, tx, userID, c, workID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("library: commit add to %s: %w", table, err)
	}
	return nil
}

// AddToNamedCollection puts a book on the user's shelf, or gives it the
// user's tag, with this name (ignoring case). It creates the shelf or tag
// if needed, and adds the book to the library if it isn't there. It
// returns the shelf or tag, a *ValidationError for a bad name, or
// ErrBookNotFound.
func (s *Service) AddToNamedCollection(ctx context.Context, userID int64, kind CollectionKind, name string, bookID int64) (Collection, error) {
	name, err := normalizeName(name)
	if err != nil {
		return Collection{}, err
	}
	table := kinds[kind].table
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Collection{}, fmt.Errorf("library: begin add to %s: %w", table, err)
	}
	defer tx.Rollback()
	// Anchor first, so an unknown book creates no shelf or tag.
	workID, _, err := s.ensureEntry(ctx, tx, userID, bookID)
	if err != nil {
		return Collection{}, err
	}
	c, err := s.linkNamed(ctx, tx, userID, kind, name, workID)
	if err != nil {
		return Collection{}, err
	}
	if err := tx.Commit(); err != nil {
		return Collection{}, fmt.Errorf("library: commit add to %s: %w", table, err)
	}
	return s.collection(ctx, userID, c)
}

// linkNamed links a work to the user's shelf or tag with this name
// (already normalized), ignoring case, creating it if needed. The caller
// has already ensured the library entry.
func (s *Service) linkNamed(ctx context.Context, tx *sql.Tx, userID int64, kind CollectionKind, name string, workID int64) (CollectionID, error) {
	c := CollectionID{Kind: kind}
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM `+kinds[kind].table+` WHERE user_id = $1 AND lower(name) = lower($2)`, userID, name).Scan(&c.ID)
	if errors.Is(err, sql.ErrNoRows) {
		c.ID, err = insertCollection(ctx, tx, userID, kind, name, 0)
	}
	if err != nil {
		return CollectionID{}, fmt.Errorf("library: find or create %s: %w", kinds[kind].table, err)
	}
	return c, s.insertLink(ctx, tx, userID, c, workID)
}

// insertLink links a work to a shelf or tag inside tx. The caller has
// already ensured the library entry. Linking twice changes nothing.
func (s *Service) insertLink(ctx context.Context, tx *sql.Tx, userID int64, c CollectionID, workID int64) error {
	var err error
	if c.Kind == Shelf {
		_, err = tx.ExecContext(ctx,
			`INSERT INTO shelf_books (shelf_id, user_id, work_id, added_at) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
			c.ID, userID, workID, s.now().UTC())
	} else {
		_, err = tx.ExecContext(ctx,
			`INSERT INTO book_tags (tag_id, user_id, work_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
			c.ID, userID, workID)
	}
	if err != nil {
		return fmt.Errorf("library: add to %s: %w", kinds[c.Kind].table, err)
	}
	return nil
}

// RemoveFromCollection takes a book off a shelf or removes a tag from it;
// the book stays in the library. It is not an error if the book wasn't
// linked, or isn't in the library. It returns ErrShelfNotFound or
// ErrTagNotFound if the user has no such shelf or tag.
func (s *Service) RemoveFromCollection(ctx context.Context, userID int64, c CollectionID, bookID int64) error {
	if err := checkOwned(ctx, s.db, userID, c); err != nil {
		return err
	}
	k := kinds[c.Kind]
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM `+k.links+` WHERE `+k.idColumn+` = $1 AND user_id = $2
		 AND work_id = (SELECT work_id FROM books WHERE id = $3)`,
		c.ID, userID, bookID); err != nil {
		return fmt.Errorf("library: remove from %s: %w", k.table, err)
	}
	return nil
}
