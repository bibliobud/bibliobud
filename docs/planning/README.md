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
| [next.md](next.md) | Living | Phases 3 (redesign) and 4 (deployment): goals, order and reasons, open questions. The tasks are GitHub issues. |

## Tasks are GitHub issues

Maintainer, 2026-12-26. [Every task is an issue](https://github.com/bibliobud/bibliobud/issues), grouped by
[milestone](https://github.com/bibliobud/bibliobud/milestones): the active phase, each planned phase, and *Later*.
These docs don't repeat task lists or status. They hold what an issue can't:
decisions, order and the reasons.

- **One ID:** the issue number. No other task or finding codes.
- **Title:** plain words that make sense without context, such as "Simplify
  shelves and tags".
- **Body:** scope, dependencies ("Waits for #42"), trade-offs, and **Done
  when**. State the severity of a bug or risk: high, medium or low.
- **Milestone:** whoever finds a problem or has an idea, a reviewer, another
  session or the maintainer, files it in the planned phase whose goal it fits. If
  no phase fits, it goes in *Later*, the milestone for triage: a planning session
  sorts it (maintainer, 2026-12-27).
  - **Never in the active milestone,** however severe, so that it doesn't keep
    growing. Only the maintainer moves an issue there, or says to.
  - **Urgent** (data loss, security, a release blocker): also tell the maintainer
    right away.

  Keep this table current when phases are planned, start or close:

  | Milestone | New issues about |
  |---|---|
  | Phase 2, active | None |
  | Phase 3, redesign | How pages look, read and behave: layout, wording, messages, forms, accessibility |
  | Phase 4, deployment | Running it for real: hosting, backups, updates, monitoring, security of a public server, scanning on phones |
  | Later | Everything else, such as new features and gaps in tests |

- **Labels:** the kind of work, plus `needs-maintainer` when the maintainer has
  to decide or do something.
- **Closing:** the PR body says `Closes #N`, so merging it closes the issue.
  Work that won't be done is closed with the reason.

Older docs, commits and PRs use codes from before this (T for tasks; R, F, M,
N, H and C for review findings). They are history; don't add more.

## Lifecycle

1. **Collect.** New work becomes an issue as it comes up, in the milestone the
   table above gives: review findings, deferred items, ideas, maintainer
   requests. Don't leave it in session notes.
2. **Review.** When a phase closes, the maintainer and agents review the open
   issues, *Later* above all: close, order and move them between milestones, and answer the open
   questions in `next.md`.
3. **Promote.** Move the next phase from `next.md` to its own
   `phase-N-<name>.md` (e.g. `phase-2-hardening.md`) and set its status to
   Active. Later phases stay in `next.md`.
4. **Update** the tables of documents and milestones above.

The active phase doc is the plan of record for current work.

## Conventions

- One file per phase or major initiative. Status is one of: Living
  (`next.md` only), Draft, Active, Closing, Done.
- Write terse technical prose: decisions, specs, constraints, checks.
- Record decisions with their date and who made them ("maintainer, 2026-12-10").
