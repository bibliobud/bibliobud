package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/auth/authtest"
	"github.com/bibliobud/bibliobud/internal/library"
)

func TestReadingName(t *testing.T) {
	for want, d := range map[string]library.ReadingDates{
		"3 May 2025 to 1 June 2025": {StartedOn: "2025-05-03", FinishedOn: "2025-06-01"},
		"3 May 2025":                {StartedOn: "2025-05-03", FinishedOn: "2025-05-03"},
		"Started 3 May 2025":        {StartedOn: "2025-05-03"},
		"Finished 1 June 2025":      {FinishedOn: "2025-06-01"},
		"Dates not recorded":        {},
	} {
		if got := readingName(d); got != want {
			t.Errorf("readingName(%+v) = %q, want %q", d, got, want)
		}
	}
}

// readingTest is a book page with helpers for its list of readings.
type readingTest struct {
	*testEnv
	t    *testing.T
	lib  *library.Service
	book int64
	path string
}

func newReadingTest(t *testing.T) readingTest {
	e := newTestEnv(t)
	id := e.insertBook(t, "Dune")
	return readingTest{e, t, library.New(e.db), id, fmt.Sprintf("/books/%d", id)}
}

func (rt readingTest) detail() library.Detail {
	rt.t.Helper()
	d, err := rt.lib.Get(rt.t.Context(), rt.user.ID, rt.book)
	if err != nil {
		rt.t.Fatal(err)
	}
	return d
}

func (rt readingTest) wantNames(want ...string) {
	rt.t.Helper()
	var got []string
	for _, r := range rt.detail().Readings {
		got = append(got, readingName(r.ReadingDates))
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		rt.t.Errorf("readings = %q, want %q", got, want)
	}
}

// readingList is the list of readings in a page or in an answer.
func readingList(t *testing.T, body string) string {
	t.Helper()
	_, list, found := strings.Cut(body, `id="readings"`)
	list, _, end := strings.Cut(list, `id="read-again"`)
	if !found || !end {
		t.Fatalf("no list of readings in:\n%s", body)
	}
	return list
}

func TestReadingsOnBookPage(t *testing.T) {
	rt := newReadingTest(t)
	may := url.Values{"started_on": {"2025-05-03"}, "finished_on": {"2025-06-01"}}

	// Adding one adds the book to the library. Dates are optional. Sent twice,
	// it is there once.
	for range 2 {
		wantRedirect(t, post(t, rt.mux, rt.path+"/readings", may, rt.cookie()), rt.path+"?notice=saved")
	}
	body := wantHTML(t, post(t, rt.mux, rt.path+"/readings", url.Values{"started_on": {""}, "finished_on": {""}}, rt.hx()), http.StatusOK)
	rt.wantNames("3 May 2025 to 1 June 2025", "Dates not recorded")
	wantContains(t, readingList(t, body), "<summary>3 May 2025 to 1 June 2025</summary>", "<summary>Dates not recorded</summary>")
	wantNotContains(t, readingList(t, body), "<details class=\"fold\" open>")

	// Saving keeps that one open, to show that it was saved.
	undated := rt.detail().Readings[1]
	path := fmt.Sprintf("%s/readings/%d", rt.path, undated.ID)
	body = wantHTML(t, post(t, rt.mux, path, url.Values{"started_on": {""}, "finished_on": {"2019-04-02"}}, rt.hx()), http.StatusOK)
	rt.wantNames("3 May 2025 to 1 June 2025", "Finished 2 April 2019")
	list := readingList(t, body)
	wantContains(t, list, "<details class=\"fold\" open>\n    <summary>Finished 2 April 2019</summary>")
	if n := strings.Count(list, " open>"); n != 1 {
		t.Errorf("%d readings are open, want 1", n)
	}

	// Errors keep what was typed, in the form it was typed in.
	bad := url.Values{"started_on": {"2024-02-30"}, "finished_on": {"2024-03-01"}}
	for path, prefix := range map[string]string{path: fmt.Sprintf("reading-%d", undated.ID), rt.path + "/readings": "new-reading"} {
		for _, h := range []map[string]string{rt.cookie(), rt.hx()} {
			body := wantHTML(t, post(t, rt.mux, path, bad, h), http.StatusUnprocessableEntity)
			wantContains(t, body, `id="`+prefix+`-started_on-error">Start date must be a date written YYYY-MM-DD.</p>`,
				`value="2024-02-30"`, `value="2024-03-01"`)
			if n := strings.Count(body, "2024-02-30"); n != 1 {
				t.Errorf("%s: the typed date is in %d forms, want 1", path, n)
			}
		}
	}
	rt.wantNames("3 May 2025 to 1 June 2025", "Finished 2 April 2019")

	// Someone else, another book, or no such reading: 404.
	_, otherToken := authtest.Login(t, rt.db)
	otherBook := fmt.Sprintf("/books/%d/readings/%d", rt.insertBook(t, "Emma"), undated.ID)
	for _, tt := range []struct {
		path   string
		header map[string]string
	}{{path, cookieHeader(otherToken)}, {otherBook, rt.cookie()}, {rt.path + "/readings/999", rt.cookie()}, {rt.path + "/readings/x", rt.cookie()}} {
		wantHTML(t, post(t, rt.mux, tt.path, may, tt.header), http.StatusNotFound)
		wantHTML(t, post(t, rt.mux, tt.path+"/delete", nil, tt.header), http.StatusNotFound)
	}
	rt.wantNames("3 May 2025 to 1 June 2025", "Finished 2 April 2019")

	// Deleting one names it first.
	wantContains(t, list, "<details class=\"fold\">\n      <summary>Delete this time…", "This deletes this time from the list (Finished 2 April 2019)")
	wantRedirect(t, post(t, rt.mux, path+"/delete", nil, rt.cookie()), rt.path+"?notice=reading-deleted")
	wantContains(t, wantHTML(t, get(t, rt.mux, rt.path+"?notice=reading-deleted", rt.cookie()), http.StatusOK), "That time is deleted.")
	last := fmt.Sprintf("%s/readings/%d/delete", rt.path, rt.detail().Readings[0].ID)
	body = wantHTML(t, post(t, rt.mux, last, nil, rt.hx()), http.StatusOK)
	wantContains(t, readingList(t, body), "None recorded.")
	rt.wantNames()
}

