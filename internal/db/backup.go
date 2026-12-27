package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// Backup writes a copy of the database at path to the file dest, which must
// be missing or empty, and checks the copy. It returns the schema version of
// the copy. If it fails, dest may hold part of a copy.
//
// A server can use the database meanwhile: the copy is the database as it
// was at one moment, and nobody has to wait. It is one file, without a -wal
// file. The database itself is neither changed nor migrated, so a new
// version can back up an old version's database.
func Backup(ctx context.Context, path, dest string) (schema int, err error) {
	dest, err = filepath.Abs(dest)
	if err != nil {
		return 0, fmt.Errorf("db: %w", err)
	}
	src, err := openReadOnly(path)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	if _, err := src.ExecContext(ctx, `VACUUM INTO $1`, dest); err != nil {
		return 0, fmt.Errorf("db: copy %s: %w", path, err)
	}
	schema, err = checkCopy(ctx, dest)
	if err != nil {
		return 0, fmt.Errorf("db: check the copy of %s: %w", path, err)
	}
	return schema, nil
}

// checkCopy reads the whole database at path and returns its schema
// version, or an error if it is damaged or not a BiblioBud database.
func checkCopy(ctx context.Context, path string) (schema int, err error) {
	conn, err := openReadOnly(path)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	var result string // "ok", or the first problem
	if err := conn.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&result); err != nil {
		return 0, err
	}
	if result != "ok" {
		return 0, fmt.Errorf("it is damaged: %s", result)
	}
	var broken int
	if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&broken); err != nil {
		return 0, err
	}
	if broken > 0 {
		return 0, fmt.Errorf("it is damaged: %d rows refer to missing rows", broken)
	}
	schema, err = schemaVersion(ctx, conn)
	if err != nil {
		return 0, fmt.Errorf("is it a BiblioBud database? %w", err)
	}
	if schema == 0 {
		return 0, fmt.Errorf("it has no schema version")
	}
	return schema, nil
}

// openReadOnly opens an existing database. Unlike Open, it can't create or
// change one.
func openReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("db: %w", err)
	}
	// SQLite only reads mode=ro from a URI: file:///data/bibliobud.db, or
	// file:///C:/data/bibliobud.db on Windows.
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(abs), "/")}
	q := url.Values{}
	q.Set("mode", "ro")
	q.Set("_busy_timeout", fmt.Sprint(busyTimeout.Milliseconds()))
	uri.RawQuery = q.Encode()
	conn, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", path, err)
	}
	return conn, nil
}
