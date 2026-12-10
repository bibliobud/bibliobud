package realip

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestParseProxies(t *testing.T) {
	for _, tt := range []struct {
		in, want string // want is the String form, or "" for an error
	}{
		{"", "none"},
		{"  ", "none"},
		{"none", "none"},
		{"NONE", "none"},
		{Loopback, "127.0.0.0/8,::1"},
		{"192.0.2.7", "192.0.2.7"},
		{" 10.0.0.0/8 , 192.0.2.7 ", "10.0.0.0/8,192.0.2.7"},
		{"10.1.2.3/8", "10.0.0.0/8"},
		{"192.0.2.7/32", "192.0.2.7"},
		{"2001:db8::/32", "2001:db8::/32"},
		{"2001:db8::1/64", "2001:db8::/64"},
		{"::ffff:192.0.2.7", "192.0.2.7"},
		{"::ffff:10.0.0.0/104", "10.0.0.0/8"},
		{"0.0.0.0/0,::/0", "0.0.0.0/0,::/0"},
		{"::ffff:0:0/80", ""},
		{"fe80::1%eth0", ""},
		{"10.0.0.0/8,", ""},
		{",10.0.0.0/8", ""},
		{"10.0.0.0/8,,::1", ""},
		{"10.0.0.0/33", ""},
		{"example.org", ""},
		{"192.0.2.7:80", ""},
		{"none,10.0.0.1", ""},
	} {
		ps, err := ParseProxies(tt.in)
		switch {
		case tt.want == "" && err == nil:
			t.Errorf("ParseProxies(%q) = %v, want an error", tt.in, ps)
		case tt.want != "" && err != nil:
			t.Errorf("ParseProxies(%q): %v", tt.in, err)
		case tt.want != "" && ps.String() != tt.want:
			t.Errorf("ParseProxies(%q) = %q, want %q", tt.in, ps.String(), tt.want)
		}
	}
}

func TestParseProxiesErrorNamesEntry(t *testing.T) {
	_, err := ParseProxies("10.0.0.0/8, bogus")
	if err == nil || !strings.Contains(err.Error(), `"bogus"`) {
		t.Errorf("err = %v, want it to name the entry", err)
	}
}

