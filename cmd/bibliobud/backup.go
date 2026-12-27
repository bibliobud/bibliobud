package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/bibliobud/bibliobud/internal/db"
)

// backupToStdout is the destination that means standard output.
const backupToStdout = "-"

// cutBackup takes "backup <file>" off the front of the command line. dest is
// "" if the command isn't a backup; rest holds the settings.
func cutBackup(args []string) (dest string, rest []string, err error) {
	if len(args) == 0 || args[0] != "backup" {
		return "", args, nil
	}
	args = args[1:]
	if len(args) > 0 && slices.Contains([]string{"-h", "-help", "--help"}, args[0]) {
		return "", args, nil
	}
	if len(args) == 0 || args[0] == "" || args[0] != backupToStdout && strings.HasPrefix(args[0], "-") {
		return "", nil, errors.New(`backup: say where to write the copy, before any flags: a new file, or "-" for standard output`)
	}
	return args[0], args[1:], nil
}

// backup writes a checked copy of the database at dbPath to the new file
// dest, or to stdout, and reports it on log.
//
// It works on a temporary file and only renames a finished copy, so dest is
// never a partial one. For stdout, that file is next to the database, the
// one place where the server is sure to have room and permission to write.
func backup(ctx context.Context, dbPath, dest string, stdout, log io.Writer) error {
	dir := filepath.Dir(dbPath)
	if dest != backupToStdout {
		if err := requireMissing(dest); err != nil {
			return err
		}
		dir = filepath.Dir(dest)
	}
	// Only its owner can read it: it holds everyone's password hashes.
	tmp, err := os.CreateTemp(dir, ".bibliobud-backup-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())              // fails after the rename, as it should
	defer os.Remove(tmp.Name() + "-journal") // SQLite can leave it when the disk is full
	defer tmp.Close()

	schema, err := db.Backup(ctx, dbPath, tmp.Name())
	if err != nil {
		return err
	}
	info, err := tmp.Stat()
	if err != nil {
		return err
	}
	name := "standard output"
	if dest == backupToStdout {
		_, err = io.Copy(stdout, tmp)
	} else {
		name = dest
		err = finish(tmp, dest)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(log, "bibliobud: wrote a checked backup to %s (%d bytes, schema version %d)\n", name, info.Size(), schema)
	return nil
}

// finish saves tmp to disk and gives it its name. SQLite doesn't wait for
// the disk when it writes a copy.
func finish(tmp *os.File, dest string) error {
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Again, because Rename replaces a file that appeared meanwhile.
	if err := requireMissing(dest); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

func requireMissing(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fmt.Errorf("%s already exists; choose a new name", path)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// runBackup runs the backup command and returns its exit code.
func runBackup(ctx context.Context, dbPath, dest string) int {
	// Otherwise a closed pipe on stdout kills the process, which leaves the
	// temporary file behind. Now the write fails instead.
	signal.Ignore(syscall.SIGPIPE)
	if err := backup(ctx, dbPath, dest, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "bibliobud: backup failed: %v\n", err)
		return 1
	}
	return 0
}
