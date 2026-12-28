# Working on BiblioBud

These notes are for any agent or contributor working in this repo.

## Start in `docs/`

`docs/` is the landing page for project and cross-agent work:

- `docs/design.md`: what BiblioBud is and its technical decisions.
- `docs/planning/workflow.md`: how the work runs, and how to file an issue.
- `docs/planning/decisions.md`: what was decided and when. Add to it when a decision is made.

What to work on is on GitHub: [milestones](https://github.com/bibliobud/bibliobud/milestones) are the phases, with their goal and order, and [issues](https://github.com/bibliobud/bibliobud/issues) are the tasks. `gh issue list --milestone "Phase 2"` lists a phase's tasks.

## Docs are a plan, not gospel

`docs/design.md`, `docs/planning/` and the milestones record current decisions. They are not contracts to follow no matter what.

- **Push back when you have an argument.** If a requirement looks wrong, under-specified, or worse than an alternative, say so. Explain the trade-off, propose the change, and let the maintainer decide. They are the final arbiter.
- **Don't silently deviate, and don't silently comply.** If you think something in the doc is wrong, raise it before or while you build. Don't quietly build something different, and don't quietly build what you think is a mistake.
- **In plan mode, put disagreements in the plan** (or ask), so they're decided before code is written.
- **Once a change is agreed, update the doc in the same change**, so it stays true.
- **Disagreement must be reasoned and well intentioned:** state the trade-off, not just a preference.

## Before opening a PR

- `gofmt -l .` prints nothing, and `go vet ./...`, `go test ./...` and `go build ./...` pass. Once CI exists, run its checks locally too.
- Run the server and exercise what you changed.
- PRs target `main`. Agents never merge; the maintainer does.
