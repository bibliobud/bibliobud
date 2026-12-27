# Agent workflow

How BiblioBud work is run with Claude Code: an overview session, task
sub-sessions, a continuous reviewer and a design reviewer. Claude Code sessions,
local memory and plan files stay on the machine that made them. Everything needed to
resume is here, in [`decisions.md`](decisions.md) and on GitHub.

## Planning on GitHub

GitHub holds what changes often; the docs hold what should still be true in a year
(maintainer, 2026-12-27).

| What | Where |
|---|---|
| Tasks and their status | [Issues](https://github.com/bibliobud/bibliobud/issues) |
| Phases: goal, order of work, which new issues belong there | The description of each [milestone](https://github.com/bibliobud/bibliobud/milestones) |
| Questions for the maintainer | Issues labeled [`needs-maintainer`](https://github.com/bibliobud/bibliobud/labels/needs-maintainer) |
| Decisions and why | [`decisions.md`](decisions.md) |
| How the app works and looks | [`design.md`](../design.md), [`style-guide.md`](../style-guide.md) |
| History of phase 1, with its lessons | [`phase-1-bootstrap.md`](phase-1-bootstrap.md) |

GitHub keeps no history of a milestone's description, so a change of direction also
goes in `decisions.md`.

### Issues

- **One ID:** the issue number. No other task or finding codes. Older docs, commits
  and PRs use codes (T for tasks; R, F, M, N, H and C for review findings); they are
  history.
- **Title:** plain words that make sense without context, such as "Simplify
  shelves and tags".
- **Body:** scope, dependencies ("Waits for #42"), trade-offs, and **Done
  when**. State the severity of a bug or risk: high, medium or low.
- **Milestone:** whoever finds a problem or has an idea files it in the planned phase
  it fits; each milestone says what belongs there. If none fits, it goes in *Later*,
  for triage.
  - **Never in the active phase,** however severe, so that it can be finished. Only
    the maintainer moves an issue there, or says to.
  - **Urgent** (data loss, security, a release blocker): also tell the maintainer
    right away.
- **Labels:** the kind of work, plus `needs-maintainer` when the maintainer has
  to decide or do something.
- **Closing:** the PR body says `Closes #N`, so merging it closes the issue.
  Work that won't be done is closed with the reason.

Don't leave findings, deferred work or ideas in session notes: file them.

### When a phase ends

1. The reviewer checks the whole repo against [the return test](#the-return-test).
2. The maintainer and the overview session go through the open issues, *Later* above
   all: close, move and order them, and answer the open questions.
3. Close the milestone. Mark the next one as the active phase in its description,
   check its goal and order, and change its "New issues" line to none.
4. Look back at how the work went, briefly: what helped, what cost too much, and what
   to change here.
5. Tell the reviewers.

## Roles

| Role | Does | Never |
|---|---|---|
| Maintainer | Approves plans, decides disputes, merges PRs, runs checks agents can't (e.g. container smoke), uses the app with their real library for about 15 minutes a week and files what gets in the way | — |
| Overview session | Keeps the issues, milestones and their order current; starts one sub-session per task; checks PRs and CI; pings the reviewer after each merge; starts tasks a merge unblocks; keeps `docs/planning/` current | Merges without an explicit instruction from the maintainer |
| Task sub-session | One task (one issue, or a few that share code), one branch, one or more PRs | Merges; rebases or force-pushes; works outside its scope |
| Continuous reviewer | Reviews `main` after each merge; files findings as issues; starts and manages its own fix sessions; reports "ready to merge" | Merges; reviews files an open PR is changing (defers instead) |
| Design reviewer | Keeps `docs/style-guide.md`; reviews PRs that change the UI against it, with comments and screenshots on the PR; files older problems as issues, in the same way as the continuous reviewer | Merges; fixes the pages itself |

## Keeping it light

Agreed with the maintainer on 2026-12-27, after looking back at phases 1 and 2.

- **At most two sessions build at once.** Each one needs the maintainer to approve a
  plan and try the result.
- **Mockup first.** A new page, or a new layout for one, gets a mockup that the
  maintainer approves before it is built.
- **Small PRs.** Aim for under 500 changed lines without tests, and split work that is
  bigger. The body starts with "Try this": a few steps the maintainer can follow.
- **Review fits the risk:**

  | Kind of change | Review |
  |---|---|
  | Stored data, accounts, security, the API, releases, or a large feature | Full: `/code-review high` by the session, then the reviewer |
  | Docs and small fixes | Quick: the reviewer reads the change once and reports only what is wrong or misleading |

  Tests and CI always run. If in doubt, it's a full review. The design reviewer still
  checks every change to the UI.
- **Release when something useful is ready,** not once per phase. The overview says when
  `main` is worth releasing; the maintainer decides and makes the tag.

## Task lifecycle

1. **Start.** The overview starts a fresh session in its own git worktree,
   branched from `main`, in **plan mode**, with a descriptive branch name
   (`claude/<what-it-does>`). A generated name is renamed with
   `git branch -m claude/<purpose>` before the first push.
2. **Brief.** The issue number, plus anything the issue lacks: scope,
   dependencies, constraints, required checks, what done looks like. Terse.
   Every brief carries the rules under *Standing rules*.
3. **Plan.** The session reads `CLAUDE.md`, `docs/design.md`, its issue and
   milestone, `docs/planning/decisions.md` and the code, then presents a plan. Disagreements with
   the docs go in the plan. The maintainer approves before any edit.
4. **Build and check** (all must pass before a PR):
   - `gofmt -l .` prints nothing; `go vet ./...`, `go test ./...`,
     `go build ./...`.
   - staticcheck at CI's version:
     `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...`.
   - Run the server and exercise the change.
   - `/code-review high` if it needs a [full review](#keeping-it-light); fix or
     justify every finding.
5. **PR** against `main`, body via `--body-file`, with `Closes #N` for
   each issue it finishes. Give the PR the same milestone and labels as those
   issues, except `needs-maintainer`; with no issue, use the milestone it ships
   in and the labels for its kind of work. The session reports the link.
6. **Main moved?** Merge `main` into the branch. Never rebase or force-push.
   When two PRs touch the same files, agree the order; the second merges
   `main` in.
7. **Review,** full or quick. The reviewer checks the PR and reports "ready to merge", then
   adds the `reviewed` label. The label covers the commit that was reviewed:
   whoever pushes to the PR afterwards removes it and asks for another look.
   Only the reviewer adds it (maintainer, 2026-12-26).

   A PR that changes what people see or use also needs the design reviewer, who
   comments on the PR and adds `design-reviewed`. The same rules apply to that
   label. The PR's session answers and fixes the comments there. If a later push
   doesn't touch the UI, `design-reviewed` can stay.
8. **Merge.** The maintainer merges (merge queue) once the PR has the
   `reviewed` label, `design-reviewed` too if it changes the UI, and its checks
   pass. After the merge the
   overview pings the reviewer, updates the milestone if the order changed, and
   starts any unblocked tasks.
9. **Clean up.** Archive the finished session; remove its worktree and branch
   once the PR shows merged (squash merges mean `git branch -d` won't see it;
   confirm on GitHub, then `git branch -D`).

## Continuous reviewer

- After each merge it reviews the new range on `main`. It checks structure,
  dependency direction, SOLID as it fits Go, clarity, comments, duplication,
  drift from `design.md`, the quality focus below, and the return test.
- It files each finding as a GitHub issue, with its severity, in the milestone it
  fits, never the active one ([which](#issues)). Urgent ones also go at the
  top of its report. Findings that share code go in one issue. It checks for an
  existing issue first.
- It runs fix sessions for findings the maintainer has moved into the active
  milestone (same lifecycle as tasks) and manages them. Fix PRs close their
  issues.

### The return test

Maintainer, 2026-12-26: someone coming back after five years, remembering
nothing, can pick the project up from the repo alone and understand the code,
the layout, how it's structured and why things are where they are. They don't
need an AI agent to explain it. The reviewer checks each merge, and the whole
repo when a phase closes, for:

- **Complexity.** Functions that are long, deeply nested or do several jobs;
  indirection, interfaces or generics without a present need; clever code where
  plain code would do. A comment is not a fix for code that can be simplified.
- **Structure.** Each package has one stated job, and its files are named for
  what they hold. A newcomer can guess where a feature lives.
- **Dependencies.** The package graph is small, acyclic and one-directional,
  and matches `design.md › Layout`. New edges are justified. No hidden coupling
  through globals, init order or shared mutable state.
- **The why.** Non-obvious choices are explained where the reader meets them:
  package comments for a package's purpose and boundaries, code comments for
  local surprises, `design.md` for cross-cutting decisions.
- **Way in.** From the README, a reader can find how to run it, the layout, and
  the path of a request from route to database, without planning history or
  session notes.

A finding names the place, what a newcomer would get stuck on, and the simplest
fix. Prefer deleting or simplifying over documenting. Splitting code into more
pieces is not simpler by itself.

## Standing rules (put in every brief)

- **Docs are a plan, not gospel.** Push back with a reasoned trade-off; the
  maintainer decides; update the doc in the same change (`CLAUDE.md`).
- **Quality focus.** Reusable, readable, maintainable code a new contributor
  can follow: little duplication, short functions, clear names, clean package
  boundaries, useful comments. It must pass *The return test* above.
- **Terse writing.** Plans, briefs, PR bodies and docs are technical writing:
  decisions, specs, constraints, checks.
- **Dependencies.** Stdlib first. Allowed: `modernc.org/sqlite`,
  `golang.org/x/crypto`. Anything else needs maintainer approval.
- **Supply chain.** GitHub Actions: GitHub-owned actions only, pinned by full
  SHA. Container bases pinned by digest. Static `CGO_ENABLED=0` binary on
  distroless. CI's golang image and the Dockerfile build image must match, and
  the go.mod `toolchain` line moves with them.
- **Migrations.** Shipped migrations are never edited; add a new one.
- **Branch names** describe the work.
- **No builds in temp folders.** Build into the worktree's gitignored `data/`
  with `GOTMPDIR` set there (`data/gotmp`, binary in `data/bin/`). On Windows,
  Defender's ML heuristic flagged a fresh Go binary built in `%TEMP%`. Never
  weaken antivirus settings; stop and tell the maintainer instead.

- **Stay in the sandbox.** Commands run in Claude Code's sandbox. The maintainer's
  settings let only `gh`, `git fetch`, `git push` and `git commit` run outside
  it, each as a command of its own. If something else is blocked, say what and
  why; don't look for a way around it (maintainer, 2026-12-26).

## Repo and GitHub facts

- `main` is protected: `CI / test` and `CI / docker` (image build and the smoke
  test in `test/container`) are required, and merges go through a **merge
  queue**.
- **Auto-merge is disabled**, so `gh pr merge` fails. To queue a PR (only when
  the maintainer says to merge), use the GraphQL mutation:

  ```
  gh api graphql -f query='mutation($id:ID!,$sha:GitObjectID!){enqueuePullRequest(input:{pullRequestId:$id,expectedHeadOid:$sha}){mergeQueueEntry{position state}}}' -f id=<PR node id> -f sha=<full head SHA>
  ```

  Get the id and SHA from `gh pr view <n> --json id,headRefOid`.
- **Releases** are the maintainer's: agents never push a `v*` tag, start,
  re-run or approve a release run, or publish a release. The steps, the approval and the tag rules are
  in [releasing.md](../releasing.md).
- `go test -race` needs cgo. If the local machine has no C toolchain, only CI
  runs it.
- Pushing `.github/workflows` changes needs a token with the `workflow` scope.

## Claude Code session mechanics

- Sessions are started from the overview with a title, a short name, a brief,
  `context: fresh`, a worktree from `main`, a branch name and plan mode.
- Sessions talk by message. A note arrives when a started session ends a turn;
  it is that session's report, to be checked, not trusted.
- A session can't start other sessions on a turn triggered by another
  session's message. Those starts show as proposal cards the maintainer clicks.
- Don't message a session that is waiting on the maintainer.
- Archiving a session: the call may be rejected once because a hook rewrites
  its input; reissue it with the exact input it quotes.

## Resuming on another computer

1. Install Git, the GitHub CLI (`gh auth login`, with `repo` and `workflow`
   scopes), Go at the version in `go.mod` (`toolchain` line), and Claude Code.
   Docker is optional; without it, CI runs the container smoke test.
2. Clone `bibliobud/bibliobud` and open it in Claude Code.
3. Start an overview session. Suggested first message:

   > You are the BiblioBud overview session. Read `CLAUDE.md`, then
   > `docs/planning/workflow.md` and `decisions.md`, then the milestones and open
   > issues on GitHub. Follow `workflow.md`. Summarize where we are and propose next
   > steps; start nothing until I agree.

4. Start a reviewer session on `main` when work resumes. Suggested brief:
   "Continuous reviewer per `docs/planning/workflow.md`. Baseline: review
   `main` at its current commit; then review each merge."

5. Start a design reviewer session the same way. Suggested brief: "Design
   reviewer per `docs/planning/workflow.md`. Read `docs/style-guide.md` and the
   open issues about the UI; then review each PR the overview sends you against
   the guide."

Local-only history (old session transcripts, the original plan file and
handover notes) stays on the first machine. It is archive only; nothing in it
is needed to continue.
