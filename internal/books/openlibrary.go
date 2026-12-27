package books

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// UserAgent identifies BiblioBud to Open Library, which asks API clients
// to say who they are. It names the project, never the person running it,
// unless they opt in with Options.Contact.
const UserAgent = "BiblioBud (+https://github.com/bibliobud/bibliobud; self-hosted book tracker)"

// ValidateContact checks a contact email for the Open Library User-Agent:
// empty, or a bare address such as admin@example.org.
func ValidateContact(addr string) error {
	if addr == "" {
		return nil
	}
	a, err := mail.ParseAddress(addr)
	if err != nil || a.Name != "" || a.Address != addr || strings.ContainsAny(addr, "()\\\"; \t\r\n") {
		return fmt.Errorf("%q is not a bare email address such as admin@example.org", addr)
	}
	return nil
}

// userAgentFor is UserAgent with the contact email, if there is one.
func userAgentFor(contact string) string {
	if contact == "" {
		return UserAgent
	}
	return strings.TrimSuffix(UserAgent, ")") + "; contact: " + contact + ")"
}

// maxResponse bounds an Open Library response body.
const maxResponse = 1 << 20

// Result is one Open Library search hit: an edition that can be looked up
// by its ISBN. Zero PublishedYear means unknown.
type Result struct {
	ISBN13        string
	Title         string
	Authors       []string
	Publisher     string
	PublishedYear int
	CoverURL      string
}

// openLibrary is one Service's Open Library client, with its rate limiter,
// negative cache and metrics. Open Library limits the whole process (by IP
// and User-Agent), so a process builds one Service and shares it between
// the web UI and the API.
type openLibrary struct {
	base      string
	client    *http.Client
	userAgent string
	now       func() time.Time
	limiter   *limiter
	misses    *negCache // ISBNs Open Library doesn't know
	metrics   *metrics
}

// newOpenLibrary returns a client for opts, filling in the defaults. The
// clock and sleep are time.Now and sleepCtx except in tests.
func newOpenLibrary(opts Options, now func() time.Time, sleep func(context.Context, time.Duration) error) *openLibrary {
	base := opts.OpenLibraryURL
	if base == "" {
		base = "https://openlibrary.org"
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: DefaultTimeout}
	}
	interval := opts.RequestInterval
	if interval <= 0 {
		interval = intervalFor(opts.Contact)
	}
	return &openLibrary{
		base:      strings.TrimSuffix(base, "/"),
		client:    client,
		userAgent: userAgentFor(opts.Contact),
		now:       now,
		limiter:   newLimiter(interval, now, sleep),
		misses:    newNegCache(negCacheTTL, negCacheMax, now),
		metrics:   newMetrics(),
	}
}

// get fetches path (with its query) from Open Library and decodes the
// JSON body into v. It is the only place requests are sent: it waits its
// turn in the rate limiter, honours backoffs and records the limiter wait
// and upstream latency under endpoint. Callers count the outcome (see
// metrics.count), since only they know whether an answer found anything.
// Transport failures, timeouts, rate limiting and error statuses other
// than 404 are ErrUnavailable; 404 is ErrNotFound.
func (o *openLibrary) get(ctx context.Context, endpoint, path string, v any) error {
	waited, err := o.limiter.acquire(ctx)
	if err == nil || waited > 0 {
		o.metrics.observeWait(waited)
	}
	if err != nil {
		return err
	}
	start := o.now()
	defer func() { o.metrics.observeLatency(endpoint, o.now().Sub(start)) }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.base+path, nil)
	if err != nil {
		return fmt.Errorf("books: open library request: %w", err)
	}
	req.Header.Set("User-Agent", o.userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := o.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() {
		// Drain a little so the connection can be reused after an error
		// status.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		resp.Body.Close()
	}()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case resp.StatusCode == http.StatusTooManyRequests:
		d, ok := retryAfter(resp.Header.Get("Retry-After"), o.now())
		if !ok || d <= 0 {
			// A 429 always pauses us: "0" or a past date would otherwise
			// mean retrying at full rate while throttled.
			d = defaultBackoff
		}
		o.limiter.backoff(d)
		return fmt.Errorf("%w: %s answered %s; backing off %s", errRateLimited, req.URL.Path, resp.Status, min(d, maxBackoff))
	case resp.StatusCode != http.StatusOK:
		// A 503 may say when to come back; nothing else is retried sooner
		// than the limiter allows anyway.
		if d, ok := retryAfter(resp.Header.Get("Retry-After"), o.now()); ok && resp.StatusCode == http.StatusServiceUnavailable {
			o.limiter.backoff(d)
		}
		return fmt.Errorf("%w: %s answered %s", ErrUnavailable, req.URL.Path, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return fmt.Errorf("%w: read %s: %v", ErrUnavailable, req.URL.Path, err)
	}
	if len(body) > maxResponse {
		return fmt.Errorf("%w: %s response is over %d bytes", ErrUnavailable, req.URL.Path, maxResponse)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("%w: %s sent malformed JSON: %v", ErrUnavailable, req.URL.Path, err)
	}
	return nil
}

