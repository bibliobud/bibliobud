package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/deadline"
	"github.com/bibliobud/bibliobud/internal/importer"
	"github.com/bibliobud/bibliobud/internal/library"
)

type rowErrorJSON struct {
	Row     int    `json:"row"`
	Message string `json:"message"`
}

type importResultJSON struct {
	Source     string         `json:"source"`
	Created    int            `json:"created"`
	Updated    int            `json:"updated"`
	Skipped    int            `json:"skipped"`
	Failed     int            `json:"failed"`
	ErrorCount int            `json:"error_count"`
	Errors     []rowErrorJSON `json:"errors"`
	// ReplacedRatings are the ratings that the file's replaced.
	ReplacedRatings []replacedRatingJSON `json:"replaced_ratings"`
	// LikelyMatches are pairs of books in your library that may be editions
	// of one book. PUT /books/{book.id}/work with same_as links them.
	LikelyMatches []likelyMatchJSON `json:"likely_matches"`
}

type replacedRatingJSON struct {
	Book bookJSON       `json:"book"`
	Old  library.Rating `json:"old"`
	New  library.Rating `json:"new"`
}

type likelyMatchJSON struct {
	Book   bookJSON `json:"book"`
	SameAs bookJSON `json:"same_as"`
}

// importLibrary handles POST /import/{source}: a multipart/form-data
// upload with the export in the "file" field. It answers 200 with the
// counts and row errors; problems with single rows don't fail it. Rows
// are committed one at a time, so after a 500 the rows applied before it
// stay; importing the file again is safe.
func (a *API) importLibrary(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	name := r.PathValue("source")
	src, ok := a.imp.Source(name)
	if !ok {
		var names []string
		for _, s := range a.imp.Sources() {
			names = append(names, s.Name)
		}
		a.writeError(w, http.StatusNotFound, "unknown_source",
			fmt.Sprintf("no import source %q; sources are %s", name, strings.Join(names, ", ")))
		return
	}
	res, err := a.imp.ImportUpload(w, r, u.ID, src)
	var tooLarge *http.MaxBytesError
	var badFile *importer.FormatError
	switch {
	case err == nil:
	case errors.Is(err, context.Canceled):
		return // the client went away; rows applied so far stay
	case deadline.Expired(err):
		a.requestTimeout(w)
		return
	case errors.As(err, &tooLarge):
		a.writeError(w, http.StatusRequestEntityTooLarge, "request_too_large",
			fmt.Sprintf("the upload must be at most %d MiB", importer.MaxUpload>>20))
		return
	case errors.Is(err, importer.ErrInvalidUpload):
		a.writeError(w, http.StatusBadRequest, "invalid_upload",
			`send the export as multipart/form-data in a field named "file"`)
		return
	case errors.As(err, &badFile):
		a.writeError(w, http.StatusUnprocessableEntity, "invalid_csv", badFile.Error())
		return
	default:
		a.serverError(w, r, fmt.Errorf("import stopped after %d rows applied: %w", res.Applied(), err))
		return
	}
	out := importResultJSON{
		Source: src.Name, Created: res.Created, Updated: res.Updated, Skipped: res.Skipped,
		Failed: res.Failed, ErrorCount: res.ErrorCount, Errors: make([]rowErrorJSON, 0, len(res.Errors)),
	}
	for _, e := range res.Errors {
		out.Errors = append(out.Errors, rowErrorJSON(e))
	}
	out.ReplacedRatings = make([]replacedRatingJSON, 0, len(res.Replaced))
	for _, r := range res.Replaced {
		out.ReplacedRatings = append(out.ReplacedRatings, replacedRatingJSON{newBookJSON(r.Book), r.Old, r.New})
	}
	out.LikelyMatches = make([]likelyMatchJSON, 0, len(res.Matches))
	for _, m := range res.Matches {
		out.LikelyMatches = append(out.LikelyMatches, likelyMatchJSON{newBookJSON(m.Book), newBookJSON(m.Other)})
	}
	a.writeJSON(w, http.StatusOK, out)
}

type exportJSON struct {
	Format     string           `json:"format"`
	Version    int              `json:"version"`
	ExportedAt time.Time        `json:"exported_at"`
	User       userJSON         `json:"user"`
	Shelves    []collectionJSON `json:"shelves"`
	Tags       []collectionJSON `json:"tags"`
	Library    []detailJSON     `json:"library"`
}

// export handles GET /export: everything the user has, as one JSON
// document, offered as a file download.
func (a *API) export(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	ex, err := a.lib.Export(r.Context(), u.ID)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	now := time.Now().UTC()
	out := exportJSON{
		Format: "bibliobud", Version: 2, ExportedAt: now, User: newUserJSON(u),
		Shelves: newCollectionsJSON(ex.Shelves), Tags: newCollectionsJSON(ex.Tags),
		Library: make([]detailJSON, 0, len(ex.Entries)),
	}
	for _, d := range ex.Entries {
		out.Library = append(out.Library, newDetailJSON(d))
	}
	w.Header().Set("Content-Disposition",
		`attachment; filename="bibliobud-export-`+now.Format(time.DateOnly)+`.json"`)
	deadline.Download(w, r)
	a.writeJSON(w, http.StatusOK, out)
}
