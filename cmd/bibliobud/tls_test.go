package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeSelfSigned writes a self-signed certificate for 127.0.0.1 and its
// key into a temporary directory and returns their paths.
func writeSelfSigned(t *testing.T) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "bibliobud test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, keyFile
}

func TestLoadConfigTLS(t *testing.T) {
	c, err := loadConfig([]string{"--tls-cert", "c.pem"}, []string{"BIBLIOBUD_TLS_KEY=k.pem"})
	if err != nil || c.TLSCert != "c.pem" || c.TLSKey != "k.pem" {
		t.Errorf("flag cert + env key: %q, %q, %v", c.TLSCert, c.TLSKey, err)
	}
	_, err = loadConfig(nil, []string{"BIBLIOBUD_TLS_CERT=c.pem"})
	if err == nil || !strings.Contains(err.Error(), "BIBLIOBUD_TLS_CERT and --tls-key: set both or neither") {
		t.Errorf("cert without key: %v", err)
	}
	if _, err := loadConfig([]string{"--tls-key", "k.pem"}, nil); err == nil {
		t.Error("key without cert accepted")
	}
}

func TestLoadTLS(t *testing.T) {
	if c, err := loadTLS(config{}); c != nil || err != nil {
		t.Errorf("no certificate: %v, %v; want nil, nil", c, err)
	}
	certFile, keyFile := writeSelfSigned(t)
	c, err := loadTLS(config{TLSCert: certFile, TLSKey: keyFile})
	if err != nil || len(c.Certificates) != 1 || c.MinVersion != tls.VersionTLS12 {
		t.Fatalf("loadTLS = %+v, %v", c, err)
	}
	_, err = loadTLS(config{TLSCert: certFile, TLSKey: filepath.Join(t.TempDir(), "missing.pem")})
	if err == nil || !strings.Contains(err.Error(), "--tls-key") {
		t.Errorf("missing key: %v", err)
	}
	// A key that doesn't match the certificate.
	_, otherKey := writeSelfSigned(t)
	if _, err := loadTLS(config{TLSCert: certFile, TLSKey: otherKey}); err == nil {
		t.Error("mismatched key accepted")
	}
}

// TestServeTLS serves the real handler over built-in TLS and checks the
// HSTS header, which plain HTTP must not get.
func TestServeTLS(t *testing.T) {
	certFile, keyFile := writeSelfSigned(t)
	tlsConfig, err := loadTLS(config{TLSCert: certFile, TLSKey: keyFile})
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h, TLSConfig: tlsConfig}
	go srv.ServeTLS(ln, "", "")
	t.Cleanup(func() { srv.Close() })

	pool := x509.NewCertPool()
	pemBytes, err := os.ReadFile(certFile)
	if err != nil {
		t.Fatal(err)
	}
	pool.AppendCertsFromPEM(pemBytes)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	resp, err := client.Get("https://" + ln.Addr().String() + "/signup")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("HSTS over TLS = %q", got)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/signup", nil))
	if got := rec.Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HSTS over plain HTTP = %q, want none", got)
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/signup", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HSTS behind a proxy = %q; the proxy owns it", got)
	}
}

func TestIsLoopbackAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:8080":   true,
		"127.1.2.3:8080":   true,
		"[::1]:8080":       true,
		"localhost:8080":   true,
		":8080":            false,
		"0.0.0.0:8080":     false,
		"[::]:8080":        false,
		"192.168.1.5:8080": false,
		"example.org:443":  false,
	} {
		if got := isLoopbackAddr(addr); got != want {
			t.Errorf("isLoopbackAddr(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestLoadConfigTLSPrecedence(t *testing.T) {
	environ := []string{"BIBLIOBUD_TLS_CERT=env-cert.pem", "BIBLIOBUD_TLS_KEY=env-key.pem"}
	c, err := loadConfig(nil, environ)
	if err != nil || c.TLSCert != "env-cert.pem" || c.TLSKey != "env-key.pem" {
		t.Errorf("env only: %q, %q, %v", c.TLSCert, c.TLSKey, err)
	}
	c, err = loadConfig([]string{"--tls-cert", "flag-cert.pem", "--tls-key=flag-key.pem"}, environ)
	if err != nil || c.TLSCert != "flag-cert.pem" || c.TLSKey != "flag-key.pem" {
		t.Errorf("flags and env: %q, %q, %v; want the flags", c.TLSCert, c.TLSKey, err)
	}
}

func TestServerLogWriter(t *testing.T) {
	var b strings.Builder
	logger := slog.New(slog.NewTextHandler(&b, nil)) // info and above
	l := log.New(serverLogWriter{logger}, "", 0)
	l.Print("http: TLS handshake error from 192.0.2.1:5555: client sent an HTTP request to an HTTPS server")
	if b.Len() != 0 {
		t.Errorf("handshake error logged at info or above: %s", b.String())
	}
	l.Print("http: Accept error: too many open files")
	if !strings.Contains(b.String(), "level=ERROR") || !strings.Contains(b.String(), "Accept error") {
		t.Errorf("other server errors must stay at error level: %q", b.String())
	}
}