// olEdition is the part of an /api/books?jscmd=data entry we use.
type olEdition struct {
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Authors  []struct {
		Name string `json:"name"`
	} `json:"authors"`
	Publishers []struct {
		Name string `json:"name"`
	} `json:"publishers"`
	PublishDate   string   `json:"publish_date"`
	NumberOfPages looseInt `json:"number_of_pages"`
	Cover         struct {
		Medium string `json:"medium"`
	} `json:"cover"`
}

// edition fetches the edition with isbn13. An ISBN Open Library didn't
// know within the last negCacheTTL is answered ErrNotFound without asking
// again.
func (o *openLibrary) edition(ctx context.Context, isbn13 string) (NewBook, error) {
	if o.misses.has(isbn13) {
		o.metrics.count(endpointBooks, outcomeCachedNotFound)
		return NewBook{}, ErrNotFound
	}
	nb, err := o.fetchEdition(ctx, isbn13)
	o.metrics.count(endpointBooks, outcome(err))
	if errors.Is(err, ErrNotFound) {
		o.misses.add(isbn13)
	}
	if err != nil {
		return nb, err
	}
	// Both are extras, so the edition is stored without them if this fails.
	if work, authors, err := o.fetchWork(ctx, isbn13); err == nil {
		nb.OpenLibraryWork = work
		if len(nb.Authors) == 0 {
			nb.Authors = authors
			sanitize(&nb, o.now().Year()+1)
		}
	}
	return nb, nil
}

// workTimeout bounds fetchWork, with its wait for the rate limit: someone
// is waiting for an answer that is already there.
const workTimeout = 3 * time.Second

// workIDRE matches Open Library's work ids.
var workIDRE = regexp.MustCompile(`^OL[0-9]{1,15}W$`)

// fetchWork asks Open Library's search for the work and the authors of
// isbn13. The /api/books answer has no work id, and its other form that
// does (jscmd=details) leaves out authors that are only on the work.
func (o *openLibrary) fetchWork(ctx context.Context, isbn13 string) (work string, authors []string, err error) {
	defer func() { o.metrics.count(endpointSearch, outcome(err)) }()
	ctx, cancel := context.WithTimeout(ctx, workTimeout)
	defer cancel()
	v := url.Values{"q": {"isbn:" + isbn13}, "limit": {"1"}, "fields": {"key,author_name"}}
	var resp olSearch
	if err := o.get(ctx, endpointSearch, "/search.json?"+v.Encode(), &resp); err != nil {
		return "", nil, err
	}
	if len(resp.Docs) == 0 {
		return "", nil, ErrNotFound
	}
	return strings.TrimPrefix(resp.Docs[0].Key, "/works/"), resp.Docs[0].AuthorName, nil
}

// fetchEdition asks Open Library for isbn13. It asks for the ISBN-10 form
// too, because older editions are often filed under only that.
func (o *openLibrary) fetchEdition(ctx context.Context, isbn13 string) (NewBook, error) {
	keys := []string{"ISBN:" + isbn13}
	if isbn10, ok := ISBN10(isbn13); ok {
		keys = append(keys, "ISBN:"+isbn10)
	}
	q := url.Values{"bibkeys": {strings.Join(keys, ",")}, "format": {"json"}, "jscmd": {"data"}}
	var found map[string]olEdition
	if err := o.get(ctx, endpointBooks, "/api/books?"+q.Encode(), &found); err != nil {
		return NewBook{}, err
	}
	for _, k := range keys {
		e, ok := found[k]
		if !ok {
			continue
		}
		nb := NewBook{
			ISBN:          isbn13,
			Title:         joinTitle(e.Title, e.Subtitle),
			PublishedYear: parseYear(e.PublishDate),
			PageCount:     int(e.NumberOfPages),
			CoverURL:      coverURL(e.Cover.Medium),
			Source:        SourceOpenLibrary,
		}
		for _, a := range e.Authors {
			nb.Authors = append(nb.Authors, a.Name)
		}
		if len(e.Publishers) > 0 {
			nb.Publisher = e.Publishers[0].Name
		}
		sanitize(&nb, o.now().Year()+1)
		if nb.Title == "" {
			return NewBook{}, ErrNotFound // nothing worth storing
		}
		return nb, nil
	}
	return NewBook{}, ErrNotFound
}