func TestResolve(t *testing.T) {
	const proxies = "10.0.0.0/8,192.0.2.1,2001:db8:ffff::/48"
	ps, err := ParseProxies(proxies)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		remote string
		xff    []string // header lines
		xfp    string
		tls    bool
		want   string // client address, "" for none
		https  bool
	}{
		{name: "untrusted peer", remote: "203.0.113.5:1234", want: "203.0.113.5"},
		{name: "untrusted peer spoofing", remote: "203.0.113.5:1234", xff: []string{"198.51.100.1"}, xfp: "https", want: "203.0.113.5"},
		{name: "untrusted peer over TLS", remote: "203.0.113.5:1234", tls: true, xfp: "http", want: "203.0.113.5", https: true},
		{name: "trusted peer, no header", remote: "10.0.0.2:80", want: "10.0.0.2"},
		{name: "trusted peer", remote: "10.0.0.2:80", xff: []string{"198.51.100.1"}, xfp: "https", want: "198.51.100.1", https: true},
		{name: "trusted peer, plain http", remote: "10.0.0.2:80", xff: []string{"198.51.100.1"}, xfp: "http", want: "198.51.100.1"},
		{name: "client-forged prefix ignored", remote: "10.0.0.2:80", xff: []string{"6.6.6.6, 198.51.100.1"}, want: "198.51.100.1"},
		{name: "forged trusted address ignored", remote: "10.0.0.2:80", xff: []string{"10.9.9.9, 198.51.100.1"}, want: "198.51.100.1"},
		{name: "multi-hop", remote: "10.0.0.2:80", xff: []string{"6.6.6.6, 198.51.100.1, 192.0.2.1, 10.0.0.3"}, want: "198.51.100.1"},
		{name: "multi-hop, separate lines", remote: "10.0.0.2:80", xff: []string{"6.6.6.6", "198.51.100.1", "10.0.0.3"}, want: "198.51.100.1"},
		{name: "untrusted middle hop is the client", remote: "10.0.0.2:80", xff: []string{"198.51.100.1, 203.0.113.7, 10.0.0.3"}, want: "203.0.113.7"},
		{name: "all hops trusted", remote: "10.0.0.2:80", xff: []string{"10.0.0.5, 10.0.0.4"}, want: "10.0.0.5"},
		{name: "ports and spaces", remote: "10.0.0.2:80", xff: []string{" 198.51.100.1:4711 , 10.0.0.3:80 "}, want: "198.51.100.1"},
		{name: "IPv6 client", remote: "10.0.0.2:80", xff: []string{"2001:db8:1::9"}, want: "2001:db8:1::9"},
		{name: "IPv6 bracketed", remote: "10.0.0.2:80", xff: []string{"[2001:db8:1::9]"}, want: "2001:db8:1::9"},
		{name: "IPv6 bracketed with port", remote: "10.0.0.2:80", xff: []string{"[2001:db8:1::9]:443"}, want: "2001:db8:1::9"},
		{name: "IPv6 zone dropped", remote: "10.0.0.2:80", xff: []string{"fe80::1%eth0"}, want: "fe80::1"},
		{name: "IPv6 trusted peer", remote: "[2001:db8:ffff::1]:80", xff: []string{"198.51.100.1"}, want: "198.51.100.1"},
		{name: "IPv4-mapped peer", remote: "[::ffff:10.0.0.2]:80", xff: []string{"::ffff:198.51.100.1"}, want: "198.51.100.1"},
		{name: "IPv6 untrusted peer", remote: "[2001:db8:1::1]:80", xff: []string{"198.51.100.1"}, want: "2001:db8:1::1"},
		{name: "malformed last entry", remote: "10.0.0.2:80", xff: []string{"198.51.100.1, garbage"}, want: "10.0.0.2"},
		{name: "malformed after trusted hop", remote: "10.0.0.2:80", xff: []string{"unknown, 10.0.0.3"}, want: "10.0.0.3"},
		{name: "malformed left of client", remote: "10.0.0.2:80", xff: []string{"garbage, 198.51.100.1"}, want: "198.51.100.1"},
		{name: "empty entry", remote: "10.0.0.2:80", xff: []string{"198.51.100.1, "}, want: "10.0.0.2"},
		{name: "only commas", remote: "10.0.0.2:80", xff: []string{",,,"}, want: "10.0.0.2"},
		{name: "empty header", remote: "10.0.0.2:80", xff: []string{""}, want: "10.0.0.2"},
		{name: "bad remote", remote: "@", xff: []string{"198.51.100.1"}, xfp: "https"},
		{name: "proto list", remote: "10.0.0.2:80", xff: []string{"198.51.100.1"}, xfp: " HTTPS , http", want: "198.51.100.1", https: true},
		{name: "proto junk", remote: "10.0.0.2:80", xff: []string{"198.51.100.1"}, xfp: "httpsx", want: "198.51.100.1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = tt.remote
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if tt.xfp != "" {
				r.Header.Set("X-Forwarded-Proto", tt.xfp)
			}
			if tt.tls {
				r.TLS = &tls.ConnectionState{}
			}
			c := ps.Resolve(r)
			got := ""
			if c.Addr.IsValid() {
				got = c.Addr.String()
			}
			if got != tt.want || c.HTTPS != tt.https {
				t.Errorf("Resolve = %q https=%v, want %q https=%v", got, c.HTTPS, tt.want, tt.https)
			}
		})
	}
}

func TestMiddlewareAndFrom(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil) // RemoteAddr 192.0.2.1:1234
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	r.Header.Set("X-Forwarded-Proto", "https")

	// Without the middleware, no header is trusted.
	if c := From(r); c.Addr != netip.MustParseAddr("192.0.2.1") || c.HTTPS {
		t.Errorf("From without middleware = %+v", c)
	}

	for _, tt := range []struct {
		proxies string
		want    Client
	}{
		{"192.0.2.1", Client{netip.MustParseAddr("198.51.100.1"), true}},
		{"none", Client{netip.MustParseAddr("192.0.2.1"), false}},
	} {
		ps, err := ParseProxies(tt.proxies)
		if err != nil {
			t.Fatal(err)
		}
		var got Client
		ps.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = From(r)
		})).ServeHTTP(httptest.NewRecorder(), r)
		if got != tt.want {
			t.Errorf("proxies %q: From = %+v, want %+v", tt.proxies, got, tt.want)
		}
	}
}

// A long header is walked once, not quadratically.
func BenchmarkResolveLongHeader(b *testing.B) {
	ps, _ := ParseProxies("10.0.0.0/8")
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.2:80"
	r.Header.Set("X-Forwarded-For", strings.Repeat("10.0.0.1,", 50_000)+"10.0.0.1") // all trusted: walks every entry
	for b.Loop() {
		ps.Resolve(r)
	}
}
