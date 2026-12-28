package web

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/importer"
)

// postImport posts the import form with source's button.
func (e *testEnv) postImport(t *testing.T, source, fileField, content string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile(fileField, "export.csv")
	fw.Write([]byte(content))
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/import/"+source, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	for k, v := range e.cookie() {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	return rec
}

func TestImportPage(t *testing.T) {
	e := newTestEnv(t)
	// Going back to an import's result page requests /import/{source}.
	for _, path := range []string{"/import", "/import/goodreads"} {
		body := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
		for _, want := range []string{`enctype="multipart/form-data"`, `formaction="/import/goodreads">Import from Goodreads<`,
			`formaction="/import/hardcover">Import from Hardcover<`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
	if rec := get(t, e.mux, "/import", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("signed out: status %d, want a redirect to login", rec.Code)
	}

	settings := get(t, e.mux, "/settings", e.cookie()).Body.String()
	if !strings.Contains(settings, `href="/import"`) || !strings.Contains(settings, `href="/api/v1/export"`) {
		t.Error("settings page lacks the import and export links")
	}
}

func TestImportUpload(t *testing.T) {
	e := newTestEnv(t)
	csv, err := os.ReadFile("../importer/hardcover/testdata/hardcover.csv")
	if err != nil {
		t.Fatal(err)
	}
	rec := e.postImport(t, "hardcover", "file", string(csv))
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, body)
	}
	for _, want := range []string{"Imported from Hardcover", "<dt>Added to your library</dt><dd>8</dd>",
		"<dt>Skipped</dt><dd>1</dd>", "Problems (3)", "<td>9</td>", "Reading Soon"} {
		if !strings.Contains(body, want) {
			t.Errorf("result lacks %q", want)
		}
	}
	if rec := e.postImport(t, "hardcover", "file", string(csv)); !strings.Contains(rec.Body.String(), "<dt>Already there, updated</dt><dd>8</dd>") {
		t.Error("second import did not update 8 entries")
	}

	// Replaced ratings have a list of their own, apart from the problems.
	if _, err := e.db.ExecContext(t.Context(), `UPDATE user_books SET rating = 5 WHERE rating = 4.5`); err != nil {
		t.Fatal(err)
	}
	again := wantHTML(t, e.postImport(t, "hardcover", "file", string(csv)), http.StatusOK)
	wantContains(t, again, "Problems (3)", "<summary>Ratings replaced (1)</summary>", "Shared Shelf Story</a>: 5 is now 4.5")

	for _, tc := range []struct {
		name, source, field, content string
		status                       int
		want                         string
	}{
		{"unknown source", "amazon", "file", string(csv), http.StatusNotFound, "There&#39;s no page at this address."},
		{"no file", "hardcover", "other", "x", http.StatusBadRequest, "Choose an export file to upload."},
		{"too large before the file", "hardcover", "other", strings.Repeat("x", importer.MaxUpload+1),
			http.StatusRequestEntityTooLarge, "The file is too large: the limit is 16 MiB."},
		{"wrong source", "goodreads", "file", string(csv), http.StatusUnprocessableEntity, "Can&#39;t import this file from Goodreads"},
	} {
		rec := e.postImport(t, tc.source, tc.field, tc.content)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s: status %d, want %d with %q", tc.name, rec.Code, tc.status, tc.want)
		}
	}
}

// An import a database error stops part-way shows the rows it saved.
func TestImportUploadPartial(t *testing.T) {
	e := newTestEnv(t)
	csv, err := os.ReadFile("../importer/hardcover/testdata/hardcover.csv")
	if err != nil {
		t.Fatal(err)
	}
	// Rows 2 and 3 import; the third book's insert fails.
	if _, err := e.db.ExecContext(t.Context(), `CREATE TRIGGER boom BEFORE INSERT ON books
		WHEN NEW.title = 'The Clockmaker''s Map' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	rec := e.postImport(t, "hardcover", "file", string(csv))
	body := rec.Body.String()
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d: %s", rec.Code, body)
	}
	for _, want := range []string{"Partly imported from Hardcover", "<dt>Added to your library</dt><dd>2</dd>",
		"importing the file again is safe"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}
