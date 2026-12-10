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
}

// importLibrary handles POST /import/{source}: a multipart/form-data
// upload with the export in the "file" field. It answers 200 with the
// counts and row errors; problems with single rows don't fail it.
func (a *API) importLibrary(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	name := r.PathValue("source")
	if _, ok := a.imp.Source(name); !ok {
		var names []string
		for _, s := range a.imp.Sources() {
			names = append(names, s.Name)
		}
		a.writeError(w, http.StatusNotFound, "unknown_source",
			fmt.Sprintf("no import source %q; sources are %s", name, strings.Join(names, ", ")))
		return
	}
	deadline.Upload(w, r)
	r.Body = http.MaxBytesReader(w, r.Body, importer.MaxUpload)
	var tooLarge *http.MaxBytesError
	up, err := importer.ReadUpload(r, "file")
	if deadline.Expired(err) {
		a.requestTimeout(w)
		return
	}
	if errors.As(err, &tooLarge) {
		a.uploadTooLarge(w)
		return
	}
	if err != nil {
		// Not multipart, malformed, or no file part: the client's fault.
		a.writeError(w, http.StatusBadRequest, "invalid_upload",
			`send the export as multipart/form-data in a field named "file"`)
		return
	}
	res, err := a.imp.Import(r.Context(), u.ID, name, up.File)
	var format *importer.FormatError
	switch {
	case errors.Is(err, context.Canceled):
		return // the client went away; rows applied so far stay
	case deadline.Expired(err):
		a.requestTimeout(w)
		return
	case errors.As(err, &tooLarge):
		a.uploadTooLarge(w)
		return
	case errors.As(err, &format):
		a.writeError(w, http.StatusUnprocessableEntity, "invalid_csv", format.Message)
		return
	case err != nil:
		a.serverError(w, r, err)
		return
	}
	out := importResultJSON{
		Source: res.Source, Created: res.Created, Updated: res.Updated, Skipped: res.Skipped,
		Failed: res.Failed, ErrorCount: res.ErrorCount, Errors: make([]rowErrorJSON, 0, len(res.Errors)),
	}
	for _, e := range res.Errors {
		out.Errors = append(out.Errors, rowErrorJSON(e))
	}
	a.writeJSON(w, http.StatusOK, out)
}

func (a *API) uploadTooLarge(w http.ResponseWriter) {
	a.writeError(w, http.StatusRequestEntityTooLarge, "request_too_large",
		fmt.Sprintf("the upload must be at most %d MiB", importer.MaxUpload>>20))
}

type exportJSON struct {
	Format     string       `json:"format"`
	Version    int          `json:"version"`
	ExportedAt time.Time    `json:"exported_at"`
	User       userJSON     `json:"user"`
	Shelves    []shelfJSON  `json:"shelves"`
	Tags       []tagJSON    `json:"tags"`
	Library    []detailJSON `json:"library"`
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
		Format: "bibliobud", Version: 1, ExportedAt: now, User: newUserJSON(u),
		Shelves: make([]shelfJSON, 0, len(ex.Shelves)), Tags: make([]tagJSON, 0, len(ex.Tags)),
		Library: make([]detailJSON, 0, len(ex.Entries)),
	}
	for _, s := range ex.Shelves {
		out.Shelves = append(out.Shelves, newShelfJSON(s))
	}
	for _, t := range ex.Tags {
		out.Tags = append(out.Tags, newTagJSON(t))
	}
	for _, d := range ex.Entries {
		out.Library = append(out.Library, newDetailJSON(d))
	}
	w.Header().Set("Content-Disposition",
		`attachment; filename="bibliobud-export-`+now.Format(time.DateOnly)+`.json"`)
	deadline.Download(w, r)
	a.writeJSON(w, http.StatusOK, out)
}
