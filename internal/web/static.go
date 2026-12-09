package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// Static files are served from memory under /static/. Each file's URL
// carries a short hash of its content, /static/app.css?v=<hash>, which
// templates get from the asset function. A request whose v matches the
// current hash is cached for a year as immutable: a new build that changes
// the file changes its URL. Any other request (no v, or a stale one) gets
// no-cache, so the browser revalidates with the ETag.

// staticTypes maps the extensions allowed in static/ to their content
// types. It is explicit rather than read from package mime, because on
// Windows that consults the registry, which can map .js to text/plain.
var staticTypes = map[string]string{
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".svg":  "image/svg+xml",
	".png":  "image/png",
	".ico":  "image/x-icon",
	".webp": "image/webp",
}

type staticFile struct {
	data  []byte
	hash  string
	ctype string
}

// staticFiles holds every file under static/, keyed by its path relative
// to that directory ("app.css").
type staticFiles struct {
	files map[string]staticFile
}

func loadStatic(fsys fs.FS, dir string) (*staticFiles, error) {
	sf := &staticFiles{files: map[string]staticFile{}}
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ctype, ok := staticTypes[path.Ext(p)]
		if !ok {
			return fmt.Errorf("web: static file %s has no known content type; add its extension to staticTypes", p)
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		name := strings.TrimPrefix(p, dir+"/")
		sf.files[name] = staticFile{data: data, hash: hex.EncodeToString(sum[:8]), ctype: ctype}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return sf, nil
}

// url returns the versioned URL of static file name, or an error if there
// is no such file, which fails the template that asked for it.
func (sf *staticFiles) url(name string) (string, error) {
	f, ok := sf.files[name]
	if !ok {
		return "", fmt.Errorf("web: no static file %q", name)
	}
	return "/static/" + name + "?v=" + f.hash, nil
}

// serveStatic serves GET /static/{path...}. Unknown paths, including
// directories, get the HTML 404 page.
func (s *Web) serveStatic(w http.ResponseWriter, r *http.Request) {
	s.serveFile(w, r, r.PathValue("path"))
}

// favicon serves GET /favicon.ico, which browsers request even when the
// page links an SVG icon, so the request does not log a 404.
func (s *Web) favicon(w http.ResponseWriter, r *http.Request) {
	s.serveFile(w, r, "favicon.svg")
}

func (s *Web) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	f, ok := s.static.files[name]
	if !ok {
		s.notFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.ctype)
	h.Set("ETag", `"`+f.hash+`"`)
	h.Set("X-Content-Type-Options", "nosniff")
	if r.URL.Query().Get("v") == f.hash {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	// ServeContent handles HEAD, Range and If-None-Match against the ETag.
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(f.data))
}
