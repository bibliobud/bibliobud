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

## Documentation

- [`docs/design.md`](docs/design.md) — goals, data model, API routes, and milestones.

## License

[AGPL-3.0](LICENSE)

Software that communicates with BiblioBud via its REST API (browser extensions, mobile apps, plugins) is not considered a derivative work and may use any license.