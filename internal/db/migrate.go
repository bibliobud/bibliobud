package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// migration is one numbered schema change, read from NNNN_name.sql.
type migration struct {
	version int
	name    string
	sql     string
}

// Migrate applies every embedded migration the database doesn't have yet,
// in version order, all in one transaction. If one fails, the database
// stays as it was, so the version that last ran on it still opens it.
// Running Migrate again is a no-op. It refuses a database whose schema is
// newer than this binary. It returns the schema version the database is at
// afterwards.
func Migrate(ctx context.Context, db *sql.DB) (int, error) {
	sub, err := fs.Sub(migrationFS, "migrations")
	if err != nil {
		return 0, err
	}
	return migrate(ctx, db, sub)
}

func migrate(ctx context.Context, db *sql.DB, fsys fs.FS) (int, error) {
	migs, err := loadMigrations(fsys)
	if err != nil {
		return 0, err
	}
	latest := 0
	if len(migs) > 0 {
		latest = migs[len(migs)-1].version
	}

	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
	version    INTEGER   PRIMARY KEY,
	name       TEXT      NOT NULL,
	applied_at TIMESTAMP NOT NULL
)`); err != nil {
		return 0, fmt.Errorf("db: create schema_migrations: %w", err)
	}

	if err := checkKnown(ctx, db, migs, latest); err != nil {
		return 0, err
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("db: begin migrations: %w", err)
	}
	defer tx.Rollback()
	for _, m := range migs {
		if err := apply(ctx, tx, m); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("db: commit migrations: %w", err)
	}
	return schemaVersion(ctx, db)
}

// apply runs one migration, unless it is already recorded. The check
// happens inside the transaction, which holds the write lock, so two
// processes starting at once can't both apply it.
func apply(ctx context.Context, tx *sql.Tx, m migration) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = $1`, m.version).Scan(&n); err != nil {
		return fmt.Errorf("db: migration %04d_%s: %w", m.version, m.name, err)
	}
	if n > 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return fmt.Errorf("db: migration %04d_%s: %w", m.version, m.name, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name, applied_at) VALUES ($1, $2, $3)`,
		m.version, m.name, time.Now()); err != nil {
		return fmt.Errorf("db: migration %04d_%s: record: %w", m.version, m.name, err)
	}
	return nil
}

// checkKnown refuses a database that has a migration this binary doesn't
// have: a newer release's, or one from another branch.
func checkKnown(ctx context.Context, db *sql.DB, migs []migration, latest int) error {
	known := make(map[int]bool, len(migs))
	for _, m := range migs {
		known[m.version] = true
	}
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("db: read schema_migrations: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			return fmt.Errorf("db: read schema_migrations: %w", err)
		}
		if v > latest {
			return fmt.Errorf("db: database schema version %d is newer than this binary supports (%d); upgrade BiblioBud", v, latest)
		}
		if !known[v] {
			return fmt.Errorf("db: database has migration %d, which this binary doesn't know", v)
		}
	}
	return rows.Err()
}

func schemaVersion(ctx context.Context, db *sql.DB) (int, error) {
	var v sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&v); err != nil {
		return 0, fmt.Errorf("db: read schema version: %w", err)
	}
	return int(v.Int64), nil
}

// loadMigrations reads every *.sql file in the root of fsys, sorted by
// version. Names must look like 0001_init.sql: a positive number, an
// underscore and a name. Versions must be unique.
func loadMigrations(fsys fs.FS) ([]migration, error) {
	paths, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, err
	}
	var migs []migration
	for _, p := range paths {
		base := strings.TrimSuffix(path.Base(p), ".sql")
		num, name, ok := strings.Cut(base, "_")
		if !ok || name == "" || num == "" {
			return nil, fmt.Errorf("db: migration file %q: want NNNN_name.sql", p)
		}
		v, err := strconv.Atoi(num)
		if err != nil || v <= 0 || strings.TrimLeft(num, "0123456789") != "" {
			return nil, fmt.Errorf("db: migration file %q: want NNNN_name.sql", p)
		}
		body, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil, err
		}
		migs = append(migs, migration{version: v, name: name, sql: string(body)})
	}
	slices.SortFunc(migs, func(a, b migration) int { return a.version - b.version })
	for i := 1; i < len(migs); i++ {
		if migs[i].version == migs[i-1].version {
			return nil, fmt.Errorf("db: two migrations with version %d", migs[i].version)
		}
	}
	return migs, nil
}