// olSearch is the part of a /search.json response we use.
type olSearch struct {
	Docs []struct {
		Key              string   `json:"key"` // "/works/OL27413855W"
		Title            string   `json:"title"`
		AuthorName       []string `json:"author_name"`
		FirstPublishYear looseInt `json:"first_publish_year"`
		Editions         struct {
			Docs []struct {
				Title       string   `json:"title"`
				ISBN        []string `json:"isbn"`
				Publisher   []string `json:"publisher"`
				PublishDate []string `json:"publish_date"`
				CoverI      looseInt `json:"cover_i"`
			} `json:"docs"`
		} `json:"editions"`
	} `json:"docs"`
}

// searchFields asks for each work's best-matching edition, so every
// result comes with one edition's ISBN instead of the work's hundreds.
const searchFields = "key,title,author_name,first_publish_year," +
	"editions,editions.key,editions.title,editions.isbn,editions.publisher,editions.publish_date,editions.cover_i"

func (o *openLibrary) search(ctx context.Context, q string, limit int) (_ []Result, err error) {
	defer func() { o.metrics.count(endpointSearch, outcome(err)) }()
	v := url.Values{"q": {q}, "limit": {strconv.Itoa(limit)}, "fields": {searchFields}}
	var resp olSearch
	if err := o.get(ctx, endpointSearch, "/search.json?"+v.Encode(), &resp); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, fmt.Errorf("%w: search answered 404", ErrUnavailable)
		}
		return nil, err
	}
	out := []Result{}
	seen := map[string]bool{}
	for _, d := range resp.Docs {
		if len(d.Editions.Docs) == 0 {
			continue
		}
		ed := d.Editions.Docs[0]
		isbn := ""
		for _, raw := range ed.ISBN {
			if n, err := NormalizeISBN(raw); err == nil {
				isbn = n
				break
			}
		}
		if isbn == "" || seen[isbn] {
			continue
		}
		seen[isbn] = true
		nb := NewBook{Title: ed.Title, Authors: d.AuthorName}
		if nb.Title == "" {
			nb.Title = d.Title
		}
		if len(ed.Publisher) > 0 {
			nb.Publisher = ed.Publisher[0]
		}
		if len(ed.PublishDate) > 0 {
			nb.PublishedYear = parseYear(ed.PublishDate[0])
		}
		if nb.PublishedYear == 0 {
			nb.PublishedYear = int(d.FirstPublishYear)
		}
		if ed.CoverI > 0 {
			nb.CoverURL = fmt.Sprintf("%sb/id/%d-M.jpg", coverPrefix, ed.CoverI)
		}
		sanitize(&nb, o.now().Year()+1)
		if nb.Title == "" {
			continue
		}
		out = append(out, Result{
			ISBN13: isbn, Title: nb.Title, Authors: nb.Authors, Publisher: nb.Publisher,
			PublishedYear: nb.PublishedYear, CoverURL: nb.CoverURL,
		})
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// looseInt decodes a JSON number or numeric string as a whole number.
// Open Library's data is hand-entered, so a field that is usually a
// number is sometimes a string or a fraction; anything that doesn't
// parse becomes 0 (unknown) instead of failing the whole response.
type looseInt int

func (n *looseInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil && f >= 0 && f < 1e9 {
		*n = looseInt(f)
	} else {
		*n = 0
	}
	return nil
}

func joinTitle(title, subtitle string) string {
	title, subtitle = strings.TrimSpace(title), strings.TrimSpace(subtitle)
	if title == "" || subtitle == "" {
		return title
	}
	return title + ": " + subtitle
}

var yearRE = regexp.MustCompile(`\b\d{4}\b`)

// parseYear returns the first four-digit number in an Open Library
// publish_date such as "October 1, 1988" or "1988", or 0.
func parseYear(s string) int {
	y, _ := strconv.Atoi(yearRE.FindString(s))
	return y
}

// coverURL keeps a cover link only if it points at Open Library's cover
// server.
func coverURL(u string) string {
	if strings.HasPrefix(u, coverPrefix) {
		return u
	}
	return ""
}

// sanitize makes data from Open Library or an import fit the limits Add
// enforces, so a long title or an odd page count shortens or drops a field
// instead of failing the whole lookup or imported row.
func sanitize(nb *NewBook, maxYear int) {
	nb.Title = truncate(strings.TrimSpace(nb.Title), MaxTitleLen)
	nb.Publisher = truncate(strings.TrimSpace(nb.Publisher), MaxPublisherLen)
	var authors []string
	for _, a := range nb.Authors {
		if a = truncate(strings.TrimSpace(a), MaxAuthorLen); a != "" {
			authors = append(authors, a)
		}
		if len(authors) == MaxAuthors {
			break
		}
	}
	nb.Authors = authors
	if nb.PageCount < 0 || nb.PageCount > MaxPageCount {
		nb.PageCount = 0
	}
	// Validation allows up to next year; drop anything outside that
	// rather than guess.
	if nb.PublishedYear < 1 || nb.PublishedYear > maxYear {
		nb.PublishedYear = 0
	}
}

// truncate shortens s to at most n characters.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n]))
}
