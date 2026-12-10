// Package realip finds the client behind trusted reverse proxies: its
// address from X-Forwarded-For and whether it used HTTPS from
// X-Forwarded-Proto. Forwarded headers are honoured only when the direct
// peer is a trusted proxy; anyone else can write them.
package realip

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Loopback is the default trusted-proxy list: a proxy on this machine.
const Loopback = "127.0.0.0/8,::1"

// None is the trusted-proxy list that trusts nobody.
const None = "none"

// Proxies is a list of trusted proxy networks.
type Proxies []netip.Prefix

// ParseProxies parses a comma-separated list of CIDRs and bare IPs
// ("10.0.0.0/8, 192.0.2.7, ::1"). A bare IP is a single address. Host
// bits in a CIDR are ignored ("10.1.2.3/8" is 10.0.0.0/8). "none" or ""
// is the empty list.
func ParseProxies(s string) (Proxies, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, None) {
		return Proxies{}, nil
	}
	var ps Proxies
	for entry := range strings.SplitSeq(s, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return nil, fmt.Errorf("empty entry in %q", s)
		}
		p, err := parsePrefix(entry)
		if err != nil {
			return nil, err
		}
		ps = append(ps, p)
	}
	return ps, nil
}

func parsePrefix(entry string) (netip.Prefix, error) {
	if strings.Contains(entry, "%") {
		return netip.Prefix{}, fmt.Errorf("%q: zones are not allowed", entry)
	}
	if strings.Contains(entry, "/") {
		p, err := netip.ParsePrefix(entry)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("%q is not an IP address or CIDR", entry)
		}
		if a := p.Addr(); a.Is4In6() {
			// ::ffff:10.0.0.0/104 is 10.0.0.0/8; we match unmapped addresses.
			if p.Bits() < 96 {
				return netip.Prefix{}, fmt.Errorf("%q: an IPv4-mapped prefix needs at least 96 bits", entry)
			}
			p = netip.PrefixFrom(a.Unmap(), p.Bits()-96)
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(entry)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is not an IP address or CIDR", entry)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// Contains reports whether a is in a trusted network.
func (ps Proxies) Contains(a netip.Addr) bool {
	a = a.Unmap().WithZone("")
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// String is the list as ParseProxies accepts it; "none" when empty.
func (ps Proxies) String() string {
	if len(ps) == 0 {
		return None
	}
	s := make([]string, len(ps))
	for i, p := range ps {
		if p.IsSingleIP() {
			s[i] = p.Addr().String()
		} else {
			s[i] = p.String()
		}
	}
	return strings.Join(s, ",")
}

// Client is who made a request.
type Client struct {
	// Addr is the client's IP address, unmapped and without a zone. It is
	// invalid (the zero Addr) if RemoteAddr isn't an IP address.
	Addr netip.Addr
	// HTTPS reports whether the client reached the first proxy (or us)
	// over HTTPS.
	HTTPS bool
}

type contextKey struct{}

// Middleware resolves each request's Client once and stores it for From.
func (ps Proxies) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := ps.Resolve(r)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, c)))
	})
}

// From returns the Client that Middleware resolved for r. Without the
// middleware it trusts no header: the direct peer, over HTTPS only if the
// connection is TLS.
func From(r *http.Request) Client {
	if c, ok := r.Context().Value(contextKey{}).(Client); ok {
		return c
	}
	return Proxies(nil).Resolve(r)
}

// Resolve finds r's client. If the direct peer is trusted, the client is
// the rightmost X-Forwarded-For address that isn't a trusted proxy:
// trusted proxies append, so everything left of the first untrusted hop
// may be forged. An unparseable entry ends the walk at the trusted hop
// that sent it. HTTPS then comes from the first X-Forwarded-Proto value.
func (ps Proxies) Resolve(r *http.Request) Client {
	peer := parseHost(r.RemoteAddr)
	c := Client{Addr: peer, HTTPS: r.TLS != nil}
	if !peer.IsValid() || !ps.Contains(peer) {
		return c
	}
	xff := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	for xff != "" {
		var entry string
		if i := strings.LastIndexByte(xff, ','); i >= 0 {
			entry, xff = xff[i+1:], xff[:i]
		} else {
			entry, xff = xff, ""
		}
		a := parseHost(strings.TrimSpace(entry))
		if !a.IsValid() {
			break
		}
		c.Addr = a
		if !ps.Contains(a) {
			break
		}
	}
	if !c.HTTPS {
		proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
		c.HTTPS = strings.EqualFold(strings.TrimSpace(proto), "https")
	}
	return c
}

// parseHost parses "ip", "ip:port", "[ip]" or "[ip]:port", returning the
// address unmapped and without a zone, or the zero Addr.
func parseHost(s string) netip.Addr {
	host := s
	if h, _, err := net.SplitHostPort(s); err == nil {
		host = h
	} else if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		host = s[1 : len(s)-1]
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return a.Unmap().WithZone("")
}
