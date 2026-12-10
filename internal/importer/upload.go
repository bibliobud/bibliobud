package importer

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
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
