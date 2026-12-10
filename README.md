# BiblioBud

A self-hostable book tracking app. Scan barcodes, organize your library, import from GoodReads. Built with Go, HTMX, and SQLite.

**Status: Early development.** Core features are being built. 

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

## Running locally

Requires Go 1.27 or newer. `go.mod` pins the `go1.27.4` toolchain, so an older `go` command downloads it automatically.

```sh
go run ./cmd/bibliobud   # serves on :8080, JSON API under /api/v1
go test ./...
```

Every setting is a flag or a `BIBLIOBUD_*` environment variable; a flag wins over its variable:

```sh
go run ./cmd/bibliobud --help                      # every setting, its variable and default
go run ./cmd/bibliobud --addr 127.0.0.1:8765 --signup open
BIBLIOBUD_DB=/srv/bibliobud/b.db go run ./cmd/bibliobud
go run ./cmd/bibliobud --version
go run ./cmd/bibliobud --addr :8443 --tls-cert cert.pem --tls-key key.pem   # HTTPS without a proxy
```

On a network, use HTTPS: built-in (`--tls-cert`/`--tls-key`) or a TLS reverse proxy. Over plain HTTP, passwords cross the network unencrypted.

Behind a reverse proxy, BiblioBud believes `X-Forwarded-For` and `X-Forwarded-Proto` only from `--trusted-proxies` (default: loopback). A proxy on the same host needs nothing; list one elsewhere, or every client shares its login rate limit:

```sh
go run ./cmd/bibliobud --addr 127.0.0.1:8080                          # Caddy or nginx on this host
go run ./cmd/bibliobud --addr :8080 --trusted-proxies 10.0.0.5        # proxy at 10.0.0.5
BIBLIOBUD_TRUSTED_PROXIES=172.18.0.10 go run ./cmd/bibliobud          # proxy container on a Docker network
```

List only the proxies themselves, not a range that also holds clients: a trusted client can forge its address. IPv4 proxies need IPv4 entries; `::/0` doesn't cover them.

Caddy (`reverse_proxy 127.0.0.1:8080`) sets both headers. nginx must set them, or clients' own headers pass through and are believed:

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

See [`docs/design.md`](docs/design.md#configuration).

## Documentation

- [`docs/design.md`](docs/design.md) — goals, data model, API routes, and milestones.

## License

[AGPL-3.0](LICENSE)

Software that communicates with BiblioBud via its REST API (browser extensions, mobile apps, plugins) is not considered a derivative work and may use any license.