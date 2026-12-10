package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/bibliobud/bibliobud/internal/books"
)

func TestFieldSentence(t *testing.T) {
	for _, c := range []struct{ field, msg, want string }{
		{"new_password", "must be at least 8 characters", "New password must be at least 8 characters."},
		{"finished_on", "must be a date written YYYY-MM-DD", "Finish date must be a date written YYYY-MM-DD."},
		{"isbn", "must be a valid ISBN-10 or ISBN-13", "ISBN must be a valid ISBN-10 or ISBN-13."},
		{"mystery", "is wrong", "mystery is wrong."},
	} {
		if got := fieldSentence(c.field, c.msg); got != c.want {
			t.Errorf("fieldSentence(%q, %q) = %q, want %q", c.field, c.msg, got, c.want)
		}
	}
}

// TestAddBookYearSentence pins the rewording to the books package's real
// message, so a change there shows up here.
func TestAddBookYearSentence(t *testing.T) {
	e := newTestEnv(t)
	body := wantHTML(t, post(t, e.mux, "/books", url.Values{"title": {"T"}, "published_year": {"3000"}}, e.cookie()), http.StatusUnprocessableEntity)
	if !strings.Contains(body, "Year must be from 1 to ") {
		t.Errorf("body lacks the year sentence:\n%s", body)
	}
}

func TestBookSentence(t *testing.T) {
	for _, c := range []struct {
		err  books.ValidationError
		want string
	}{
		{books.ValidationError{Field: "published_year", Message: "must be a year from 1 to 2027"}, "Year must be from 1 to 2027."},
		{books.ValidationError{Field: "published_year", Message: "is odd"}, "Year is odd."},
		{books.ValidationError{Field: "page_count", Message: "must be from 1 to 100000"}, "Pages must be from 1 to 100000."},
	} {
		if got := bookSentence(&c.err); got != c.want {
			t.Errorf("bookSentence(%+v) = %q, want %q", c.err, got, c.want)
		}
	}
}
