package web

import (
	"strings"

	"github.com/bibliobud/bibliobud/internal/books"
)

// fieldLabels names form fields in validation sentences. Keys are the
// Field values of the auth, books and library validation errors.
var fieldLabels = map[string]string{
	// auth
	"username":         "Username",
	"email":            "Email",
	"password":         "Password",
	"current_password": "Current password",
	"new_password":     "New password",
	// books
	"isbn":           "ISBN",
	"title":          "Title",
	"authors":        "Authors",
	"publisher":      "Publisher",
	"published_year": "Year",
	"page_count":     "Pages",
	// library
	"status":      "Status",
	"rating":      "Rating",
	"started_on":  "Start date",
	"finished_on": "Finish date",
	"acquired_on": "Date acquired",
	"notes":       "Notes",
	"format":      "Format",
	"condition":   "Condition",
}

// fieldSentence turns a validation message, written without the field
// name, into a sentence for the form: "Title is required."
func fieldSentence(field, msg string) string {
	label := fieldLabels[field]
	if label == "" {
		label = field
	}
	return label + " " + msg + "."
}

// bookSentence is fieldSentence for a book validation error. The year's
// message says "must be a year from …", which after the label "Year"
// would repeat itself, so the form drops "a year ".
func bookSentence(e *books.ValidationError) string {
	msg := e.Message
	if e.Field == "published_year" {
		msg = strings.Replace(msg, "must be a year ", "must be ", 1)
	}
	return fieldSentence(e.Field, msg)
}
