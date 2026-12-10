package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/netip"
)

// loadTLS loads the certificate for built-in HTTPS, or returns nil when
// none is configured. The pair is read once; replacing the files needs a
// restart.
func loadTLS(cfg config) (*tls.Config, error) {
	if cfg.TLSCert == "" {
		return nil, nil
	}
	cert, err := tls.LoadX509KeyPair(cfg.TLSCert, cfg.TLSKey)
	if err != nil {
		return nil, fmt.Errorf("load TLS certificate %q (--tls-cert or BIBLIOBUD_TLS_CERT) and key %q (--tls-key or BIBLIOBUD_TLS_KEY): %w",
			cfg.TLSCert, cfg.TLSKey, err)
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{cert},
	}, nil
}

// isLoopbackAddr reports whether a listen address only accepts
// connections from this machine. An empty host listens everywhere.
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}
