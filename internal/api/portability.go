package api

import "net/http"

// importGoodreads handles POST /import/goodreads: a multipart CSV upload.
// It returns created, updated and skipped counts plus per-row errors.
func (a *API) importGoodreads(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}

// export handles GET /export: the full JSON export.
func (a *API) export(w http.ResponseWriter, r *http.Request) {
	a.notImplemented(w)
}
