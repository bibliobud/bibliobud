# Planning

This directory is the shared ground truth for project planning: phases, task
graphs, decisions, open items. Agents and contributors read it before starting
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
| [bootstrap.md](bootstrap.md) | Active | Phase 1: skeleton to self-hostable v1. Current status, remaining work, outcomes, process, lessons. |
| [workflow.md](workflow.md) | Living | How the work runs: overview, sub-sessions, reviewer, standing rules, resuming on another computer. |
| [next.md](next.md) | Living | Backlog for the next phase: candidates, open questions, proposed order. |

## Lifecycle

This directory is living. It holds one `next.md` plus one document per phase.

1. **Collect.** New work for a later pass goes into `next.md` as it comes up:
   review findings, deferred items, ideas, maintainer requests. Don't put it
   in the active phase doc, and don't leave it in session notes.
2. **Review.** When a phase closes, the maintainer and agents review `next.md`.
   Prune it, answer its open questions, order it, and size it.
3. **Promote.** Rename the reviewed `next.md` to `phase-N-<name>.md`
   (e.g. `phase-2-hardening.md`) and set its status to Active. Phase 1 is
   `bootstrap.md`.
4. **Reset.** Start a fresh `next.md` that carries the new phase's leftovers
   forward, and update the table above.

The active phase doc is the plan of record for current work. `next.md` is
never a plan of record, only a queue.

## Conventions

- One file per phase or major initiative. Status is one of: Living
  (`next.md` only), Draft, Active, Closing, Done.
- Write terse technical prose: decisions, specs, constraints, checks.
- Each task names its scope, its dependencies and what done looks like.
- Record decisions with their date and who made them ("maintainer, 2026-12-10").
- Open items carry a severity (high, medium, low) and an owner, or "unowned".
- When a phase closes, move its open items to the next phase doc rather than
  leaving them behind.
