package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/books"
)

// envPrefix starts every setting's environment variable.
const envPrefix = "BIBLIOBUD_"

// cliOnly flags have no environment variable.
var cliOnly = map[string]bool{"version": true}

// errVersion is returned by loadConfig for --version.
var errVersion = errors.New("version requested")

// version is the release version, set at build time with
// -ldflags "-X main.version=v1.2.3". Empty means use the module version
// from the build info.
var version string

type config struct {
	Addr            string
	DB              string
	Signup          string
	SessionLifetime time.Duration
	// OpenLibraryContact is the email sent to Open Library in the
	// User-Agent, or "" for none.
	OpenLibraryContact string
	// UnknownEnv lists BIBLIOBUD_* variables that name no setting, sorted;
	// likely typos, logged as a warning.
	UnknownEnv []string
}

// newFlagSet declares every setting on a new flag set that stores into c.
// Each flag also reads the environment variable envName(flag) unless it
// is cliOnly. Usage strings must not contain backquotes: flag.UnquoteUsage
// would take the quoted word as the type name.
func newFlagSet(c *config, showVersion *bool) *flag.FlagSet {
	fs := flag.NewFlagSet("bibliobud", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // errors are returned; --help is printed by main
	fs.StringVar(&c.Addr, "addr", ":8080",
		"address to listen on, host:port; an empty host means every interface")
	fs.StringVar(&c.DB, "db", "./data/bibliobud.db",
		"path to the SQLite database file; its directory is created if missing")
	fs.StringVar(&c.Signup, "signup", auth.SignupClosed,
		`who may create an account: "open" (anyone) or "closed" (nobody); the first account can always sign up`)
	fs.DurationVar(&c.SessionLifetime, "session-lifetime", auth.DefaultSessionLifetime,
		"how long a login lasts without use, such as 30m, 4h or 720h (at least 1m); each use in its second half extends it again")
	fs.StringVar(&c.OpenLibraryContact, "openlibrary-contact", "",
		"email address added to the Open Library User-Agent, which raises its rate limit from 1 to 3 requests a second")
	fs.BoolVar(showVersion, "version", false, "print the version and exit")
	return fs
}

// envName is the environment variable for a flag: --session-lifetime is
// BIBLIOBUD_SESSION_LIFETIME.
func envName(flagName string) string {
	return envPrefix + strings.ToUpper(strings.ReplaceAll(flagName, "-", "_"))
}

// loadConfig reads the command-line flags in args (without the program
// name) and the BIBLIOBUD_* variables in environ (as from os.Environ).
// A flag wins over its variable, which wins over the default; an empty
// variable counts as unset. It returns flag.ErrHelp for -h or --help and
// errVersion for --version.
func loadConfig(args, environ []string) (config, error) {
	var c config
	var showVersion bool
	fs := newFlagSet(&c, &showVersion)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return c, err
		}
		return c, fmt.Errorf("%w (run 'bibliobud --help' for the settings)", err)
	}
	if fs.NArg() > 0 {
		return c, fmt.Errorf("unexpected arguments: %q (run 'bibliobud --help' for the settings)", fs.Args())
	}
	if showVersion {
		return c, errVersion
	}

	env := map[string]string{}
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, envPrefix) {
			env[k] = v
		}
	}

	// source names where each flag's value came from, for error messages.
	source := map[string]string{}
	fs.Visit(func(f *flag.Flag) { source[f.Name] = "--" + f.Name })
	known := map[string]bool{}
	var errs []error
	fs.VisitAll(func(f *flag.Flag) {
		if cliOnly[f.Name] {
			return
		}
		name := envName(f.Name)
		known[name] = true
		v := env[name]
		if _, onCommandLine := source[f.Name]; onCommandLine || v == "" {
			return
		}
		if err := f.Value.Set(v); err != nil {
			errs = append(errs, fmt.Errorf("%s: invalid value %q: %w", name, v, err))
			return
		}
		source[f.Name] = name
	})
	for k := range env {
		if !known[k] {
			c.UnknownEnv = append(c.UnknownEnv, k)
		}
	}
	slices.Sort(c.UnknownEnv)
	if len(errs) > 0 {
		return c, errors.Join(errs...)
	}

	from := func(flagName string) string {
		if s, ok := source[flagName]; ok {
			return s
		}
		return "--" + flagName
	}
	c.OpenLibraryContact = strings.TrimSpace(c.OpenLibraryContact)
	if _, port, err := net.SplitHostPort(c.Addr); err != nil {
		errs = append(errs, fmt.Errorf("%s: %q is not host:port: %w", from("addr"), c.Addr, err))
	} else if port == "" {
		errs = append(errs, fmt.Errorf("%s: %q has no port", from("addr"), c.Addr))
	}
	if c.DB == "" {
		errs = append(errs, fmt.Errorf("%s: must not be empty", from("db")))
	}
	if c.Signup != auth.SignupOpen && c.Signup != auth.SignupClosed {
		errs = append(errs, fmt.Errorf("%s: must be %q or %q, got %q", from("signup"), auth.SignupOpen, auth.SignupClosed, c.Signup))
	}
	if c.SessionLifetime < auth.MinSessionLifetime {
		errs = append(errs, fmt.Errorf("%s: must be at least %v, got %v", from("session-lifetime"), auth.MinSessionLifetime, c.SessionLifetime))
	}
	if err := books.ValidateContact(c.OpenLibraryContact); err != nil {
		errs = append(errs, fmt.Errorf("%s: %w", from("openlibrary-contact"), err))
	}
	return c, errors.Join(errs...)
}

// writeUsage prints --help: every setting with its environment variable
// and default.
func writeUsage(w io.Writer) {
	var c config
	var v bool
	fs := newFlagSet(&c, &v)
	fmt.Fprintf(w, "Usage: bibliobud [flags]\n\n"+
		"Each setting is a flag or an environment variable. A flag wins over\n"+
		"its variable; an empty variable counts as unset.\n\nSettings:\n")
	fs.VisitAll(func(f *flag.Flag) {
		typ, usage := flag.UnquoteUsage(f)
		if typ != "" {
			typ = " " + typ
		}
		fmt.Fprintf(w, "  --%s%s\n\t%s\n", f.Name, typ, usage)
		if cliOnly[f.Name] {
			return
		}
		def := f.DefValue
		if def == "" {
			def = "unset"
		}
		fmt.Fprintf(w, "\tenv %s, default %s\n", envName(f.Name), def)
	})
	fmt.Fprintf(w, "  --help\n\tprint this help and exit\n")
}

// versionString describes this build: the version, the VCS revision and
// time when known, and the Go version.
func versionString() string {
	v := version
	var rev, when string
	var modified bool
	if info, ok := debug.ReadBuildInfo(); ok {
		if v == "" {
			v = info.Main.Version
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.time":
				when = s.Value
			case "vcs.modified":
				modified = s.Value == "true"
			}
		}
	}
	if v == "" {
		v = "(devel)"
	}
	var detail []string
	if rev != "" {
		if len(rev) > 12 {
			rev = rev[:12]
		}
		if modified {
			rev += "-dirty"
		}
		detail = append(detail, rev)
	}
	if when != "" {
		detail = append(detail, when)
	}
	s := "bibliobud " + v
	if len(detail) > 0 {
		s += " (" + strings.Join(detail, ", ") + ")"
	}
	return s + " " + runtime.Version()
}
