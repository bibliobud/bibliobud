package main

import (
	"errors"
	"flag"
	"net/netip"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/realip"
)

var defaultConfig = config{
	Addr:            ":8080",
	DB:              "./data/bibliobud.db",
	Signup:          "closed",
	SessionLifetime: 4 * time.Hour,
	TrustedProxies:  realip.Loopback,
	Proxies:         realip.Proxies{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")},
}

func TestLoadConfigDefaults(t *testing.T) {
	c, err := loadConfig(nil, []string{"PATH=/bin", "HOME=/root"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, defaultConfig) {
		t.Fatalf("got %+v, want %+v", c, defaultConfig)
	}
}

// TestLoadConfigPrecedence checks every setting: a flag beats its
// variable, which beats the default, and an empty variable is unset.
func TestLoadConfigPrecedence(t *testing.T) {
	tests := []struct {
		flag     string
		env      string // value for the variable
		flagVal  string // value on the command line
		get      func(config) any
		wantEnv  any
		wantFlag any
	}{
		{"addr", "127.0.0.1:9000", "[::1]:9001", func(c config) any { return c.Addr }, "127.0.0.1:9000", "[::1]:9001"},
		{"db", "/data/b.db", "c.db", func(c config) any { return c.DB }, "/data/b.db", "c.db"},
		{"signup", "open", "closed", func(c config) any { return c.Signup }, "open", "closed"},
		{"session-lifetime", "90m", "2h", func(c config) any { return c.SessionLifetime }, 90 * time.Minute, 2 * time.Hour},
		{"openlibrary-contact", " a@example.org ", "b@example.org", func(c config) any { return c.OpenLibraryContact },
			"a@example.org", "b@example.org"},
		{"trusted-proxies", "10.0.0.0/8, 192.0.2.7", "none", func(c config) any { return c.Proxies.String() }, "10.0.0.0/8,192.0.2.7", "none"},
	}
	for _, tt := range tests {
		t.Run(tt.flag, func(t *testing.T) {
			env := envName(tt.flag)
			want := tt.get(defaultConfig)
			if c, err := loadConfig(nil, []string{env + "="}); err != nil || tt.get(c) != want {
				t.Errorf("empty %s: got %v, %v; want default %v", env, tt.get(c), err, want)
			}
			c, err := loadConfig(nil, []string{env + "=" + tt.env})
			if err != nil || tt.get(c) != tt.wantEnv {
				t.Errorf("%s only: got %v, %v; want %v", env, tt.get(c), err, tt.wantEnv)
			}
			c, err = loadConfig([]string{"--" + tt.flag, tt.flagVal}, []string{env + "=" + tt.env})
			if err != nil || tt.get(c) != tt.wantFlag {
				t.Errorf("flag and %s: got %v, %v; want the flag's %v", env, tt.get(c), err, tt.wantFlag)
			}
		})
	}
}

func TestEnvName(t *testing.T) {
	if got := envName("session-lifetime"); got != "BIBLIOBUD_SESSION_LIFETIME" {
		t.Errorf("envName = %q", got)
	}
	if got := envName("openlibrary-contact"); got != "BIBLIOBUD_OPENLIBRARY_CONTACT" {
		t.Errorf("envName = %q", got)
	}
}

func TestLoadConfigFlagSpellings(t *testing.T) {
	for _, args := range [][]string{
		{"--session-lifetime", "2h"},
		{"--session-lifetime=2h"},
		{"-session-lifetime", "2h"},
	} {
		c, err := loadConfig(args, nil)
		if err != nil || c.SessionLifetime != 2*time.Hour {
			t.Errorf("loadConfig(%q) = %v, %v; want 2h", args, c.SessionLifetime, err)
		}
	}
}

// TestLoadConfigErrors checks that each invalid value is rejected and that
// the message names where it came from.
func TestLoadConfigErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		environ []string
		want    []string // substrings of the error
	}{
		{"signup from env", nil, []string{"BIBLIOBUD_SIGNUP=maybe"}, []string{"BIBLIOBUD_SIGNUP", `"maybe"`}},
		{"signup from flag", []string{"--signup", "maybe"}, nil, []string{"--signup", `"maybe"`}},
		{"contact", nil, []string{"BIBLIOBUD_OPENLIBRARY_CONTACT=Admin <admin@example.org>"}, []string{"BIBLIOBUD_OPENLIBRARY_CONTACT"}},
		{"lifetime unparsable from env", nil, []string{"BIBLIOBUD_SESSION_LIFETIME=4"}, []string{"BIBLIOBUD_SESSION_LIFETIME", `"4"`}},
		{"lifetime too short from env", nil, []string{"BIBLIOBUD_SESSION_LIFETIME=10s"}, []string{"BIBLIOBUD_SESSION_LIFETIME", "at least 1m"}},
		{"lifetime too short from flag", []string{"--session-lifetime", "10s"}, nil, []string{"--session-lifetime", "at least 1m"}},
		{"lifetime negative", []string{"--session-lifetime", "-1h"}, nil, []string{"--session-lifetime"}},
		{"lifetime no unit", []string{"--session-lifetime", "4"}, nil, []string{"session-lifetime", "--help"}},
		{"addr without port", nil, []string{"BIBLIOBUD_ADDR=localhost"}, []string{"BIBLIOBUD_ADDR", "host:port"}},
		{"addr empty port", []string{"--addr", "127.0.0.1:"}, nil, []string{"--addr", "no port"}},
		{"empty db flag", []string{"--db="}, nil, []string{"--db", "empty"}},
		{"trusted proxies from env", nil, []string{"BIBLIOBUD_TRUSTED_PROXIES=10.0.0.0/8,proxy.lan"}, []string{"BIBLIOBUD_TRUSTED_PROXIES", `"proxy.lan"`}},
		{"trusted proxies from flag", []string{"--trusted-proxies", "10.0.0.0/8,"}, nil, []string{"--trusted-proxies", "empty entry"}},
		{"unknown flag", []string{"--session-lifetme", "1h"}, nil, []string{"--session-lifetme", "--help"}},
		{"stray argument", []string{"--session-lifetime=1h", "x"}, nil, []string{"unexpected arguments"}},
		{"several at once", nil, []string{"BIBLIOBUD_SIGNUP=maybe", "BIBLIOBUD_ADDR=nope"},
			[]string{"BIBLIOBUD_SIGNUP", "BIBLIOBUD_ADDR"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadConfig(tt.args, tt.environ)
			if err == nil {
				t.Fatal("no error")
			}
			for _, w := range tt.want {
				if strings.Contains(err.Error(), " -session-lifetme") {
					t.Errorf("error %q names a flag with one dash", err)
				}
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %q", err, w)
				}
			}
		})
	}
}

