package web

import (
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/library"
)

func name(n string) url.Values { return url.Values{"name": {n}} }

func TestCollectionPages(t *testing.T) {
	for _, base := range []string{"/shelves", "/tags"} {
		t.Run(base, func(t *testing.T) {
			e := newTestEnv(t)
			body := wantHTML(t, get(t, e.mux, base, e.cookie()), http.StatusOK)
			wantContains(t, body, "yet.", `action="`+base+`"`)

			wantRedirect(t, post(t, e.mux, base, name("  Science Fiction "), e.cookie()), base)
			body = wantHTML(t, post(t, e.mux, base, name("science fiction"), e.cookie()), http.StatusUnprocessableEntity)
			wantContains(t, body, "You already have a", "called “science fiction”", `value="science fiction"`)
			body = wantHTML(t, post(t, e.mux, base, name(" "), e.cookie()), http.StatusUnprocessableEntity)
			wantContains(t, body, "Name must not be blank.")

			var id int64
			param := "shelf"
			table := "shelves"
			if base == "/tags" {
				param, table = "tag", "tags"
			}
			if err := e.db.QueryRowContext(t.Context(), `SELECT id FROM `+table+` WHERE name = 'Science Fiction'`).Scan(&id); err != nil {
				t.Fatal(err)
			}
			path := fmt.Sprintf("%s/%d", base, id)
			body = wantHTML(t, get(t, e.mux, base, e.cookie()), http.StatusOK)
			wantContains(t, body, "Science Fiction", "0 books", fmt.Sprintf(`href="/library?%s=%d"`, param, id))

			// Rename, with errors shown on the row.
			wantRedirect(t, post(t, e.mux, base, name("Other"), e.cookie()), base)
			body = wantHTML(t, post(t, e.mux, path, name("OTHER"), e.cookie()), http.StatusUnprocessableEntity)
			wantContains(t, body, `value="OTHER" aria-invalid="true"`)
			wantRedirect(t, post(t, e.mux, path, name("SF"), e.cookie()), base)
			body = wantHTML(t, get(t, e.mux, base, e.cookie()), http.StatusOK)
			wantContains(t, body, ">SF</a>")

			// Another user's shelf or tag is not found.
			_, token := authtest.Login(t, e.db)
			wantHTML(t, post(t, e.mux, path, name("Mine"), cookieHeader(token)), http.StatusNotFound)
			wantHTML(t, post(t, e.mux, path+"/delete", nil, cookieHeader(token)), http.StatusNotFound)

			// Delete: plain and HTMX.
			wantRedirect(t, post(t, e.mux, path+"/delete", nil, e.cookie()), base)
			wantHTML(t, post(t, e.mux, path+"/delete", nil, e.cookie()), http.StatusNotFound)
			if err := e.db.QueryRowContext(t.Context(), `SELECT id FROM `+table+` WHERE name = 'Other'`).Scan(&id); err != nil {
				t.Fatal(err)
			}
			rec := post(t, e.mux, fmt.Sprintf("%s/%d/delete", base, id), nil, e.hx())
			if rec.Code != http.StatusNoContent || rec.Header().Get("HX-Redirect") != base {
				t.Fatalf("HTMX delete = %d, HX-Redirect %q", rec.Code, rec.Header().Get("HX-Redirect"))
			}

			wantRedirect(t, get(t, e.mux, base, nil), "/login?next="+url.QueryEscape(base))
		})
	}
}

func TestBookShelfTagToggles(t *testing.T) {
	e := newTestEnv(t)
	lib := library.New(e.db)
	id := e.insertBook(t, "Dune")
	path := fmt.Sprintf("/books/%d", id)
	sh, err := lib.CreateCollection(t.Context(), e.user.ID, library.Shelf, "SF", 0)
	if err != nil {
		t.Fatal(err)
	}

	// Adding by name anchors the book and creates the tag.
	wantRedirect(t, post(t, e.mux, path+"/tags", name("classic"), e.cookie()), path+"?notice=saved")
	body := wantHTML(t, get(t, e.mux, path, e.cookie()), http.StatusOK)
	wantContains(t, body, `id="shelves-tags"`,
		fmt.Sprintf(`action="%s/shelves/%d"`, path, sh.ID),
		`name="on" value="1" aria-pressed="false">SF</button>`,
		`name="on" value="0" aria-pressed="true">classic</button>`)

	// Toggle on, plain and HTMX; posting the same state twice keeps it.
	toggle := fmt.Sprintf("%s/shelves/%d", path, sh.ID)
	wantRedirect(t, post(t, e.mux, toggle, url.Values{"on": {"1"}}, e.cookie()), path+"?notice=saved")
	body = wantHTML(t, post(t, e.mux, toggle, url.Values{"on": {"1"}}, e.hx()), http.StatusOK)
	wantContains(t, body, `<section id="shelves-tags"`, `name="on" value="0" aria-pressed="true">SF</button>`)
	wantNotContains(t, body, `id="entry"`, "<html")
	d, err := lib.Get(t.Context(), e.user.ID, id)
	if err != nil || len(d.Shelves) != 1 {
		t.Fatalf("shelves = %+v, %v", d.Shelves, err)
	}
	body = wantHTML(t, post(t, e.mux, toggle, url.Values{"on": {"0"}}, e.hx()), http.StatusOK)
	wantContains(t, body, `name="on" value="1" aria-pressed="false">SF</button>`)

	// Errors: bad state, bad name (422 section for HTMX), unknown shelf.
	wantHTML(t, post(t, e.mux, toggle, url.Values{"on": {"yes"}}, e.cookie()), http.StatusBadRequest)
	body = wantHTML(t, post(t, e.mux, path+"/shelves", name("a\tb"), e.hx()), http.StatusUnprocessableEntity)
	wantContains(t, body, `<section id="shelves-tags"`, "Name must not contain control characters", `value="a`)
	body = wantHTML(t, post(t, e.mux, path+"/tags", name(""), e.cookie()), http.StatusUnprocessableEntity)
	wantContains(t, body, "<html", "Name must not be blank.")
	wantHTML(t, post(t, e.mux, path+"/shelves/9999", url.Values{"on": {"1"}}, e.cookie()), http.StatusNotFound)
	wantHTML(t, post(t, e.mux, "/books/9999/tags", name("x"), e.cookie()), http.StatusNotFound)

	// Another user's shelf can't be used.
	other, token := authtest.Login(t, e.db)
	wantHTML(t, post(t, e.mux, toggle, url.Values{"on": {"1"}}, cookieHeader(token)), http.StatusNotFound)
	if _, err := lib.Get(t.Context(), other.ID, id); err == nil {
		t.Fatal("a failed toggle anchored the other user's entry")
	}
}

