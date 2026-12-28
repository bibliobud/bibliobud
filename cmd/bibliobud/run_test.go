package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/db"
)

// runMainEnv, when set, makes the test binary behave as bibliobud itself,
// so that tests can check exit codes and signals. See command.
const runMainEnv = "TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) != "" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// command is a bibliobud process with these arguments, not yet started. It
// gets none of the settings in the environment of the test. Its output
// goes to out.
func command(t *testing.T, out *output, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	cmd.Env = []string{runMainEnv + "=1"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), envPrefix) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Stdout, cmd.Stderr = out, out
	return cmd
}

// output collects what a server logs while a test reads it.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// startTimeout is generous: a machine running the race detector is slow.
const startTimeout = 30 * time.Second

var listening = regexp.MustCompile(`msg=listening addr=(\S+) `)

// waitFor waits until o matches re, and returns the match and its groups.
func (o *output) waitFor(t *testing.T, re *regexp.Regexp) []string {
	t.Helper()
	for deadline := time.Now().Add(startTimeout); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if m := re.FindStringSubmatch(o.String()); m != nil {
			return m
		}
	}
	t.Fatalf("nothing matches %q after %v:\n%s", re, startTimeout, o)
	return nil
}

// testConfig is a server on a port the system picks, with its database at
// dbPath.
func testConfig(dbPath string) config {
	c := defaultConfig
	c.Addr = "127.0.0.1:0"
	c.DB = dbPath
	return c
}

// runningServer is a call of run in progress.
type runningServer struct {
	addr   string
	log    *output
	stop   context.CancelFunc
	result chan error // what run returned
}

// startRun calls run and waits until the server listens.
func startRun(t *testing.T, cfg config) *runningServer {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	s := &runningServer{log: &output{}, stop: cancel, result: make(chan error, 1)}
	go func() {
		err := run(ctx, slog.New(slog.NewTextHandler(s.log, nil)), cfg)
		fmt.Fprintln(s.log, "run returned:", err) // waitFor prints it on a failed start
		s.result <- err
	}()
	s.addr = s.log.waitFor(t, listening)[1]
	return s
}

// requireCleanStop checks that run returned without an error and closed
// the database, which removes its -wal file.
func (s *runningServer) requireCleanStop(t *testing.T, dbPath string) {
	t.Helper()
	select {
	case err := <-s.result:
		if err != nil {
			t.Fatalf("run = %v, want nil", err)
		}
	case <-time.After(startTimeout):
		t.Fatalf("run didn't return:\n%s", s.log)
	}
	if _, err := os.Stat(dbPath + "-wal"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("-wal file after a clean stop: %v", err)
	}
	if out := s.log.String(); strings.Contains(out, "level=ERROR") {
		t.Errorf("errors in the log:\n%s", out)
	}
}

// requireShelves checks the shelves of the user with this token.
func (s *runningServer) requireShelves(t *testing.T, token, want string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "GET", "http://"+s.addr+"/api/v1/shelves", nil)
	if err != nil {
		t.Fatal(err)
	}
	authtest.Authorize(req, token)
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), want) {
		t.Errorf("GET /shelves = %d %s, want 200 with %s", resp.StatusCode, body, want)
	}
}

