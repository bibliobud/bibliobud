# Planning

This directory is the shared ground truth for project planning: phases, task
order, decisions, open questions. Agents and contributors read it before starting
work and update it when work lands.

`docs/design.md` describes the product and its technical decisions.
`docs/planning/` describes how the work gets done and what comes next.

## Not gospel

Everything here is a record of current intent. Any agent or contributor may
disagree with it. To do so:

- State the disagreement and the trade-off, briefly.
- Propose the change; the maintainer decides.
- Once decided, update the doc in the same change as the code.

Don't silently deviate from a plan, and don't silently follow one you think is
wrong. See [`CLAUDE.md`](../../CLAUDE.md).

## Documents

| File | Status | Contents |
|---|---|---|
| [phase-1-bootstrap.md](phase-1-bootstrap.md) | Done | Phase 1: skeleton to self-hostable v1. Outcomes, decisions, process, lessons. |
| [phase-2-hardening.md](phase-2-hardening.md) | Active | Phase 2: readability, hardening and operations. Order, reasons, decisions. |
| [workflow.md](workflow.md) | Living | How the work runs: overview, sub-sessions, reviewer, standing rules, resuming on another computer. |
| [next.md](next.md) | Living | Next phase: goals, order and reasons, open questions. The tasks are GitHub issues. |

## Tasks are GitHub issues

Maintainer, 2026-12-26. [Every task is an issue](https://github.com/bibliobud/bibliobud/issues), grouped by
[milestone](https://github.com/bibliobud/bibliobud/milestones): the next release, the next phase, and *Later*.
These docs don't repeat task lists or status. They hold what an issue can't:
decisions, order and the reasons.

- **One ID:** the issue number. No other task or finding codes.
- **Title:** plain words that make sense without context, such as "Simplify
  shelves and tags".
- **Body:** scope, dependencies ("Waits for #42"), trade-offs, and **Done
  when**. State the severity of a bug or risk: high, medium or low.
- **Milestone:** every new issue starts in *Later*, however severe, so the
  active milestone doesn't keep growing. Only the maintainer moves one into the
  active milestone, or says to. Whoever finds something urgent (data loss,
  security, a release blocker) tells them right away (maintainer, 2026-12-26).
- **Labels:** the kind of work, plus `needs-maintainer` when the maintainer has
  to decide or do something.
- **Closing:** the PR body says `Closes #N`, so merging it closes the issue.
  Work that won't be done is closed with the reason.

Older docs, commits and PRs use codes from before this (T for tasks; R, F, M,
N, H and C for review findings). They are history; don't add more.

## Lifecycle

1. **Collect.** New work becomes an issue in *Later* as it comes up: review
   findings, deferred items, ideas, maintainer requests. Don't leave it in
   session notes.
2. **Review.** When a phase closes, the maintainer and agents review the open
   issues: close, order and move them between milestones, and answer the open
   questions in `next.md`.
3. **Promote.** Rename `next.md` to `phase-N-<name>.md` (e.g.
   `phase-2-hardening.md`) and set its status to Active. Phase 1 is
   `phase-1-bootstrap.md`.
4. **Reset.** Start a fresh `next.md` and update the table above.

The active phase doc is the plan of record for current work.

## Conventions

- One file per phase or major initiative. Status is one of: Living
  (`next.md` only), Draft, Active, Closing, Done.
- Write terse technical prose: decisions, specs, constraints, checks.
- Record decisions with their date and who made them ("maintainer, 2026-12-10").
