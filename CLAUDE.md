# Working on BiblioBud

These notes are for any agent or contributor working in this repo.

## The design doc is a plan, not gospel

`docs/design.md` records the current decisions. It is not a contract to follow no matter what.

- **Push back when you have an argument.** If a requirement looks wrong, under-specified, or worse than an alternative, say so. Explain the trade-off, propose the change, and let the maintainer decide. They are the final arbiter.
- **Don't silently deviate, and don't silently comply.** If you think something in the doc is wrong, raise it before or while you build. Don't quietly build something different, and don't quietly build what you think is a mistake.
- **In plan mode, put disagreements in the plan** (or ask), so they're decided before code is written.
- **Once a change is agreed, update `docs/design.md` in the same change**, so the doc stays true.

## Before opening a PR

- `gofmt -l .` prints nothing, and `go vet ./...`, `go test ./...` and `go build ./...` pass. Once CI exists, run its checks locally too.
- Run the server and exercise what you changed.
- PRs target `main`. Agents never merge; the maintainer does.
