package importer

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/bibliobud/bibliobud/internal/deadline"
)

// MaxUpload bounds an import upload's whole request body.
const MaxUpload = 16 << 20

// ErrInvalidUpload means the request isn't well-formed
// multipart/form-data with a "file" field.
var ErrInvalidUpload = errors.New("invalid upload")

// ImportUpload reads an import upload, a multipart/form-data request
// with the export in the "file" field, and imports it from src into the
// user's library. It applies the upload deadline and MaxUpload to the
// body. The file is read as a stream, without buffering the upload in
// memory or on disk.
//
// Besides Import's errors it returns ErrInvalidUpload, an
// *http.MaxBytesError for a body over MaxUpload, and an error
// deadline.Expired recognizes for one that took too long. Check for
// those two first: they can also be the cause inside ErrInvalidUpload.
func (s *Service) ImportUpload(w http.ResponseWriter, r *http.Request, userID int64, src Source) (Result, error) {
	deadline.Upload(w, r)
	r.Body = http.MaxBytesReader(w, r.Body, MaxUpload)
	file, err := uploadedFile(r)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %w", ErrInvalidUpload, err)
	}
	return s.Import(r.Context(), userID, src, file)
}

// uploadedFile returns the "file" part of r's multipart body, skipping
// any parts before it.
func uploadedFile(r *http.Request) (io.Reader, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	for {
		p, err := mr.NextPart()
		if err != nil {
			return nil, err // io.EOF if there is no such part
		}
		if p.FormName() == "file" {
			return p, nil
		}
	}
}