func TestLoadConfigDuplicateEnv(t *testing.T) {
	c, err := loadConfig(nil, []string{"BIBLIOBUD_DB=first.db", "BIBLIOBUD_DB=second.db"})
	if err != nil || c.DB != "first.db" {
		t.Errorf("DB = %q, %v; want the first value, as os.Getenv", c.DB, err)
	}
}

func TestLoadConfigEnvCase(t *testing.T) {
	c, err := loadConfig(nil, []string{"bibliobud_db=lower.db"})
	if err != nil {
		t.Fatal(err)
	}
	if ignoreEnvCase && c.DB != "lower.db" {
		t.Errorf("DB = %q; Windows variable names ignore case", c.DB)
	}
	if !ignoreEnvCase && c.DB != defaultConfig.DB {
		t.Errorf("DB = %q; variable names are case-sensitive here", c.DB)
	}
}

func TestDefaultString(t *testing.T) {
	for _, tt := range []struct {
		d    time.Duration
		want string
	}{{4 * time.Hour, "4h"}, {90 * time.Minute, "1h30m"}, {time.Minute, "1m"}, {30 * time.Second, "30s"}, {90 * time.Second, "1m30s"}} {
		fs := flag.NewFlagSet("", flag.ContinueOnError)
		fs.Duration("d", tt.d, "")
		if got := defaultString(fs.Lookup("d")); got != tt.want {
			t.Errorf("defaultString(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestLoadConfigUnknownEnv(t *testing.T) {
	c, err := loadConfig(nil, []string{"BIBLIOBUD_SINGUP=open", "BIBLIOBUD_DB=x.db", "BIBLIOBUD_VERSION=1", "OTHER=1"})
	if err != nil {
		t.Fatal(err)
	}
	// --version is command-line only, so BIBLIOBUD_VERSION is unknown too.
	if want := []string{"BIBLIOBUD_SINGUP", "BIBLIOBUD_VERSION"}; !reflect.DeepEqual(c.UnknownEnv, want) {
		t.Errorf("UnknownEnv = %q, want %q", c.UnknownEnv, want)
	}
}

func TestLoadConfigHelpAndVersion(t *testing.T) {
	for _, args := range [][]string{{"-h"}, {"--help"}} {
		if _, err := loadConfig(args, nil); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("loadConfig(%q) = %v, want flag.ErrHelp", args, err)
		}
	}
	if _, err := loadConfig([]string{"--version"}, []string{"BIBLIOBUD_SIGNUP=maybe"}); !errors.Is(err, errVersion) {
		t.Errorf("--version = %v, want errVersion even with a bad setting", err)
	}
	v := versionString()
	if !strings.HasPrefix(v, "bibliobud ") || !strings.HasSuffix(v, runtime.Version()) {
		t.Errorf("versionString() = %q", v)
	}
}

// TestUsage checks that --help lists every setting with its variable and
// default.
func TestUsage(t *testing.T) {
	var b strings.Builder
	writeUsage(&b)
	help := b.String()
	var c config
	var v bool
	newFlagSet(&c, &v).VisitAll(func(f *flag.Flag) {
		if !strings.Contains(help, "--"+f.Name) {
			t.Errorf("help lacks --%s", f.Name)
		}
		if cliOnly[f.Name] {
			return
		}
		if want := "env " + envName(f.Name) + ", default " + defaultString(f); !strings.Contains(help, want) {
			t.Errorf("help lacks %q", want)
		}
	})
	if strings.Contains(help, "BIBLIOBUD_VERSION") {
		t.Error("help gives --version an environment variable")
	}
}

// TestLoadConfigTrustedProxiesOff checks the ways to trust no proxy: an
// empty variable is unset (so the loopback default stands), hence "none".
func TestLoadConfigTrustedProxiesOff(t *testing.T) {
	for _, tt := range []struct {
		args, environ []string
	}{
		{nil, []string{"BIBLIOBUD_TRUSTED_PROXIES=none"}},
		{[]string{"--trusted-proxies", "none"}, nil},
		{[]string{"--trusted-proxies="}, []string{"BIBLIOBUD_TRUSTED_PROXIES=10.0.0.1"}},
	} {
		c, err := loadConfig(tt.args, tt.environ)
		if err != nil || len(c.Proxies) != 0 {
			t.Errorf("%v %v: got %v, %v; want no proxies", tt.args, tt.environ, c.Proxies, err)
		}
	}
}
