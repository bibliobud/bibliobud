package web

import (
	"fmt"
	"net/http"

	"github.com/bibliobud/bibliobud/internal/auth"
	"github.com/bibliobud/bibliobud/internal/importer"
)

// importData is the data of the import page.
type importData struct {
	Sources []importer.Source
	Source  string // the selected source
	Error   string // why the upload failed, or ""
	Result  *importer.Result
	Label   string // the imported source's label, with Result
	Partial bool   // the import stopped part-way; Error says why
}

// importPage serves GET /import: the upload form.
func (s *Web) importPage(w http.ResponseWriter, r *http.Request) {
	data := importData{Sources: s.imp.Sources()}
	if len(data.Sources) > 0 {
		data.Source = data.Sources[0].Name
	}
	s.render(w, r, http.StatusOK, "import", data)
}

// importUpload serves POST /import: a multipart form with "source"
// before "file". It renders the counts and row errors, or the form again
// with what went wrong.
func (s *Web) importUpload(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	data := importData{Sources: s.imp.Sources()}
	fail := func(status int, msg string) {
		if data.Source == "" && len(data.Sources) > 0 {
			data.Source = data.Sources[0].Name
		}
		data.Error = msg
		s.render(w, r, status, "import", data)
	}
	up := s.imp.ImportUpload(w, r, u.ID, func(fields map[string]string) (importer.Source, bool) {
		data.Source = fields["source"]
		return s.imp.Source(data.Source)
	})
	// An import stopped part-way keeps the rows it applied: show them with
	// the error.
	const savedNote = " The rows counted above are saved; importing the file again is safe."
	partial := up.Outcome != importer.Imported && up.Result.Applied() > 0
	if partial {
		data.Result, data.Label, data.Partial = &up.Result, up.Source.Label, true
	}
	switch up.Outcome {
	case importer.UploadCanceled:
		return // the browser went away; rows applied so far stay
	case importer.UploadTimedOut:
		msg := "The upload took too long. Try again on a faster connection."
		if partial {
			msg += savedNote
		}
		fail(http.StatusRequestTimeout, msg)
	case importer.UploadTooLarge:
		fail(http.StatusRequestEntityTooLarge,
			fmt.Sprintf("The file is too large: the limit is %d MiB.", importer.MaxUpload>>20))
	case importer.UploadUnreadable:
		fail(http.StatusBadRequest, "Choose an export file to upload.")
	case importer.UploadNoSource:
		fail(http.StatusUnprocessableEntity, "Choose where the file comes from.")
	case importer.UploadBadFile:
		fail(http.StatusUnprocessableEntity, "Can't import this file from "+up.Source.Label+": "+up.Err.Error())
	case importer.UploadFailed:
		if !partial {
			s.serverError(w, r, up.Err)
			return
		}
		s.log.Error("import stopped part-way", "rows_applied", up.Result.Applied(), "err", up.Err)
		fail(http.StatusInternalServerError, "Something went wrong on our side part-way through the import."+savedNote)
	case importer.Imported:
		data.Result, data.Label = &up.Result, up.Source.Label
		s.render(w, r, http.StatusOK, "import", data)
	default:
		s.serverError(w, r, fmt.Errorf("import upload: unexpected outcome %d", up.Outcome))
	}
}
