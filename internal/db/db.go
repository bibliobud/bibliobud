// Package db opens the SQLite database and applies the embedded schema
// migrations.
//
// SQL in migrations/ and in the packages that query the database is kept
// valid on both SQLite and PostgreSQL (see "Schema notes" in
// docs/design.md). Everything SQLite-specific, such as pragmas and pool
// settings, lives in this file.
package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// busyTimeout is how long a connection waits for another connection's
// write lock before failing with SQLITE_BUSY.
const busyTimeout = 5 * time.Second

// maxOpenConns bounds the pool. WAL lets readers run alongside the single
// writer; writers queue on the busy timeout.
const maxOpenConns = 8

// Open opens the SQLite database at path, creating the file and its parent
// directory if they are missing. It does not run migrations; call Migrate.
//
// Every connection has foreign keys on, WAL journaling, a busy timeout and
// temporary data in memory, and stores times in UTC. Transactions begin
// IMMEDIATE, so a transaction takes the write lock when it starts and waits
// for it, rather than failing with SQLITE_BUSY when a read turns into a
// write. Run read-only queries outside a transaction so they don't take
// that lock.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	if path == "" {
		return nil, fmt.Errorf("db: empty database path")
	}
	if strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf("db: database path %q must not contain '?'", path)
	}
	// Each pooled connection would get its own empty in-memory database.
	if path == ":memory:" || strings.HasPrefix(path, "file:") {
		return nil, fmt.Errorf("db: database path %q must be a file path, not :memory: or a file: URI", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("db: create directory: %w", err)
	}

	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", path, err)
	}
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxOpenConns)

	if err := check(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("db: open %s: %w", path, err)
	}
	return db, nil
}

// dsn builds the modernc.org/sqlite data source name. The driver applies
// these settings to every new connection.
func dsn(path string) string {
	q := url.Values{}
	q.Set("_busy_timeout", fmt.Sprint(busyTimeout.Milliseconds()))
	q.Set("_journal_mode", "WAL")
	q.Set("_synchronous", "NORMAL")
	q.Set("_foreign_keys", "1")
	q.Set("_txlock", "immediate")
	// Keep temporary data in memory: large statements, such as a migration
	// that rebuilds a table, otherwise need a writable temp directory, and
	// a container run with --read-only has none.
	q.Set("_pragma", "temp_store(MEMORY)")
	// Write time.Time values as "2006-01-02 15:04:05.999999999-07:00" in
	// UTC, so every stored timestamp has one offset and sorts as text in
	// time order. Columns declared DATE or TIMESTAMP scan back as
	// time.Time.
	q.Set("_time_format", "sqlite")
	q.Set("_timezone", "UTC")
	return path + "?" + q.Encode()
}

// check confirms the connection works and the settings took effect.
func check(ctx context.Context, db *sql.DB) error {
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		return err
	}
	if !strings.EqualFold(mode, "wal") {
		return fmt.Errorf("journal_mode is %q, want wal", mode)
	}
	var fk int
	if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
		return err
	}
	if fk != 1 {
		return fmt.Errorf("foreign_keys is off")
	}
	var temp int
	if err := db.QueryRowContext(ctx, "PRAGMA temp_store").Scan(&temp); err != nil {
		return err
	}
	if temp != 2 {
		return fmt.Errorf("temp_store is %d, want 2 (memory)", temp)
	}
	return nil
}
