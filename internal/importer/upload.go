package importer

import (
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"

	"github.com/bibliobud/bibliobud/internal/deadline"
)

// ErrNoFile means a multipart upload has no part with the file field.
var ErrNoFile = errors.New("no file was uploaded")

// MaxUpload bounds an import upload's whole request body. Handlers
// apply it with http.MaxBytesReader.
const MaxUpload = 16 << 20

// maxFieldBytes bounds each text field read before the file.
const maxFieldBytes = 1 << 10

// Upload is a multipart/form-data request whose file is read as a
// stream, without buffering it in memory or on disk.
type Upload struct {
	// Fields holds the text fields that came before the file part.
	// Browsers send fields in form order, so put them first.
	Fields map[string]string
	File   io.Reader
}

// ReadUpload reads r's multipart body up to the part named fileField.
// The caller bounds the body (http.MaxBytesReader) beforehand; reading
// past that limit returns an *http.MaxBytesError, here or later from
// File. Errors are http.ErrNotMultipart (and other multipart errors),
// ErrNoFile, and *http.MaxBytesError.
func ReadUpload(r *http.Request, fileField string) (*Upload, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	up := &Upload{Fields: map[string]string{}}
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, ErrNoFile
		}
		if err != nil {
			return nil, err
		}
		if p.FormName() == fileField {
			up.File = p
			return up, nil
		}
		if p.FileName() == "" {
			if err := readField(up, p); err != nil {
				return nil, err
			}
		}
	}
}

// UploadOutcome is how ImportUpload ended. Handlers turn it into their
// own response.
type UploadOutcome int

const (
	Imported         UploadOutcome = iota // Result holds the counts and row errors
	UploadCanceled                        // the client went away; rows applied so far stay; write nothing
	UploadTimedOut                        // the body didn't arrive in time (see internal/deadline)
	UploadTooLarge                        // the body is over MaxUpload
	UploadUnreadable                      // not multipart, malformed, or no file part
	UploadNoSource                        // pick found no source in the fields
	UploadBadFile                         // not an export of the source; Err is the *FormatError
	UploadFailed                          // a server-side failure; Err is the cause, for the log
)

// UploadResult is what ImportUpload did.
type UploadResult struct {
	Outcome UploadOutcome
	Source  Source // the source pick chose, once it has chosen
	Result  Result // the counts; after an error part-way, of the rows already committed (see Result.Applied)
	Err     error  // with UploadBadFile and UploadFailed
}

// ImportUpload reads an import upload, a multipart/form-data request
// with the export in the "file" field, and imports it into the user's
// library. It applies the upload deadline and MaxUpload to the body.
// pick chooses the source from the text fields sent before the file.
func (s *Service) ImportUpload(w http.ResponseWriter, r *http.Request, userID int64,
	pick func(fields map[string]string) (Source, bool)) UploadResult {
	deadline.Upload(w, r)
	r.Body = http.MaxBytesReader(w, r.Body, MaxUpload)
	var tooLarge *http.MaxBytesError
	up, err := ReadUpload(r, "file")
	switch {
	case deadline.Expired(err):
		return UploadResult{Outcome: UploadTimedOut}
	case errors.As(err, &tooLarge):
		return UploadResult{Outcome: UploadTooLarge}
	case err != nil:
		return UploadResult{Outcome: UploadUnreadable}
	}
	src, ok := pick(up.Fields)
	if !ok {
		return UploadResult{Outcome: UploadNoSource}
	}
	out := UploadResult{Source: src}
	out.Result, err = s.Import(r.Context(), userID, src.Name, up.File)
	var format *FormatError
	switch {
	case errors.Is(err, context.Canceled):
		out.Outcome = UploadCanceled
	case deadline.Expired(err):
		out.Outcome = UploadTimedOut
	case errors.As(err, &tooLarge):
		out.Outcome = UploadTooLarge
	case errors.As(err, &format):
		out.Outcome, out.Err = UploadBadFile, format
	case err != nil:
		out.Outcome, out.Err = UploadFailed, err
	default:
		out.Outcome = Imported
	}
	return out
}

func readField(up *Upload, p *multipart.Part) error {
	b, err := io.ReadAll(io.LimitReader(p, maxFieldBytes+1))
	if err != nil {
		return err
	}
	if len(b) <= maxFieldBytes {
		up.Fields[p.FormName()] = string(b)
	}
	return nil
}
