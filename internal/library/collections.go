package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Shelves and tags are both named, per-user collections of library
// entries. They share one implementation: a kind holds the SQL that
// differs between them. Its strings are constants, never user input.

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

// Shelf is one of a user's shelves. Shelves sort by Position, then name
// ignoring case.
type Shelf struct {
	ID        int64
	Name      string
	Position  int
	BookCount int
}

// Tag is one of a user's tags. Tags sort by name ignoring case.
type Tag struct {
	ID        int64
	Name      string
	BookCount int
}

type kind struct {
	table    string // shelves or tags
	link     string // shelf_books or book_tags
	col      string // the link table's column naming the shelf or tag
	position string // the position column, or "0" for tags
	order    string
	insert   string // $1 user_id, $2 name, $3 position (shelves only)
	addLink  string // $1 shelf or tag id, $2 user_id, $3 book_id, $4 added_at (shelves only)
	notFound error
	exists   error
}

var (
	shelfKind = &kind{
		table: "shelves", link: "shelf_books", col: "shelf_id", position: "c.position",
		order:    "c.position, lower(c.name), c.id",
		insert:   `INSERT INTO shelves (user_id, name, position) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING RETURNING id`,
		addLink:  `INSERT INTO shelf_books (shelf_id, user_id, book_id, added_at) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		notFound: ErrShelfNotFound, exists: ErrShelfExists,
	}
	tagKind = &kind{
		table: "tags", link: "book_tags", col: "tag_id", position: "0",
		order:    "lower(c.name), c.id",
		insert:   `INSERT INTO tags (user_id, name) VALUES ($1, $2) ON CONFLICT DO NOTHING RETURNING id`,
		addLink:  `INSERT INTO book_tags (tag_id, user_id, book_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		notFound: ErrTagNotFound, exists: ErrTagExists,
	}
)

// collection is a shelf or a tag. Position is 0 for tags.
type collection struct {
	ID        int64
	Name      string
	Position  int
	BookCount int
}

func (c collection) shelf() Shelf { return Shelf(c) }
func (c collection) tag() Tag     { return Tag{c.ID, c.Name, c.BookCount} }

func (k *kind) selectFrom() string {
	return `SELECT c.id, c.name, ` + k.position + `,
		(SELECT count(*) FROM ` + k.link + ` l WHERE l.` + k.col + ` = c.id)
		FROM ` + k.table + ` c`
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

func validatePosition(p int) error {
	if p < 0 || p > MaxPosition {
		return &ValidationError{"position", fmt.Sprintf("must be a whole number from 0 to %d", MaxPosition)}
	}
	return nil
}

func (k *kind) list(ctx context.Context, db *sql.DB, userID int64) ([]collection, error) {
	rows, err := db.QueryContext(ctx, k.selectFrom()+` WHERE c.user_id = $1 ORDER BY `+k.order, userID)
	if err != nil {
		return nil, fmt.Errorf("library: list %s: %w", k.table, err)
	}
	defer rows.Close()
	out := []collection{}
	for rows.Next() {
		var c collection
		if err := rows.Scan(&c.ID, &c.Name, &c.Position, &c.BookCount); err != nil {
			return nil, fmt.Errorf("library: list %s: %w", k.table, err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("library: list %s: %w", k.table, err)
	}
	return out, nil
}

func (k *kind) get(ctx context.Context, q queryer, userID, id int64) (collection, error) {
	var c collection
	err := q.QueryRowContext(ctx, k.selectFrom()+` WHERE c.id = $1 AND c.user_id = $2`, id, userID).
		Scan(&c.ID, &c.Name, &c.Position, &c.BookCount)
	if errors.Is(err, sql.ErrNoRows) {
		return collection{}, k.notFound
	}
	if err != nil {
		return collection{}, fmt.Errorf("library: get %s: %w", k.table, err)
	}
	return c, nil
}

// owned reports whether the user has a shelf or tag with this id.
func (k *kind) owned(ctx context.Context, q queryer, userID, id int64) (bool, error) {
	var ok bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM `+k.table+` WHERE id = $1 AND user_id = $2)`, id, userID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("library: check %s: %w", k.table, err)
	}
	return ok, nil
}

func (k *kind) insertArgs(userID int64, name string, position int) []any {
	if k == shelfKind {
		return []any{userID, name, position}
	}
	return []any{userID, name}
}

// create adds a shelf or tag. A name the user already has, ignoring case,
// trips the unique index on (user_id, lower(name)); ON CONFLICT DO NOTHING
// then returns no row.
func (k *kind) create(ctx context.Context, db *sql.DB, userID int64, name string, position int) (collection, error) {
	name, err := normalizeName(name)
	if err != nil {
		return collection{}, err
	}
	if err := validatePosition(position); err != nil {
		return collection{}, err
	}
	var id int64
	err = db.QueryRowContext(ctx, k.insert, k.insertArgs(userID, name, position)...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return collection{}, k.exists
	}
	if err != nil {
		return collection{}, fmt.Errorf("library: create %s: %w", k.table, err)
	}
	return collection{ID: id, Name: name, Position: position}, nil
}

// update renames and, for shelves, moves a shelf or tag. A nil field is
// left as it is.
func (k *kind) update(ctx context.Context, db *sql.DB, userID, id int64, name *string, position *int) (collection, error) {
	var sets []string
	var args []any
	set := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, col+" = $"+strconv.Itoa(len(args)))
	}
	var newName string
	if name != nil {
		n, err := normalizeName(*name)
		if err != nil {
			return collection{}, err
		}
		newName = n
		set("name", n)
	}
	if position != nil {
		if err := validatePosition(*position); err != nil {
			return collection{}, err
		}
		set("position", *position)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return collection{}, fmt.Errorf("library: begin update %s: %w", k.table, err)
	}
	defer tx.Rollback()
	if ok, err := k.owned(ctx, tx, userID, id); err != nil {
		return collection{}, err
	} else if !ok {
		return collection{}, k.notFound
	}
	if name != nil {
		// Another of the user's shelves or tags may have this name. The
		// same one may: renaming "sci-fi" to "Sci-Fi" is allowed.
		var taken bool
		err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM `+k.table+` WHERE user_id = $1 AND lower(name) = lower($2) AND id <> $3)`,
			userID, newName, id).Scan(&taken)
		if err != nil {
			return collection{}, fmt.Errorf("library: update %s: %w", k.table, err)
		}
		if taken {
			return collection{}, k.exists
		}
	}
	if len(sets) > 0 {
		n := len(args)
		args = append(args, id, userID)
		if _, err := tx.ExecContext(ctx,
			`UPDATE `+k.table+` SET `+strings.Join(sets, ", ")+
				` WHERE id = $`+strconv.Itoa(n+1)+` AND user_id = $`+strconv.Itoa(n+2), args...); err != nil {
			return collection{}, fmt.Errorf("library: update %s: %w", k.table, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return collection{}, fmt.Errorf("library: commit update %s: %w", k.table, err)
	}
	return k.get(ctx, db, userID, id)
}

// remove deletes a shelf or tag. Its links go with it (the foreign keys
// cascade); the books stay in the library.
func (k *kind) remove(ctx context.Context, db *sql.DB, userID, id int64) error {
	res, err := db.ExecContext(ctx, `DELETE FROM `+k.table+` WHERE id = $1 AND user_id = $2`, id, userID)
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

// insertLink links a book to a shelf or tag inside tx, anchoring the
// library entry first. Linking twice changes nothing.
func (s *Service) insertLink(ctx context.Context, tx *sql.Tx, k *kind, userID, id, bookID int64) error {
	if _, err := s.ensureEntry(ctx, tx, userID, bookID); err != nil {
		return err
	}
	args := []any{id, userID, bookID}
	if k == shelfKind {
		args = append(args, s.now().UTC())
	}
	if _, err := tx.ExecContext(ctx, k.addLink, args...); err != nil {
		return fmt.Errorf("library: add to %s: %w", k.table, err)
	}
	return nil
}

// addLink puts a book on a shelf or tags it, adding the book to the
// library first if it isn't there.
func (s *Service) addLink(ctx context.Context, k *kind, userID, id, bookID int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("library: begin add to %s: %w", k.table, err)
	}
	defer tx.Rollback()
	if ok, err := k.owned(ctx, tx, userID, id); err != nil {
		return err
	} else if !ok {
		return k.notFound
	}
	if err := s.insertLink(ctx, tx, k, userID, id, bookID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("library: commit add to %s: %w", k.table, err)
	}
	return nil
}

// addLinkNamed links a book to the user's shelf or tag with this name
// (ignoring case), creating it if it doesn't exist.
func (s *Service) addLinkNamed(ctx context.Context, k *kind, userID, bookID int64, name string) (collection, error) {
	name, err := normalizeName(name)
	if err != nil {
		return collection{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return collection{}, fmt.Errorf("library: begin add to %s: %w", k.table, err)
	}
	defer tx.Rollback()
	// Anchor first, so an unknown book creates no shelf or tag.
	if _, err := s.ensureEntry(ctx, tx, userID, bookID); err != nil {
		return collection{}, err
	}
	id, err := k.findOrCreate(ctx, tx, userID, name)
	if err != nil {
		return collection{}, err
	}
	if err := s.insertLink(ctx, tx, k, userID, id, bookID); err != nil {
		return collection{}, err
	}
	if err := tx.Commit(); err != nil {
		return collection{}, fmt.Errorf("library: commit add to %s: %w", k.table, err)
	}
	return k.get(ctx, s.db, userID, id)
}

// findOrCreate returns the id of the user's shelf or tag with this name
// (already normalized), ignoring case, creating it inside tx if needed.
func (k *kind) findOrCreate(ctx context.Context, tx *sql.Tx, userID int64, name string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx,
		`SELECT id FROM `+k.table+` WHERE user_id = $1 AND lower(name) = lower($2)`, userID, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx, k.insert, k.insertArgs(userID, name, 0)...).Scan(&id)
	}
	if err != nil {
		return 0, fmt.Errorf("library: find or create %s: %w", k.table, err)
	}
	return id, nil
}

// removeLink takes a book off a shelf or removes a tag from it. It is not
// an error if the book wasn't linked, or isn't in the library.
func (s *Service) removeLink(ctx context.Context, k *kind, userID, id, bookID int64) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM `+k.link+` WHERE `+k.col+` = $1 AND user_id = $2 AND book_id = $3`, id, userID, bookID)
	if err != nil {
		return fmt.Errorf("library: remove from %s: %w", k.table, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("library: remove from %s: %w", k.table, err)
	}
	if n > 0 {
		return nil
	}
	ok, err := k.owned(ctx, s.db, userID, id)
	if err != nil {
		return err
	}
	if !ok {
		return k.notFound
	}
	return nil
}

func shelves(cs []collection) []Shelf {
	out := make([]Shelf, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.shelf())
	}
	return out
}

func tags(cs []collection) []Tag {
	out := make([]Tag, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.tag())
	}
	return out
}

// Shelves returns the user's shelves with their book counts, by position
// and then name. It is empty, not nil, when there are none.
func (s *Service) Shelves(ctx context.Context, userID int64) ([]Shelf, error) {
	cs, err := shelfKind.list(ctx, s.db, userID)
	return shelves(cs), err
}

// Shelf returns one of the user's shelves, or ErrShelfNotFound.
func (s *Service) Shelf(ctx context.Context, userID, shelfID int64) (Shelf, error) {
	c, err := shelfKind.get(ctx, s.db, userID, shelfID)
	return c.shelf(), err
}

// ShelfInput is a new shelf. Position is 0 to MaxPosition.
type ShelfInput struct {
	Name     string
	Position int
}

// CreateShelf adds a shelf. The name is trimmed. It returns a
// *ValidationError for a bad name or position and ErrShelfExists if the
// user has a shelf with that name, ignoring case.
func (s *Service) CreateShelf(ctx context.Context, userID int64, in ShelfInput) (Shelf, error) {
	c, err := shelfKind.create(ctx, s.db, userID, in.Name, in.Position)
	return c.shelf(), err
}

// ShelfPatch changes some fields of a shelf. A nil field is left as it is.
type ShelfPatch struct {
	Name     *string
	Position *int
}

// UpdateShelf renames or moves a shelf. It returns a *ValidationError,
// ErrShelfNotFound, or ErrShelfExists if another of the user's shelves
// has the new name.
func (s *Service) UpdateShelf(ctx context.Context, userID, shelfID int64, p ShelfPatch) (Shelf, error) {
	c, err := shelfKind.update(ctx, s.db, userID, shelfID, p.Name, p.Position)
	return c.shelf(), err
}

// DeleteShelf deletes a shelf. Its books stay in the library. It returns
// ErrShelfNotFound if the user has no such shelf.
func (s *Service) DeleteShelf(ctx context.Context, userID, shelfID int64) error {
	return shelfKind.remove(ctx, s.db, userID, shelfID)
}

// AddToShelf puts a book on one of the user's shelves, adding it to the
// library first if it isn't there (the anchor rule). Adding it twice
// changes nothing. It returns ErrShelfNotFound or ErrBookNotFound.
func (s *Service) AddToShelf(ctx context.Context, userID, shelfID, bookID int64) error {
	return s.addLink(ctx, shelfKind, userID, shelfID, bookID)
}

// AddToShelfNamed puts a book on the user's shelf with this name
// (ignoring case), creating the shelf if needed, and adds the book to the
// library if it isn't there. It returns the shelf, a *ValidationError for
// a bad name, or ErrBookNotFound.
func (s *Service) AddToShelfNamed(ctx context.Context, userID, bookID int64, name string) (Shelf, error) {
	c, err := s.addLinkNamed(ctx, shelfKind, userID, bookID, name)
	return c.shelf(), err
}

// RemoveFromShelf takes a book off a shelf; the book stays in the
// library. A book that isn't on the shelf is not an error. It returns
// ErrShelfNotFound if the user has no such shelf.
func (s *Service) RemoveFromShelf(ctx context.Context, userID, shelfID, bookID int64) error {
	return s.removeLink(ctx, shelfKind, userID, shelfID, bookID)
}

// Tags returns the user's tags with their book counts, by name. It is
// empty, not nil, when there are none.
func (s *Service) Tags(ctx context.Context, userID int64) ([]Tag, error) {
	cs, err := tagKind.list(ctx, s.db, userID)
	return tags(cs), err
}

// Tag returns one of the user's tags, or ErrTagNotFound.
func (s *Service) Tag(ctx context.Context, userID, tagID int64) (Tag, error) {
	c, err := tagKind.get(ctx, s.db, userID, tagID)
	return c.tag(), err
}

// CreateTag adds a tag. The name is trimmed. It returns a
// *ValidationError for a bad name and ErrTagExists if the user has a tag
// with that name, ignoring case.
func (s *Service) CreateTag(ctx context.Context, userID int64, name string) (Tag, error) {
	c, err := tagKind.create(ctx, s.db, userID, name, 0)
	return c.tag(), err
}

// RenameTag renames a tag. It returns a *ValidationError, ErrTagNotFound,
// or ErrTagExists if another of the user's tags has the new name.
func (s *Service) RenameTag(ctx context.Context, userID, tagID int64, name string) (Tag, error) {
	c, err := tagKind.update(ctx, s.db, userID, tagID, &name, nil)
	return c.tag(), err
}

// DeleteTag deletes a tag and removes it from every book. It returns
// ErrTagNotFound if the user has no such tag.
func (s *Service) DeleteTag(ctx context.Context, userID, tagID int64) error {
	return tagKind.remove(ctx, s.db, userID, tagID)
}

// TagBook tags a book, adding it to the library first if it isn't there
// (the anchor rule). Tagging twice changes nothing. It returns
// ErrTagNotFound or ErrBookNotFound.
func (s *Service) TagBook(ctx context.Context, userID, bookID, tagID int64) error {
	return s.addLink(ctx, tagKind, userID, tagID, bookID)
}

// TagBookNamed tags a book with the user's tag of this name (ignoring
// case), creating the tag if needed, and adds the book to the library if
// it isn't there. It returns the tag, a *ValidationError for a bad name,
// or ErrBookNotFound.
func (s *Service) TagBookNamed(ctx context.Context, userID, bookID int64, name string) (Tag, error) {
	c, err := s.addLinkNamed(ctx, tagKind, userID, bookID, name)
	return c.tag(), err
}

// UntagBook removes a tag from a book. A book without the tag is not an
// error. It returns ErrTagNotFound if the user has no such tag.
func (s *Service) UntagBook(ctx context.Context, userID, bookID, tagID int64) error {
	return s.removeLink(ctx, tagKind, userID, tagID, bookID)
}
