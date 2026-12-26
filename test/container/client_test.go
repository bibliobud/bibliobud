package container

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const goodreadsFixture = "../../internal/importer/goodreads/testdata/goodreads.csv"

// client talks to one BiblioBud server. It declares its own JSON types
// rather than sharing internal/api's, so a changed field name fails here.
type client struct {
	base  string
	token string // set by logIn
	http  http.Client
}

type book struct {
	ID     int64  `json:"id"`
	Title  string `json:"title"`
	Source string `json:"source"`
}

type importCounts struct {
	Created    int `json:"created"`
	Updated    int `json:"updated"`
	Skipped    int `json:"skipped"`
	Failed     int `json:"failed"`
	ErrorCount int `json:"error_count"`
}

// export is a downloaded library: its titles, and everything in it except
// the time of the export, for comparing two of them.
type export struct {
	titles  []string
	content map[string]any
}

func newClient(base string) *client {
	return &client{base: base, http: http.Client{
		Timeout: time.Minute,
		// Return redirects: a successful form post answers with one.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// signUp creates an account through the web form.
func (c *client) signUp(t *testing.T) {
	form := url.Values{"username": {username}, "password": {password}, "confirm_password": {password}}
	c.send(t, http.StatusSeeOther, "POST", "/signup", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
}

// logIn starts an API session, which later calls use.
func (c *client) logIn(t *testing.T) {
	var session struct {
		Token string `json:"token"`
	}
	c.sendJSON(t, http.StatusCreated, "POST", "/api/v1/session",
		map[string]string{"login": username, "password": password}, &session)
	if session.Token == "" {
		t.Fatal("login returned no token")
	}
	c.token = session.Token
}

func (c *client) createBook(t *testing.T, title string) book {
	t.Helper()
	var b book
	c.sendJSON(t, http.StatusCreated, "POST", "/api/v1/books",
		map[string]any{"title": title, "authors": []string{"Tess Ter"}}, &b)
	return b
}

// lookUp finds a book by ISBN, asking Open Library if it isn't stored.
func (c *client) lookUp(t *testing.T, isbn string) book {
	t.Helper()
	var b book
	decode(t, c.send(t, http.StatusOK, "GET", "/api/v1/books/isbn/"+isbn, "", nil), &b)
	return b
}

func (c *client) addToLibrary(t *testing.T, b book) {
	t.Helper()
	path := "/api/v1/library/" + strconv.FormatInt(b.ID, 10)
	c.sendJSON(t, http.StatusCreated, "PUT", path, map[string]string{"status": "reading"}, nil)
}

func (c *client) importGoodreads(t *testing.T) importCounts {
	t.Helper()
	csv, err := os.ReadFile(goodreadsFixture)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "goodreads.csv")
	if err != nil {
		t.Fatal(err)
	}
	file.Write(csv) // a bytes.Buffer never fails
	form.Close()

	var counts importCounts
	decode(t, c.send(t, http.StatusOK, "POST", "/api/v1/import/goodreads", form.FormDataContentType(), &body), &counts)
	return counts
}

func (c *client) export(t *testing.T) export {
	t.Helper()
	data := c.send(t, http.StatusOK, "GET", "/api/v1/export", "", nil)
	var library struct {
		Format  string `json:"format"`
		Entries []struct {
			Book book `json:"book"`
		} `json:"library"`
	}
	decode(t, data, &library)
	if library.Format != "bibliobud" {
		t.Errorf("export format = %q, want bibliobud", library.Format)
	}
	var ex export
	for _, e := range library.Entries {
		ex.titles = append(ex.titles, e.Book.Title)
	}
	decode(t, data, &ex.content)
	delete(ex.content, "exported_at")
	return ex
}

// sendJSON sends in as JSON and decodes the response into out, unless out
// is nil.
func (c *client) sendJSON(t *testing.T, want int, method, path string, in, out any) {
	t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	data := c.send(t, want, method, path, "application/json", bytes.NewReader(body))
	if out != nil {
		decode(t, data, out)
	}
}

// send makes one request and returns the response body. It fails the test
// unless the status is want.
func (c *client) send(t *testing.T, want int, method, path, contentType string, body io.Reader) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, c.base+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	if resp.StatusCode != want {
		t.Fatalf("%s %s answered %d, want %d: %s", method, path, resp.StatusCode, want, data)
	}
	return data
}

func decode(t *testing.T, data []byte, out any) {
	t.Helper()
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatalf("bad JSON: %v: %s", err, data)
	}
}