// TestRun tells a server to stop while a request adds a shelf: the request
// must still finish, and the next server must have the shelf.
func TestRun(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "bibliobud.db")
	var token string
	prepareDB(t, dbPath, func(conn *sql.DB) { _, token = authtest.Login(t, conn) })
	s := startRun(t, testConfig(dbPath))
	s.requireShelves(t, token, `"items":[]`)

	body := []byte(`{"name": "Later"}`)
	c, br := rawPost(t, s.addr, "/api/v1/shelves", http.Header{
		"Content-Type":  {"application/json"},
		"Authorization": {"Bearer " + token},
		"Expect":        {"100-continue"},
	}, body, 0)
	// The server sends this once the handler waits for the body.
	if resp, _ := readResponse(t, c, br); resp.StatusCode != http.StatusContinue {
		t.Fatalf("status %d, want 100", resp.StatusCode)
	}
	s.stop()
	s.log.waitFor(t, regexp.MustCompile(`msg="shutting down"`))
	if _, err := c.Write(body); err != nil {
		t.Fatal(err)
	}
	if resp, b := readResponse(t, c, br); resp.StatusCode != http.StatusCreated {
		t.Errorf("request in progress = %d %s, want 201", resp.StatusCode, b)
	}
	s.requireCleanStop(t, dbPath)

	s = startRun(t, testConfig(dbPath))
	s.requireShelves(t, token, `"name":"Later"`)
	s.stop()
	s.requireCleanStop(t, dbPath)
}

func TestRunErrors(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()

	tests := []struct {
		name   string
		change func(t *testing.T, c *config)
		want   string // in the error
		noDB   bool   // it must fail before creating the database
	}{
		{"port taken", func(t *testing.T, c *config) { c.Addr = taken.Addr().String() }, taken.Addr().String(), false},
		{"missing certificate", func(t *testing.T, c *config) { c.TLSCert, c.TLSKey = "no-cert.pem", "no-key.pem" }, "no-cert.pem", true},
		{"database of a newer version", func(t *testing.T, c *config) { makeNewerDB(t, c.DB) }, "newer than this binary", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(filepath.Join(t.TempDir(), "bibliobud.db"))
			tt.change(t, &cfg)
			var log output
			err := run(t.Context(), slog.New(slog.NewTextHandler(&log, nil)), cfg)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("run = %v, want an error with %q", err, tt.want)
			}
			if listening.MatchString(log.String()) {
				t.Errorf("logged that it was listening:\n%s", log.String())
			}
			if _, err := os.Stat(cfg.DB); tt.noDB && !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("database file: %v, want none", err)
			}
		})
	}
}

// prepareDB creates a migrated database at path, changes it with fill and
// closes it, for a server to start on.
func prepareDB(t *testing.T, path string, fill func(conn *sql.DB)) {
	t.Helper()
	conn, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := db.Migrate(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	fill(conn)
}

// makeNewerDB creates a database with a migration this version lacks.
func makeNewerDB(t *testing.T, path string) {
	t.Helper()
	prepareDB(t, path, func(conn *sql.DB) {
		if _, err := conn.ExecContext(t.Context(),
			`INSERT INTO schema_migrations (version, name, applied_at) VALUES (9999, 'future', $1)`, time.Now()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestExitCodes(t *testing.T) {
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		args []string
		code int
		want string // in the output
	}{
		{"version", []string{"--version"}, 0, "bibliobud "},
		{"bad configuration", []string{"--signup", "maybe"}, 2, "--signup"},
		{"failed start", []string{"--db", filepath.Join(notADir, "bibliobud.db")}, 1, "create directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { requireExit(t, tt.args, tt.code, tt.want) })
	}
}

// requireExit runs bibliobud and checks its exit code and output.
func requireExit(t *testing.T, args []string, code int, want string) {
	t.Helper()
	var out output
	cmd := command(t, &out, args...)
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	if got := cmd.ProcessState.ExitCode(); got != code {
		t.Errorf("exit code %d, want %d", got, code)
	}
	if !strings.Contains(out.String(), want) {
		t.Errorf("output lacks %q:\n%s", want, out.String())
	}
}

// TestStopSignal checks that a real server stops cleanly on the signal
// that docker stop and systemd send.
func TestStopSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no SIGTERM")
	}
	var out output
	cmd := command(t, &out, "--addr", "127.0.0.1:0", "--db", filepath.Join(t.TempDir(), "bibliobud.db"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out.waitFor(t, listening)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("server stopped with %v, want exit code 0", err)
	}
	if !strings.Contains(out.String(), "msg=stopped") {
		t.Errorf("no clean stop:\n%s", out.String())
	}
}
