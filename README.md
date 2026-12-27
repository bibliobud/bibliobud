# BiblioBud

A self-hostable book tracking app. Scan barcodes, organize your library, import from GoodReads. Built with Go, HTMX, and SQLite.

**Status: early release.** Scanning, library, shelves, tags, import and export work; expect rough edges. The [latest release](https://github.com/bibliobud/bibliobud/releases/latest) lists what's new.

## What is this?

BiblioBud is an open source alternative to GoodReads that you can host yourself or use at [bibliobud.com](https://bibliobud.com) (coming soon).

- **Scan a barcode** — open the app in a bookstore, scan the ISBN, instantly see the book and add it to your library
- **Organize with shelves and tags** — create as many shelves as you want, tag books however you like, and put the same book on multiple shelves
- **Import from GoodReads** — upload your GoodReads CSV export and your entire library transfers over, shelves and all
- **Book clubs and social features** — reviews, public lists, follow other readers, and start book clubs (coming later)
- **Self-host for free** — run the same code we run, with every feature enabled, on your own server

## Tech stack

Go standard library (`net/http`, `html/template`, `database/sql`, `embed`) · [HTMX](https://htmx.org/) · plain CSS · SQLite ([modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite), pure Go)

One module, one binary, no Node or asset build step.

## Quick start

### Docker

```sh
docker run -d --name bibliobud --restart unless-stopped \
  -p 8080:8080 -v bibliobud-data:/data ghcr.io/bibliobud/bibliobud:latest
```

Open <http://localhost:8080> and sign up: the first account can always sign up, and it owns the server. Later signups are closed, but the owner can [add users](docs/self-hosting.md#users). The database lives on the `bibliobud-data` volume. The [self-hosting guide](docs/self-hosting.md) covers [choosing a version](docs/self-hosting.md#choose-a-version), HTTPS, backups and [upgrades](docs/self-hosting.md#upgrades).

### From source

Requires Go 1.27 or newer. `go.mod` pins the `go1.27.4` toolchain, so an older `go` command downloads it automatically. A fresh clone is the newest, unreleased code; for a release, run `git switch --detach vX.Y.Z` first.

```sh
go run ./cmd/bibliobud            # serves on :8080; database in ./data/bibliobud.db
go build -ldflags "-X main.version=$(git describe --tags --always)" -o bibliobud ./cmd/bibliobud
go test ./...
```

Every setting is a flag or a `BIBLIOBUD_*` environment variable, and a flag wins over its variable. `bibliobud --help` lists them all:

```sh
./bibliobud --addr 127.0.0.1:8765 --signup open
BIBLIOBUD_DB=/srv/bibliobud/b.db ./bibliobud
./bibliobud --addr :8443 --tls-cert cert.pem --tls-key key.pem   # HTTPS without a proxy
```

On a network, use HTTPS: either a TLS reverse proxy (set `--trusted-proxies` if it isn't on the same host) or the built-in `--tls-cert`/`--tls-key`. Over plain HTTP, passwords cross the network unencrypted. See [`docs/self-hosting.md`](docs/self-hosting.md) for proxies, compose, backups and upgrades.

## How the code fits together

One request, `GET /library`, from route to database:

1. **Startup.** [`cmd/bibliobud/main.go`](cmd/bibliobud/main.go) opens the database, builds the services (`auth`, `books`, `library`, `importer`) and wraps the router in middleware. `withMiddleware` in [`middleware.go`](cmd/bibliobud/middleware.go) lists it in order.
2. **Route.** `routes()` in [`internal/web/web.go`](internal/web/web.go) maps the path to a handler, `libraryPage`. `Register` puts the session check from `internal/auth` in front of it.
3. **Handler.** `libraryPage` in [`internal/web/library.go`](internal/web/library.go) parses the filters and calls `library.Service.List`. It holds no rules and no SQL.
4. **Service and SQL.** `List` in [`internal/library/entries.go`](internal/library/entries.go) checks the options, then builds and runs the `SELECT` on `user_books` joined to `books`. The tables are in [`internal/db/migrations`](internal/db/migrations).
5. **Response.** `render` in [`internal/web/render.go`](internal/web/render.go) fills in [`templates/pages/library.html`](internal/web/templates/pages/library.html).

The JSON API works the same way: `internal/api` has its own routes and handlers, and calls the same services.

Every package, its job and what it imports: [`docs/design.md` › Layout](docs/design.md#layout).

## Documentation

- [`docs/self-hosting.md`](docs/self-hosting.md): Docker, compose, HTTPS and reverse proxies, backups, upgrades.
- [`docs/design.md`](docs/design.md): goals, data model, API routes, configuration and milestones.
- [`CONTRIBUTING.md`](CONTRIBUTING.md): development setup (including Windows) and checks before a PR.
- [`docs/releasing.md`](docs/releasing.md): making a release, and who can do what.
- [`docs/planning/decisions.md`](docs/planning/decisions.md): what was decided, and when.
- [Milestones](https://github.com/bibliobud/bibliobud/milestones): what is being worked on, and what comes next.

## License

[AGPL-3.0](LICENSE)

Software that communicates with BiblioBud via its REST API (browser extensions, mobile apps, plugins) is not considered a derivative work and may use any license.
