package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/db/dbtest"
	"github.com/bibliobud/bibliobud/internal/deadline"
)

// shortLimits makes the deadline tests fast. Assertions allow slack
// above it, so a slow machine doesn't make them flaky.
var shortLimits = deadline.Policy{Body: 50 * time.Millisecond, Transfer: 300 * time.Millisecond}

const slack = 5 * time.Second

// startServer serves the full handler with shortLimits from the server
// run would use, and returns it with a session token for a new user.
func startServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	conn := dbtest.Open(t)
	svc, err := newServices(conn, config{Signup: "closed"})
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := newHandler(logger, svc, nil, shortLimits)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Config = newServer(logger, "", h, nil)
	srv.Start()
	t.Cleanup(srv.Close)
	_, token := authtest.Login(t, conn)
	return srv, token
}

// rawPost sends a POST's head and the first part of its body on a raw
// connection, and returns it for sending the rest, or nothing.
func rawPost(t *testing.T, srv *httptest.Server, path string, header http.Header, body []byte, sent int) (net.Conn, *bufio.Reader) {
	t.Helper()
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	var head strings.Builder
	head.WriteString("POST " + path + " HTTP/1.1\r\nHost: test\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\n")
	header.Write(&head)
	head.WriteString("\r\n")
	if _, err := io.WriteString(c, head.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write(body[:sent]); err != nil {
		t.Fatal(err)
	}
	return c, bufio.NewReader(c)
}

func readResponse(t *testing.T, c net.Conn, br *bufio.Reader) (*http.Response, []byte) {
	t.Helper()
	c.SetReadDeadline(time.Now().Add(slack))
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("no response: %v", err)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	return resp, b
}

func errorCode(t *testing.T, b []byte) string {
	t.Helper()
	var body struct {
		Error struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal(b, &body); err != nil {
		t.Fatalf("body is not JSON: %q", b)
	}
	return body.Error.Code
}

// multipartBody returns a multipart body with the given fields, then
// the Goodreads test export as "file", and its Content-Type.
func multipartBody(t *testing.T, fields map[string]string) ([]byte, string) {
	t.Helper()
	csv, err := os.ReadFile("../../internal/importer/goodreads/testdata/goodreads.csv")
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	fw, err := mw.CreateFormFile("file", "export.csv")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write(csv)
	mw.Close()
	return b.Bytes(), mw.FormDataContentType()
}

// TestTrickledBodies checks a body that stops arriving is cut off, on
// unauthenticated routes and on uploads, in the web UI and the API.
func TestTrickledBodies(t *testing.T) {
	srv, token := startServer(t)
	upload, uploadType := multipartBody(t, nil)
	webUpload, webUploadType := multipartBody(t, map[string]string{"source": "goodreads"})
	form := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}
	jsonType := http.Header{"Content-Type": {"application/json"}}

	tests := []struct {
		name     string
		path     string
		header   http.Header
		body     []byte
		min      time.Duration // the deadline that should apply
		status   int
		wantCode string // the API's error code
	}{
		{"web login", "/login", form, []byte("login=ada&password=correct+horse+battery"),
			shortLimits.Body, http.StatusBadRequest, ""},
		{"API login", "/api/v1/session", jsonType, []byte(`{"login": "ada", "password": "correct horse battery"}`),
			shortLimits.Body, http.StatusRequestTimeout, "request_timeout"},
		{"API import", "/api/v1/import/goodreads",
			http.Header{"Content-Type": {uploadType}, "Authorization": {"Bearer " + token}}, upload,
			shortLimits.Transfer, http.StatusRequestTimeout, "request_timeout"},
		{"web import", "/import",
			http.Header{"Content-Type": {webUploadType}, "Cookie": {auth.CookieName + "=" + token}}, webUpload,
			shortLimits.Transfer, http.StatusRequestTimeout, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := time.Now()
			c, br := rawPost(t, srv, tt.path, tt.header, tt.body, len(tt.body)/2)
			resp, b := readResponse(t, c, br)
			if resp.StatusCode != tt.status {
				t.Fatalf("status = %d, want %d; body %q", resp.StatusCode, tt.status, b)
			}
			if tt.wantCode != "" {
				if code := errorCode(t, b); code != tt.wantCode {
					t.Errorf("code = %q, want %q", code, tt.wantCode)
				}
			}
			if d := time.Since(start); d < tt.min {
				t.Errorf("cut off after %v, before its %v deadline", d, tt.min)
			}
		})
	}
}

// TestSlowUploadCompletes checks an upload may take longer than the
// short body deadline, as long as it finishes within the upload's.
func TestSlowUploadCompletes(t *testing.T) {
	srv, token := startServer(t)
	body, contentType := multipartBody(t, nil)
	c, br := rawPost(t, srv, "/api/v1/import/goodreads",
		http.Header{"Content-Type": {contentType}, "Authorization": {"Bearer " + token}}, body, len(body)/2)
	time.Sleep(3 * shortLimits.Body)
	if _, err := c.Write(body[len(body)/2:]); err != nil {
		t.Fatal(err)
	}
	if resp, b := readResponse(t, c, br); resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %q", resp.StatusCode, b)
	}
}

func TestMaxHeaderBytes(t *testing.T) {
	srv, _ := startServer(t)
	req, err := http.NewRequest("GET", srv.URL+"/login", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Padding", strings.Repeat("x", maxHeaderBytes+8<<10))
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Fatalf("status = %d, want 431", resp.StatusCode)
	}
}
