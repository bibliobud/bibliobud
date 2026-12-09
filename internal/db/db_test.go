package db

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOpenCreatesParentDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a", "b", "bibliobud.db")
	conn, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file not created: %v", err)
	}
}

func TestOpenRejectsBadPaths(t *testing.T) {
	for _, path := range []string{"", ":memory:", "file:x.db", filepath.Join(t.TempDir(), "x?mode=ro")} {
		if conn, err := Open(t.Context(), path); err == nil {
			conn.Close()
			t.Errorf("Open(%q) succeeded, want error", path)
		}
	}
}

// TestConnectionSettings checks the settings on several connections at
// once, since the pool opens more than one.
func TestConnectionSettings(t *testing.T) {
	conn, err := Open(t.Context(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	ctx := t.Context()
	for i := range 3 {
		c, err := conn.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()

		var mode string
		var fk, busy, sync int
		if err := c.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy); err != nil {
			t.Fatal(err)
		}
		if err := c.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&sync); err != nil {
			t.Fatal(err)
		}
		if mode != "wal" || fk != 1 || busy != int(busyTimeout.Milliseconds()) || sync != 1 {
			t.Errorf("conn %d: journal_mode=%s foreign_keys=%d busy_timeout=%d synchronous=%d",
				i, mode, fk, busy, sync)
		}
	}
}

// TestTimes checks that times are stored in UTC in one text format that
// sorts in time order, and that DATE and TIMESTAMP columns scan into
// time.Time.
func TestTimes(t *testing.T) {
	conn, err := Open(t.Context(), filepath.Join(t.TempDir(), "x.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := t.Context()

	if _, err := conn.ExecContext(ctx, `CREATE TABLE ts (n INTEGER, at TIMESTAMP, d DATE)`); err != nil {
		t.Fatal(err)
	}
	est := time.FixedZone("EST", -5*60*60)
	base := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	// Inserted out of order, with mixed zones and fractional seconds.
	times := []time.Time{
		base.Add(1500 * time.Millisecond),
		base.In(est),
		base.Add(time.Second),
		base.Add(1050 * time.Millisecond),
	}
	for i, at := range times {
		if _, err := conn.ExecContext(ctx, `INSERT INTO ts (n, at, d) VALUES ($1, $2, $3)`, i, at, "2026-03-04"); err != nil {
			t.Fatal(err)
		}
	}

	var raw string
	if err := conn.QueryRowContext(ctx, `SELECT CAST(at AS TEXT) FROM ts WHERE n = 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if want := "2026-03-04 10:00:00+00:00"; raw != want {
		t.Errorf("stored %q, want %q", raw, want)
	}

	rows, err := conn.QueryContext(ctx, `SELECT n, at, d FROM ts ORDER BY at`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var order []int
	for rows.Next() {
		var n int
		var at, d time.Time
		if err := rows.Scan(&n, &at, &d); err != nil {
			t.Fatal(err)
		}
		if !at.Equal(times[n]) {
			t.Errorf("row %d: at = %v, want %v", n, at, times[n])
		}
		if want := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC); !d.Equal(want) {
			t.Errorf("row %d: d = %v, want %v", n, d, want)
		}
		order = append(order, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []int{1, 2, 3, 0} // 10:00:00, 10:00:01, 10:00:01.05, 10:00:01.5
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order = %v, want %v", order, want)
		}
	}
}