func TestLibraryShelfTagFilter(t *testing.T) {
	e := newTestEnv(t)
	lib := library.New(e.db)
	dune := e.insertBook(t, "Dune")
	emma := e.insertBook(t, "Emma")
	sh, err := lib.AddToNamedCollection(t.Context(), e.user.ID, library.Shelf, "SF", dune)
	if err != nil {
		t.Fatal(err)
	}
	tag, err := lib.AddToNamedCollection(t.Context(), e.user.ID, library.Tag, "fav", emma)
	if err != nil {
		t.Fatal(err)
	}
	read := library.StatusRead
	if _, _, err := lib.Update(t.Context(), e.user.ID, emma, library.Patch{Status: &read}); err != nil {
		t.Fatal(err)
	}

	body := wantHTML(t, get(t, e.mux, "/library", e.cookie()), http.StatusOK)
	wantContains(t, body, `<select id="filter-shelf" name="shelf">`, fmt.Sprintf(`<option value="%d">SF</option>`, sh.ID))

	body = wantHTML(t, get(t, e.mux, fmt.Sprintf("/library?shelf=%d&tag=", sh.ID), e.cookie()), http.StatusOK)
	wantContains(t, body, "Dune", fmt.Sprintf(`<option value="%d" selected>SF</option>`, sh.ID),
		fmt.Sprintf(`<a href="/library?shelf=%d&amp;status=read">Read</a>`, sh.ID), `<a href="/library">Clear</a>`)
	wantNotContains(t, body, "Emma")

	body = wantHTML(t, get(t, e.mux, fmt.Sprintf("/library?status=read&tag=%d", tag.ID), e.cookie()), http.StatusOK)
	wantContains(t, body, "Emma", `<input type="hidden" name="status" value="read">`, `<a href="/library?status=read">Clear</a>`)
	wantNotContains(t, body, "Dune")

	wantHTML(t, get(t, e.mux, "/library?shelf=abc", e.cookie()), http.StatusBadRequest)
	wantHTML(t, get(t, e.mux, "/library?tag=9999", e.cookie()), http.StatusNotFound)
}