func TestReadAgainButton(t *testing.T) {
	rt := newReadingTest(t)
	wantHTML(t, post(t, rt.mux, rt.path+"/read-again", nil, rt.cookie()), http.StatusNotFound) // not in the library

	const button = `id="read-again-button"`
	for status, shown := range map[library.Status]bool{
		library.StatusNone: false, library.StatusWanted: false, library.StatusReading: false,
		library.StatusDNF: true, library.StatusRead: true,
	} {
		// The answer to a tap on a status brings the button along.
		body := wantHTML(t, post(t, rt.mux, rt.path+"/entry", url.Values{"status": {string(status)}}, rt.hx()), http.StatusOK)
		if got := strings.Contains(element(t, body, "#read-again"), button); got != shown {
			t.Errorf("status %q: button shown = %v, want %v", status, got, shown)
		}
	}
	rt.wantNames()

	if _, _, err := rt.lib.Update(t.Context(), rt.user.ID, rt.book, library.Patch{Status: new(library.StatusRead)}); err != nil {
		t.Fatal(err)
	}
	for range 2 { // pressed twice
		body := wantHTML(t, post(t, rt.mux, rt.path+"/read-again", nil, rt.hx()), http.StatusOK)
		wantContains(t, body, `value="reading" aria-pressed="true"`, `<section id="answer"`, "<summary>Dates not recorded</summary>",
			"<details class=\"fold\" open>\n    <summary>Started ", "Save dates", "Save rating and notes")
		if n := strings.Count(body, "Finished the book?"); n != 1 {
			t.Errorf("the hint about finishing is there %d times, want it in the newest only", n)
		}
		wantNotContains(t, body, button)
		if n := len(rt.detail().Readings); n != 2 {
			t.Errorf("%d readings, want today's and one for the earlier time", n)
		}
	}
	wantRedirect(t, post(t, rt.mux, rt.path+"/read-again", nil, rt.cookie()), rt.path+"?notice=saved")

	// Saving the finish date leaves the status alone, and says so.
	path := fmt.Sprintf("%s/readings/%d", rt.path, rt.detail().Readings[0].ID)
	done := url.Values{"started_on": {"2025-05-03"}, "finished_on": {"2025-06-01"}}
	wantContains(t, wantHTML(t, post(t, rt.mux, path, done, rt.hx()), http.StatusOK), "Finished the book?")
	body := wantHTML(t, post(t, rt.mux, rt.path+"/entry", url.Values{"status": {"read"}}, rt.hx()), http.StatusOK)
	wantNotContains(t, body, "Finished the book?")
}
