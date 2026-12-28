package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
)

func TestCutBackup(t *testing.T) {
	tests := []struct {
		args string // separated by spaces; '' is an empty one
		dest string
		rest string
		bad  bool
	}{
		{"", "", "", false},
		{"--db a.db", "", "--db a.db", false},
		{"backup b.db", "b.db", "", false},
		{"backup b.db --db a.db", "b.db", "--db a.db", false},
		{"backup - --db a.db", "-", "--db a.db", false},
		{"backup --help", "", "--help", false},
		{"backup", "", "", true},
		{"backup ''", "", "", true}, // a script's empty variable must not start a server
		{"backup --db a.db b.db", "", "", true},
	}
	for _, tt := range tests {
		args := strings.Fields(tt.args)
		for i, a := range args {
			args[i] = strings.Trim(a, "'")
		}
		dest, rest, err := cutBackup(args)
		if dest != tt.dest || strings.Join(rest, " ") != tt.rest || (err != nil) != tt.bad {
			t.Errorf("cutBackup(%q) = %q, %q, %v", tt.args, dest, rest, err)
		}
	}
}

// backupFixture is a database with one user, alone in a directory.
func backupFixture(t *testing.T) (dbPath, token string) {
	t.Helper()
	dbPath = filepath.Join(t.TempDir(), "bibliobud.db")
	prepareDB(t, dbPath, func(conn *sql.DB) { _, token = authtest.Login(t, conn) })
	return dbPath, token
}

// requireFiles checks the names in a directory, leaving out the -wal and
// -shm files that SQLite adds to a database.
func requireFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), "-wal") && !strings.HasSuffix(e.Name(), "-shm") {
			got = append(got, e.Name())
		}
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("files in %s = %q, want %q", dir, got, want)
	}
}

// TestBackupServes backs up a running server, both ways, and starts a
// server on each copy: it must know the first server's user.
func TestBackupServes(t *testing.T) {
	dbPath, token := backupFixture(t)
	s := startRun(t, testConfig(dbPath))
	defer s.stop()

	out := t.TempDir()
	file, stream := filepath.Join(out, "odd ?#% name.db"), filepath.Join(out, "stream.db")
	if err := backup(t.Context(), dbPath, file, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("backup has mode %v, %v; only its owner may read it", info.Mode(), err)
	}
	var stdout bytes.Buffer
	if err := backup(t.Context(), dbPath, backupToStdout, &stdout, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stream, stdout.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	requireFiles(t, out, filepath.Base(file), filepath.Base(stream))
	requireFiles(t, filepath.Dir(dbPath), filepath.Base(dbPath))

	// The server's --db can't have a '?' in it.
	renamed := filepath.Join(out, "file.db")
	if err := os.Rename(file, renamed); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{renamed, stream} {
		restored := startRun(t, testConfig(path))
		restored.requireShelves(t, token, `"items":[]`)
		restored.stop()
		restored.requireCleanStop(t, path)
	}
}

type fullDisk struct{}

func (fullDisk) Write([]byte) (int, error) { return 0, errors.New("no space left") }

// TestBackupErrors checks that a failed backup changes no file and leaves
// none behind.
func TestBackupErrors(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	tests := []struct {
		name string
		ctx  context.Context
		dest string // in the database's directory, or "-"
		want string // in the error
	}{
		{"file exists", t.Context(), "old.db", "already exists"},
		{"the database itself", t.Context(), "bibliobud.db", "already exists"},
		{"no such directory", t.Context(), "missing/b.db", "missing"},
		{"stdout fails", t.Context(), "-", "no space left"},
		{"stopped", canceled, "b.db", "canceled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dbPath, _ := backupFixture(t)
			dir := filepath.Dir(dbPath)
			old := filepath.Join(dir, "old.db")
			if err := os.WriteFile(old, []byte("last week's"), 0o600); err != nil {
				t.Fatal(err)
			}
			dest := tt.dest
			if dest != backupToStdout {
				dest = filepath.Join(dir, dest)
			}
			err := backup(tt.ctx, dbPath, dest, fullDisk{}, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("backup = %v, want an error with %q", err, tt.want)
			}
			requireFiles(t, dir, "bibliobud.db", "old.db")
			if b, _ := os.ReadFile(old); string(b) != "last week's" {
				t.Errorf("the existing file changed: %q", b)
			}
		})
	}
}

func TestBackupExitCodes(t *testing.T) {
	dbPath, _ := backupFixture(t)
	dir := filepath.Dir(dbPath)
	dest := filepath.Join(dir, "b.db")
	for _, tt := range []struct {
		name string
		args []string
		code int
		want string // in the output
	}{
		{"written", []string{"backup", dest, "--db", dbPath}, 0, "wrote a checked backup"},
		{"exists", []string{"backup", dest, "--db", dbPath}, 1, "already exists"},
		{"no database", []string{"backup", dest + "2", "--db", dbPath + "x"}, 1, "backup failed"},
		{"no destination", []string{"backup"}, 2, "where to write"},
	} {
		t.Run(tt.name, func(t *testing.T) { requireExit(t, tt.args, tt.code, tt.want) })
	}
	requireFiles(t, dir, "bibliobud.db", "b.db")
}

// TestBackupClosedPipe checks that a reader that goes away doesn't kill the
// process before it removes its temporary file.
func TestBackupClosedPipe(t *testing.T) {
	dbPath, _ := backupFixture(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	defer w.Close()
	var out output
	cmd := command(t, &out, "backup", "-", "--db", dbPath)
	cmd.Stdout = w
	if err := cmd.Run(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Errorf("backup to a closed pipe: %v, want exit code 1:\n%s", err, out.String())
	}
	requireFiles(t, filepath.Dir(dbPath), "bibliobud.db")
}
