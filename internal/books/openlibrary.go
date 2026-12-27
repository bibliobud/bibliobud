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

// Result is an edition on Open Library that isn't stored here. Lookup on its
// ISBN stores it. Zero PublishedYear or PageCount means unknown.
type Result struct {
	ISBN13        string // "" only in a list of editions
	Title         string
	Authors       []string // nil in a list of editions
	Publisher     string
	PublishedYear int
	CoverURL      string
	Work          string // Open Library's id for the work, or ""

	// Only in search results: how many editions the work has.
	Editions int
	// Only in a list of editions.
	PageCount int
	Format    string // as someone typed it, such as "Paperback"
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
		client = &http.Client{} // get sets a timeout for each request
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

// request is one Open Library request.
type request struct {
	endpoint string // its name in the log
	path     string // with the query
	// maxWait is how far off its turn may be: limiter.maxWait, or
	// limiter.giveWayWait for a request that gives way to others.
	maxWait time.Duration
	timeout time.Duration // for the answer, without the wait for its turn
}

// get sends r to Open Library and decodes the JSON body into v. It is the
// only place requests are sent: it waits its turn in the rate limiter,
// honours backoffs and records the limiter wait and upstream latency.
// Callers count the outcome (see metrics.count), since only they know
// whether an answer found anything. 404 is ErrNotFound. Rate limiting and
// 503 are ErrBusy; transport failures, timeouts and other error statuses
// are ErrUnavailable.
func (o *openLibrary) get(ctx context.Context, r request, v any) error {
	waited, err := o.limiter.acquire(ctx, r.maxWait)
	if err == nil || waited > 0 {
		o.metrics.observeWait(waited)
	}
	if err != nil {
		return err
	}
	start := o.now()
	defer func() { o.metrics.observeLatency(r.endpoint, o.now().Sub(start)) }()
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.base+r.path, nil)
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
		return fmt.Errorf("%w: %s answered %s; backing off %s", ErrBusy, req.URL.Path, resp.Status, min(d, maxBackoff))
	case resp.StatusCode == http.StatusServiceUnavailable:
		// It may say when to come back.
		if d, ok := retryAfter(resp.Header.Get("Retry-After"), o.now()); ok {
			o.limiter.backoff(d)
		}
		return fmt.Errorf("%w: %s answered %s", ErrBusy, req.URL.Path, resp.Status)
	case resp.StatusCode != http.StatusOK:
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

// olEdition is the part of an /api/books?jscmd=details entry we use.
type olEdition struct {
	Details struct {
		Title    string `json:"title"`
		Subtitle string `json:"subtitle"`
		Authors  []struct {
			Name string `json:"name"`
		} `json:"authors"`
		Publishers    []string   `json:"publishers"`
		PublishDate   string     `json:"publish_date"`
		NumberOfPages looseInt   `json:"number_of_pages"`
		Covers        []looseInt `json:"covers"`
		Works         []struct {
			Key string `json:"key"` // "/works/OL27413855W"
		} `json:"works"`
	} `json:"details"`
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
	if len(nb.Authors) == 0 {
		// Many editions name their authors only on the work. The edition
		// is good enough without them if this fails.
		if authors, err := o.fetchAuthors(ctx, isbn13); err == nil {
			nb.Authors = authors
			sanitize(&nb, o.now().Year()+1)
		}
	}
	return nb, nil
}

// How long to wait for an answer. Searches are slow: 5 to 7 seconds isn't
// rare, and an overloaded one takes 10 to say so with a 503. authorsTimeout includes the wait for the request's turn, because
// someone is waiting for a book that is already there.
const (
	lookupTimeout  = 5 * time.Second
	searchTimeout  = 12 * time.Second
	authorsTimeout = 3 * time.Second
)

// workIDRE matches Open Library's work ids.
var workIDRE = regexp.MustCompile(`^OL[0-9]{1,15}W$`)

// fetchAuthors asks Open Library's search for the authors of the work that
// isbn13 belongs to. It gives way: if several others are waiting for a turn,
// it fails with ErrBusy.
func (o *openLibrary) fetchAuthors(ctx context.Context, isbn13 string) (authors []string, err error) {
	defer func() { o.metrics.count(endpointSearch, outcome(err)) }()
	ctx, cancel := context.WithTimeout(ctx, authorsTimeout)
	defer cancel()
	v := url.Values{"q": {"isbn:" + isbn13}, "limit": {"1"}, "fields": {"author_name"}}
	var resp olSearch
	if err := o.get(ctx, request{endpointSearch, "/search.json?" + v.Encode(), o.limiter.giveWayWait, authorsTimeout}, &resp); err != nil {
		return nil, err
	}
	if len(resp.Docs) == 0 {
		return nil, ErrNotFound
	}
	return resp.Docs[0].AuthorName, nil
}

// fetchEdition asks Open Library for isbn13. It asks for the ISBN-10 form
// too, because older editions are often filed under only that. Of the two
// forms of the answer, only jscmd=details has the work id.
func (o *openLibrary) fetchEdition(ctx context.Context, isbn13 string) (NewBook, error) {
	keys := []string{"ISBN:" + isbn13}
	if isbn10, ok := ISBN10(isbn13); ok {
		keys = append(keys, "ISBN:"+isbn10)
	}
	q := url.Values{"bibkeys": {strings.Join(keys, ",")}, "format": {"json"}, "jscmd": {"details"}}
	var found map[string]olEdition
	if err := o.get(ctx, request{endpointBooks, "/api/books?" + q.Encode(), o.limiter.maxWait, lookupTimeout}, &found); err != nil {
		return NewBook{}, err
	}
	for _, k := range keys {
		entry, ok := found[k]
		if !ok {
			continue
		}
		e := entry.Details
		nb := NewBook{
			ISBN:          isbn13,
			Title:         joinTitle(e.Title, e.Subtitle),
			PublishedYear: parseYear(e.PublishDate),
			PageCount:     int(e.NumberOfPages),
			CoverURL:      coverURL(e.Covers),
			Source:        SourceOpenLibrary,
		}
		for _, a := range e.Authors {
			nb.Authors = append(nb.Authors, a.Name)
		}
		if len(e.Publishers) > 0 {
			nb.Publisher = e.Publishers[0]
		}
		if len(e.Works) > 0 {
			nb.OpenLibraryWork = workID(e.Works[0].Key)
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
		EditionCount     looseInt `json:"edition_count"`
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
const searchFields = "key,edition_count,title,author_name,first_publish_year," +
	"editions,editions.title,editions.isbn,editions.publisher,editions.publish_date,editions.cover_i"

// openEndedRE matches searches that would change what a condition after them
// means: with a quote or bracket, which may be unclosed, or ending in an
// operator.
var openEndedRE = regexp.MustCompile(`["()\[\]{}]|(^|\s)(AND|OR|NOT)$|[-+!\\]$`)

// withISBN limits a search to works that have an ISBN, and makes Open
// Library pick an edition that has one: results without an ISBN are left
// out, since they can't be looked up. A search that matches openEndedRE goes
// without the condition and can return fewer results.
func withISBN(q string) string {
	if openEndedRE.MatchString(q) {
		return q
	}
	return q + " isbn:*"
}

func (o *openLibrary) search(ctx context.Context, q string, limit int) (_ []Result, err error) {
	defer func() { o.metrics.count(endpointSearch, outcome(err)) }()
	v := url.Values{"q": {withISBN(q)}, "limit": {strconv.Itoa(limit)}, "fields": {searchFields}}
	var resp olSearch
	if err := o.get(ctx, request{endpointSearch, "/search.json?" + v.Encode(), o.limiter.maxWait, searchTimeout}, &resp); err != nil {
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
		isbn := firstISBN(ed.ISBN)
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
		nb.CoverURL = coverURL([]looseInt{ed.CoverI})
		sanitize(&nb, o.now().Year()+1)
		if nb.Title == "" {
			continue
		}
		out = append(out, Result{
			ISBN13: isbn, Title: nb.Title, Authors: nb.Authors, Publisher: nb.Publisher,
			PublishedYear: nb.PublishedYear, CoverURL: nb.CoverURL,
			Work: workID(d.Key), Editions: int(d.EditionCount),
		})
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

// EditionsPageSize is how many editions OpenLibraryEditions returns at most.
const EditionsPageSize = 50

// olEditions is the part of a /works/<id>/editions.json response we use.
type olEditions struct {
	Size    int `json:"size"` // of the whole list
	Entries []struct {
		Title         string     `json:"title"`
		Subtitle      string     `json:"subtitle"`
		ISBN13        []string   `json:"isbn_13"`
		ISBN10        []string   `json:"isbn_10"`
		Publishers    []string   `json:"publishers"`
		PublishDate   string     `json:"publish_date"`
		NumberOfPages looseInt   `json:"number_of_pages"`
		Format        string     `json:"physical_format"`
		Covers        []looseInt `json:"covers"`
	} `json:"entries"`
}

// editions lists the editions of a work from offset on. more reports
// whether there are others after them.
func (o *openLibrary) editions(ctx context.Context, work string, offset int) (out []Result, more bool, err error) {
	defer func() { o.metrics.count(endpointEditions, outcome(err)) }()
	path := fmt.Sprintf("/works/%s/editions.json?limit=%d&offset=%d", work, EditionsPageSize, offset)
	var resp olEditions
	if err := o.get(ctx, request{endpointEditions, path, o.limiter.maxWait, lookupTimeout}, &resp); err != nil {
		return nil, false, err
	}
	for _, e := range resp.Entries {
		nb := NewBook{
			Title:         joinTitle(e.Title, e.Subtitle),
			PublishedYear: parseYear(e.PublishDate),
			PageCount:     int(e.NumberOfPages),
		}
		if len(e.Publishers) > 0 {
			nb.Publisher = e.Publishers[0]
		}
		sanitize(&nb, o.now().Year()+1)
		out = append(out, Result{
			ISBN13: firstISBN(append(e.ISBN13, e.ISBN10...)), Title: nb.Title, Publisher: nb.Publisher,
			PublishedYear: nb.PublishedYear, PageCount: nb.PageCount, CoverURL: coverURL(e.Covers),
			Format: truncate(strings.TrimSpace(e.Format), maxFormatLen), Work: work,
		})
	}
	return out, offset+len(resp.Entries) < resp.Size && len(resp.Entries) > 0, nil
}

// maxFormatLen bounds Result.Format, in characters.
const maxFormatLen = 50

// firstISBN returns the first valid ISBN as an ISBN-13, or "".
func firstISBN(isbns []string) string {
	for _, raw := range isbns {
		if n, err := NormalizeISBN(raw); err == nil {
			return n
		}
	}
	return ""
}

// workID takes the id out of a key such as "/works/OL27413855W".
func workID(key string) string { return strings.TrimPrefix(key, "/works/") }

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

// coverURL is the address of the first cover in ids, or "". Open Library
// uses -1, which looseInt reads as 0, for a cover that was removed.
func coverURL(ids []looseInt) string {
	for _, id := range ids {
		if id > 0 {
			return fmt.Sprintf("%sb/id/%d-M.jpg", coverPrefix, id)
		}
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
