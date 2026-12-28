// Package container smoke-tests a built BiblioBud image from the outside,
// as a self-hoster would use it. It needs docker, so without SMOKE_IMAGE
// it is skipped:
//
//	docker build --build-arg VERSION=dev -t bibliobud:dev .
//	SMOKE_IMAGE=bibliobud:dev go test -count=1 -v ./test/container
//
// Settings, all environment variables:
//
//   - SMOKE_IMAGE: the image to test.
//   - SMOKE_VERSION: the version the image must report, the VERSION it was
//     built with. Any version passes without it.
//   - SMOKE_LIVE=1: also look a book up on the real Open Library.
//   - SMOKE_REPORT: a directory (absolute path) for report.md and the
//     container logs.
//   - SMOKE_URL: test a server that is already running, with an empty
//     database, instead of an image. Only the HTTP steps run.
package container

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	username  = "smoke"
	password  = "smoke-test-password"
	handAdded = "Smoke Test Book"

	// liveISBN is a long-lived Open Library record.
	liveISBN = "9780141439518"
)

// TestImage takes one image through a self-hoster's first days: start it,
// fill a library, then replace the container and find everything there.
func TestImage(t *testing.T) {
	image := os.Getenv("SMOKE_IMAGE")
	if image == "" {
		t.Skip("set SMOKE_IMAGE to a built image to run the container smoke test")
	}
	r := newReport(t)
	r.fact("Image", image)
	r.fact("Image ID", docker(t, "image", "inspect", "-f", "{{.Id}}", image))
	version := docker(t, "run", "--rm", image, "--version")
	r.fact("Version", version)
	r.fact("Docker engine", docker(t, "version", "-f", "{{.Server.Version}} {{.Server.Os}}/{{.Server.Arch}}"))

	requireVersion(t, version, os.Getenv("SMOKE_VERSION"))

	app := newContainer(t, image, r.dir)
	r.step("image runs as non-root with a /data volume", func(t *testing.T) { requireImageConfig(t, image) })
	r.step("start on a new volume", app.start)

	c := newClient(app.url)
	before := fillLibrary(r, c)

	r.step("process runs as non-root", app.requireNonRoot)
	r.step("stop cleanly", app.stop)
	r.step("start a new container on the same volume", app.start)
	c.base = app.url // a new port; the session stays
	r.step("session and library survived", func(t *testing.T) { requireSameLibrary(t, before, c.export(t)) })
	r.step("log in with the password again", c.logIn)
	if os.Getenv("SMOKE_LIVE") == "1" {
		r.step("add a book by ISBN from Open Library", func(t *testing.T) { addByISBN(t, c) })
	}

	var backup string
	var saved export
	r.step("back up the running server", func(t *testing.T) { backup, saved = app.backup(t), c.export(t) })
	r.step("stop cleanly again", app.stop)
	restored := newContainer(t, image, "")
	r.step("restore the backup on a new volume", func(t *testing.T) { restored.restore(t, backup) })
	r.step("start on the restored volume", restored.start)
	c.base = restored.url
	r.step("session and library are in the backup", func(t *testing.T) { requireSameLibrary(t, saved, c.export(t)) })
	r.step("log in on the restored server", c.logIn)
	r.step("stop the restored server cleanly", restored.stop)
}

// TestServer runs the HTTP steps against a server that is already up.
func TestServer(t *testing.T) {
	url := os.Getenv("SMOKE_URL")
	if url == "" || os.Getenv("SMOKE_IMAGE") != "" {
		t.Skip("set SMOKE_URL, and not SMOKE_IMAGE, to test a running server with an empty database")
	}
	r := newReport(t)
	r.fact("Server", url)
	fillLibrary(r, newClient(url))
}

// fillLibrary creates the first account and its library, checking that a
// repeated import changes nothing. It returns the final export.
func fillLibrary(r *report, c *client) export {
	var first export
	r.step("sign up the first account", c.signUp)
	r.step("log in", c.logIn)
	r.step("add a book by hand", func(t *testing.T) { c.addToLibrary(t, c.createBook(t, handAdded)) })
	r.step("import the Goodreads fixture", func(t *testing.T) {
		// The fixture has 6 books and 2 bad values, which are reported.
		requireCounts(t, c.importGoodreads(t), importCounts{Created: 6, ErrorCount: 2})
	})
	r.step("export holds every book", func(t *testing.T) {
		first = c.export(t)
		requireTitles(t, first, 7, handAdded, "The Gate of Stars")
	})
	r.step("importing again only updates", func(t *testing.T) {
		requireCounts(t, c.importGoodreads(t), importCounts{Updated: 6, ErrorCount: 2})
		requireSameLibrary(t, first, c.export(t))
	})
	return first
}

// requireVersion checks the output of --version, "bibliobud <version> (…)".
// An empty want accepts any version.
func requireVersion(t *testing.T, output, want string) {
	t.Helper()
	name, rest, _ := strings.Cut(output, " ")
	version, _, _ := strings.Cut(rest, " ")
	if name != "bibliobud" || version == "" {
		t.Fatalf("--version printed %q, want bibliobud and a version", output)
	}
	if want != "" && version != want {
		t.Fatalf("image is version %q, want %q", version, want)
	}
}

func addByISBN(t *testing.T, c *client) {
	b := c.lookUp(t, liveISBN)
	if b.Source != "openlibrary" {
		t.Errorf("book source = %q, want openlibrary", b.Source)
	}
	c.addToLibrary(t, b)
	requireTitles(t, c.export(t), 8, b.Title)
}

func requireCounts(t *testing.T, got, want importCounts) {
	t.Helper()
	if got != want {
		t.Fatalf("import = %+v, want %+v", got, want)
	}
}

// requireTitles checks that ex has n entries, including the given titles.
func requireTitles(t *testing.T, ex export, n int, titles ...string) {
	t.Helper()
	if len(ex.titles) != n {
		t.Errorf("export has %d entries, want %d: %q", len(ex.titles), n, ex.titles)
	}
	for _, want := range titles {
		if !slices.Contains(ex.titles, want) {
			t.Errorf("export lacks %q: %q", want, ex.titles)
		}
	}
}

func requireSameLibrary(t *testing.T, want, got export) {
	t.Helper()
	if !reflect.DeepEqual(got.content, want.content) {
		t.Fatalf("export changed:\n got %v\nwant %v", got.content, want.content)
	}
}
