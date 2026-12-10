package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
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

// TestAddBookYearSentence checks the books package's year message reads
// naturally after the form's "Year" label.
func TestAddBookYearSentence(t *testing.T) {
	e := newTestEnv(t)
	body := wantHTML(t, post(t, e.mux, "/books", url.Values{"title": {"T"}, "published_year": {"3000"}}, e.cookie()), http.StatusUnprocessableEntity)
	if !strings.Contains(body, "Year must be from 1 to ") {
		t.Errorf("body lacks the year sentence:\n%s", body)
	}
}
