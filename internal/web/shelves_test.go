package web

import (
	"fmt"
	"net/http"
	"net/url"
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
	sh, err := lib.CreateShelf(t.Context(), e.user.ID, library.ShelfInput{Name: "SF"})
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
	sh, err := lib.AddToShelfNamed(t.Context(), e.user.ID, dune, "SF")
	if err != nil {
		t.Fatal(err)
	}
	tag, err := lib.TagBookNamed(t.Context(), e.user.ID, emma, "fav")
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
