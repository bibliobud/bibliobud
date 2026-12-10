// Command bibliobud runs the BiblioBud server.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bibliobud/bibliobud/internal/api"
	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
	"github.com/bibliobud/bibliobud/internal/db"
	"github.com/bibliobud/bibliobud/internal/library"
	"github.com/bibliobud/bibliobud/internal/web"
)

const shutdownTimeout = 10 * time.Second

// statsInterval is how often Open Library traffic is logged, when there
// was any.
const statsInterval = 15 * time.Minute

type config struct {
	Addr            string
	DB              string
	Signup          string
	SessionLifetime time.Duration
	// OpenLibraryContact is the email sent to Open Library in the
	// User-Agent, or "" for none. TODO(T9a): fold into the config scheme.
	OpenLibraryContact string
}

// loadConfig reads the environment and the command-line flags in args
// (without the program name).
func loadConfig(args []string) (config, error) {
	c := config{
		Addr:               envOr("BIBLIOBUD_ADDR", ":8080"),
		DB:                 envOr("BIBLIOBUD_DB", "./data/bibliobud.db"),
		Signup:             envOr("BIBLIOBUD_SIGNUP", "closed"),
		OpenLibraryContact: strings.TrimSpace(os.Getenv("BIBLIOBUD_OPENLIBRARY_CONTACT")),
	}
	if c.Signup != "open" && c.Signup != "closed" {
		return c, fmt.Errorf("BIBLIOBUD_SIGNUP must be \"open\" or \"closed\", got %q", c.Signup)
	}
	if err := books.ValidateContact(c.OpenLibraryContact); err != nil {
		return c, fmt.Errorf("BIBLIOBUD_OPENLIBRARY_CONTACT: %w", err)
	}

	fs := flag.NewFlagSet("bibliobud", flag.ContinueOnError)
	fs.DurationVar(&c.SessionLifetime, "session-lifetime", auth.DefaultSessionLifetime,
		"how long a login lasts without use, such as 30m, 4h or 720h; each use in its second half extends it again")
	// The flag package accepts -name and --name alike; document the
	// Unix-style --name.
	fs.Usage = func() {
		out := fs.Output()
		fmt.Fprintf(out, "Usage: bibliobud [flags]\n\nFlags:\n")
		fs.VisitAll(func(f *flag.Flag) {
			typ, usage := flag.UnquoteUsage(f)
			fmt.Fprintf(out, "  --%s %s\n\t%s (default %s)\n", f.Name, typ, usage, f.DefValue)
		})
		fmt.Fprintf(out, "\nOther settings come from BIBLIOBUD_* environment variables; see docs/design.md.\n")
	}
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	if fs.NArg() > 0 {
		return c, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if c.SessionLifetime < auth.MinSessionLifetime {
		return c, fmt.Errorf("--session-lifetime must be at least %v, got %v", auth.MinSessionLifetime, c.SessionLifetime)
	}
	return c, nil
}

func envOr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(logger, os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return // -h: the flag package printed the usage
		}
		logger.Error("fatal", "err", err)
		os.Exit(1)
	}
}

// services are the domain services, built once per process and shared by
// the web UI and the API. Sharing books matters: its Open Library rate
// limit, negative cache and metrics must cover the whole process.
type services struct {
	auth  *auth.Service
	books *books.Service
	lib   *library.Service
}

// newServices builds the services on conn, which must already be migrated.
func newServices(conn *sql.DB, cfg config) (services, error) {
	authSvc, err := auth.New(conn, auth.Options{Signup: cfg.Signup, SessionLifetime: cfg.SessionLifetime})
	if err != nil {
		return services{}, err
	}
	booksSvc, err := books.New(conn, books.Options{Contact: cfg.OpenLibraryContact})
	if err != nil {
		return services{}, err
	}
	return services{auth: authSvc, books: booksSvc, lib: library.New(conn)}, nil
}

// newHandler builds the full HTTP handler: routes, CSRF protection and
// request logging. The API owns /api/v1/; the web UI owns everything else,
// including the HTML 404 for unknown paths.
func newHandler(logger *slog.Logger, svc services) (http.Handler, error) {
	a := api.New(logger, svc.auth, svc.books, svc.lib)
	ui, err := web.New(logger, svc.auth, svc.books, svc.lib)
	if err != nil {
		return nil, err
	}
	// Never DefaultServeMux: any imported package may register handlers
	// there (expvar adds /debug/vars, for one).
	mux := http.NewServeMux()
	a.Register(mux)
	ui.Register(mux)

	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, api.Prefix+"/") {
			a.DenyCrossOrigin(w, r)
			return
		}
		ui.DenyCrossOrigin(w, r)
	}))

	return logRequests(logger, cop.Handler(mux)), nil
}

func run(logger *slog.Logger, args []string) error {
	cfg, err := loadConfig(args)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	conn, err := db.Open(ctx, cfg.DB)
	if err != nil {
		return err
	}
	// Deferred first, so it runs last: after the server has shut down.
	defer func() {
		if err := conn.Close(); err != nil {
			logger.Error("close database", "err", err)
		}
	}()
	version, err := db.Migrate(ctx, conn)
	if err != nil {
		return err
	}
	logger.Info("database ready", "path", cfg.DB, "schema_version", version)

	svc, err := newServices(conn, cfg)
	if err != nil {
		return err
	}
	handler, err := newHandler(logger, svc)
	if err != nil {
		return err
	}

	// No server-wide ReadTimeout or WriteTimeout: they would cut off large
	// uploads (GoodReads import) and long responses (export). Handlers that
	// need deadlines set them with http.ResponseController.
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}

	go logOpenLibraryStats(ctx, logger, svc.books)

	errc := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", cfg.Addr, "db", cfg.DB, "signup", cfg.Signup, "session_lifetime", cfg.SessionLifetime,
			"openlibrary_contact", cfg.OpenLibraryContact != "")
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}

	// Restore default signal handling so a second Ctrl+C kills the process.
	stop()

	logger.Info("shutting down", "timeout", shutdownTimeout)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Warn("graceful shutdown incomplete; closing remaining connections", "err", err)
		srv.Close()
	}
	svc.books.LogStats(logger)
	logger.Info("stopped")
	return nil
}

// logOpenLibraryStats logs Open Library traffic every statsInterval until
// ctx ends. Quiet periods log nothing.
func logOpenLibraryStats(ctx context.Context, logger *slog.Logger, booksSvc *books.Service) {
	t := time.NewTicker(statsInterval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			booksSvc.LogStats(logger)
		case <-ctx.Done():
			return
		}
	}
}

// statusRecorder captures the response status for logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration", time.Since(start),
		)
	})
}