// links lists the rows of shelf_books and book_tags, like
// "shelf 1 book 3, tag 2 book 3".
func links(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.QueryContext(t.Context(),
		`SELECT 'shelf', l.shelf_id, b.id FROM shelf_books l JOIN books b ON b.work_id = l.work_id UNION ALL
		 SELECT 'tag', l.tag_id, b.id FROM book_tags l JOIN books b ON b.work_id = l.work_id ORDER BY 1, 2, 3`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var kind string
		var id, bookID int64
		if err := rows.Scan(&kind, &id, &bookID); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s %d book %d", kind, id, bookID))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, ", ")
}

// Shelf, tag and book ids are all numbers, so a handler that swaps two of
// them would still find rows here: every id from 1 to 3 is a book, a
// shelf and a tag.
func TestShelfTagToggleIDs(t *testing.T) {
	e := newTestEnv(t)
	for i := 1; i <= 3; i++ {
		e.insertBook(t, fmt.Sprintf("Book %d", i))
		for _, base := range []string{"/shelves", "/tags"} {
			wantRedirect(t, post(t, e.mux, base, name(fmt.Sprintf("n%d", i)), e.cookie()), base)
		}
	}
	for _, step := range []struct{ path, on, links string }{
		{"/books/3/shelves/1", "1", "shelf 1 book 3"},
		{"/books/3/tags/2", "1", "shelf 1 book 3, tag 2 book 3"},
		{"/books/1/shelves/3", "1", "shelf 1 book 3, shelf 3 book 1, tag 2 book 3"},
		{"/books/2/tags/3", "1", "shelf 1 book 3, shelf 3 book 1, tag 2 book 3, tag 3 book 2"},
		{"/books/3/shelves/1", "0", "shelf 3 book 1, tag 2 book 3, tag 3 book 2"},
		{"/books/3/tags/2", "0", "shelf 3 book 1, tag 3 book 2"},
	} {
		page, _, _ := strings.Cut(strings.TrimPrefix(step.path, "/books/"), "/")
		wantRedirect(t, post(t, e.mux, step.path, url.Values{"on": {step.on}}, e.cookie()), "/books/"+page+"?notice=saved")
		if got := links(t, e.db); got != step.links {
			t.Fatalf("after %s on=%s: %s; want %s", step.path, step.on, got, step.links)
		}
	}

	// Adding by name uses the shelf or tag of that name, ignoring case.
	wantRedirect(t, post(t, e.mux, "/books/2/shelves", name("N1"), e.cookie()), "/books/2?notice=saved")
	wantRedirect(t, post(t, e.mux, "/books/1/tags", name("N2"), e.cookie()), "/books/1?notice=saved")
	want := "shelf 1 book 2, shelf 3 book 1, tag 2 book 1, tag 3 book 2"
	if got := links(t, e.db); got != want {
		t.Fatalf("after adding by name: %s; want %s", got, want)
	}

	for _, path := range []string{
		"/books/1/shelves/99", "/books/1/tags/99", "/books/99/shelves/1", "/books/99/tags/1",
		"/books/x/shelves/1", "/books/1/shelves/x", "/books/x/tags/1", "/books/1/tags/x",
	} {
		wantHTML(t, post(t, e.mux, path, url.Values{"on": {"1"}}, e.cookie()), http.StatusNotFound)
	}
	for _, path := range []string{"/shelves/99", "/tags/99", "/shelves/99/delete", "/tags/99/delete"} {
		wantHTML(t, post(t, e.mux, path, name("x"), e.cookie()), http.StatusNotFound)
	}

	// Another user can't use or change any of them.
	_, token := authtest.Login(t, e.db)
	for _, path := range []string{
		"/books/3/shelves/1", "/books/3/tags/1", "/shelves/1", "/tags/1", "/shelves/1/delete", "/tags/1/delete",
	} {
		for _, on := range []string{"0", "1"} {
			form := url.Values{"on": {on}, "name": {"Mine"}}
			wantHTML(t, post(t, e.mux, path, form, cookieHeader(token)), http.StatusNotFound)
		}
	}
	wantContains(t, wantHTML(t, get(t, e.mux, "/shelves", cookieHeader(token)), http.StatusOK), "You have no shelves yet.")
	wantContains(t, wantHTML(t, get(t, e.mux, "/tags", cookieHeader(token)), http.StatusOK), "You have no tags yet.")
	if got := links(t, e.db); got != want {
		t.Fatalf("another user changed the links: %s; want %s", got, want)
	}
}

// The words on the page and in its messages are the kind's own.
func TestShelfTagWords(t *testing.T) {
	e := newTestEnv(t)
	for _, tc := range []struct{ base, title, singular string }{
		{"/shelves", "Shelves", "shelf"}, {"/tags", "Tags", "tag"},
	} {
		wantRedirect(t, post(t, e.mux, tc.base, name("SF"), e.cookie()), tc.base)
		taken := "You already have a " + tc.singular + " called “sf”."
		body := wantHTML(t, post(t, e.mux, tc.base, name(" sf "), e.cookie()), http.StatusUnprocessableEntity)
		wantContains(t, body, "<title>"+tc.title+" · BiblioBud</title>", "<h1>"+tc.title+"</h1>", taken,
			"<h2>New "+tc.singular+"</h2>", `id="new-`+tc.singular+`-error"`, `id="`+tc.singular+`-1-name"`,
			`id="delete-`+tc.singular+`-1" method="post" action="`+tc.base+`/1/delete"`,
			"Delete the "+tc.singular+" “SF”? Its books stay in your library.")
		wantRedirect(t, post(t, e.mux, tc.base, name("Other"), e.cookie()), tc.base)
		body = wantHTML(t, post(t, e.mux, tc.base+"/2", name(" sf "), e.cookie()), http.StatusUnprocessableEntity)
		wantContains(t, body, taken, `id="`+tc.singular+`-2-error"`)

		for path, allow := range map[string]string{
			tc.base: "GET, HEAD, POST", tc.base + "/1": "POST", tc.base + "/1/delete": "POST",
			"/books/1" + tc.base: "POST", "/books/1" + tc.base + "/1": "POST",
		} {
			req := httptest.NewRequest(http.MethodPut, path, nil)
			rec := httptest.NewRecorder()
			e.mux.ServeHTTP(rec, req)
			if got := rec.Header().Get("Allow"); rec.Code != http.StatusMethodNotAllowed || got != allow {
				t.Errorf("PUT %s: %d, Allow %q; want 405, %q", path, rec.Code, got, allow)
			}
		}
	}
}
