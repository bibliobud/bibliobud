// Command bibliobud runs the BiblioBud server, or backs up its database.
package main

import (
	"context"
	"crypto/tls"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net"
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
	"github.com/bibliobud/bibliobud/internal/deadline"
	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/importer/goodreads"
	"github.com/bibliobud/bibliobud/internal/importer/hardcover"
	"github.com/bibliobud/bibliobud/internal/library"
	"github.com/bibliobud/bibliobud/internal/realip"
	"github.com/bibliobud/bibliobud/internal/web"
)

const shutdownTimeout = 10 * time.Second

// Connection limits; see "Timeouts" in docs/design.md.
const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 120 * time.Second
	maxHeaderBytes    = 64 << 10 // the default is 1 MiB
)

// statsInterval is how often Open Library traffic is logged, when there
// was any.
const statsInterval = 15 * time.Minute

func main() {
	backupTo, args, err := cutBackup(os.Args[1:])
	var cfg config
	if err == nil {
		cfg, err = loadConfig(args, os.Environ())
	}
	switch {
	case errors.Is(err, flag.ErrHelp):
		writeUsage(os.Stdout)
		return
	case errors.Is(err, errVersion):
		fmt.Println(versionString())
		return
	case err != nil:
		fmt.Fprintf(os.Stderr, "bibliobud: invalid configuration:\n%v\n", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first signal, restore default handling, so that a second
	// Ctrl+C kills the process.
	context.AfterFunc(ctx, stop)
	if backupTo != "" {
		os.Exit(runBackup(ctx, cfg.DB, backupTo))
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(ctx, logger, cfg); err != nil {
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
	imp   *importer.Service
}

// newServices builds the services on conn, which must already be migrated.
func newServices(logger *slog.Logger, conn *sql.DB, cfg config) (services, error) {
	authSvc, err := auth.New(conn, auth.Options{Signup: cfg.Signup, SessionLifetime: cfg.SessionLifetime})
	if err != nil {
		return services{}, err
	}
	booksSvc, err := books.New(conn, books.Options{Contact: cfg.OpenLibraryContact, Logger: logger})
	if err != nil {
		return services{}, err
	}
	lib := library.New(conn)
	imp := importer.New(booksSvc, lib, goodreads.Source, hardcover.Source)
	return services{auth: authSvc, books: booksSvc, lib: lib, imp: imp}, nil
}

// newHandler builds the full HTTP handler: the routes inside the
// middleware of withMiddleware. The API owns /api/v1/; the web UI owns
// everything else, including the HTML 404 for unknown paths.
func newHandler(logger *slog.Logger, svc services, proxies realip.Proxies, limits deadline.Policy) (http.Handler, error) {
	a := api.New(logger, svc.auth, svc.books, svc.lib, svc.imp)
	ui, err := web.New(logger, svc.auth, svc.books, svc.lib, svc.imp)
	if err != nil {
		return nil, err
	}
	// Never DefaultServeMux: any imported package may register handlers
	// there (expvar adds /debug/vars, for one).
	mux := http.NewServeMux()
	a.Register(mux)
	ui.Register(mux)
	return withMiddleware(logger, proxies, limits, a, ui, mux), nil
}

// run starts the server and serves until ctx ends. It then lets requests in
// progress finish, for up to shutdownTimeout, and closes the database.
func run(ctx context.Context, logger *slog.Logger, cfg config) error {
	logger.Info("starting", "version", versionString())
	for _, name := range cfg.UnknownEnv {
		logger.Warn("ignoring unknown environment variable; no setting has that name", "name", name)
	}
	// Load the certificate before touching the database, so a bad path
	// fails fast.
	tlsConfig, err := loadTLS(cfg)
	if err != nil {
		return err
	}
	if tlsConfig == nil && !isLoopbackAddr(cfg.Addr) {
		logger.Warn("serving plain HTTP on a network address: passwords and session tokens cross the network unencrypted unless a TLS proxy is in front; see --tls-cert",
			"addr", cfg.Addr)
	}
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

	svc, err := newServices(logger, conn, cfg)
	if err != nil {
		return err
	}
	handler, err := newHandler(logger, svc, cfg.Proxies, deadline.Default)
	if err != nil {
		return err
	}

	srv := newServer(logger, handler, tlsConfig)

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	// Not cfg.Addr: with port 0 the system picks one.
	logger.Info("listening", "addr", ln.Addr().String(), "db", cfg.DB, "signup", cfg.Signup, "session_lifetime", cfg.SessionLifetime,
		"openlibrary_contact", cfg.OpenLibraryContact != "", "tls", tlsConfig != nil, "trusted_proxies", cfg.Proxies.String())

	go logOpenLibraryStats(ctx, logger, svc.books)

	errc := make(chan error, 1)
	go func() {
		if tlsConfig != nil {
			errc <- srv.ServeTLS(ln, "", "") // certificate is in TLSConfig
			return
		}
		errc <- srv.Serve(ln)
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}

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

// newServer returns the HTTP server for handler.
//
// No ReadTimeout or WriteTimeout: request bodies and large responses get
// deadlines from internal/deadline, installed by newHandler, which lets
// imports and the export have longer ones. WriteTimeout would also count
// the time a handler works, cutting off a long import.
func newServer(logger *slog.Logger, handler http.Handler, tlsConfig *tls.Config) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          log.New(serverLogWriter{logger}, "", 0),
		TLSConfig:         tlsConfig,
	}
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

// serverLogWriter routes http.Server's error log to logger. Failed TLS
// handshakes (scanners, plain-HTTP clients on the HTTPS port) are routine
// on an exposed port, so they go at debug level; the rest at error.
type serverLogWriter struct{ logger *slog.Logger }

func (w serverLogWriter) Write(p []byte) (int, error) {
	msg := strings.TrimSpace(string(p))
	level := slog.LevelError
	if strings.Contains(msg, "TLS handshake error") {
		level = slog.LevelDebug
	}
	w.logger.Log(context.Background(), level, msg)
	return len(p), nil
}
