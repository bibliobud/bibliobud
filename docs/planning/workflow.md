# Agent workflow

How BiblioBud work is run with Claude Code: an overview session, task
sub-sessions, and a continuous reviewer. This file is the portable copy of that
process. Claude Code sessions, local memory and plan files stay on the machine
that made them; everything needed to resume is here and in the other
`docs/planning/` files.

## Roles

| Role | Does | Never |
|---|---|---|
| Maintainer | Approves plans, decides disputes, merges PRs, runs checks agents can't (e.g. container smoke) | — |
| Overview session | Holds the task graph; starts one sub-session per task; checks PRs and CI; pings the reviewer after each merge; starts tasks a merge unblocks; keeps `docs/planning/` current | Merges without an explicit instruction from the maintainer |
| Task sub-session | One task, one branch, one or more PRs | Merges; rebases or force-pushes; works outside its scope |
| Continuous reviewer | Reviews `main` after each merge; files findings; starts and manages its own fix sessions; reports "ready to merge" | Merges; reviews files an open PR is changing (defers instead) |

## Task lifecycle

1. **Start.** The overview starts a fresh session in its own git worktree,
   branched from `main`, in **plan mode**, with a descriptive branch name
   (`claude/<what-it-does>`). A generated name is renamed with
   `git branch -m claude/<purpose>` before the first push.
2. **Brief.** Scope, dependencies, constraints, required checks, what done
   looks like. Terse. Every brief carries the rules under *Standing rules*.
3. **Plan.** The session reads `CLAUDE.md`, `docs/design.md`, the relevant
   `docs/planning/` files and the code, then presents a plan. Disagreements with
   the docs go in the plan. The maintainer approves before any edit.
4. **Build and check** (all must pass before a PR):
   - `gofmt -l .` prints nothing; `go vet ./...`, `go test ./...`,
     `go build ./...`.
   - staticcheck at CI's version:
     `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...`.
   - Run the server and exercise the change.
   - `/code-review high`; fix or justify every finding.
5. **PR** against `main`, body via `--body-file`. The session reports the link.
6. **Main moved?** Merge `main` into the branch. Never rebase or force-push.
   When two PRs touch the same files, agree the order; the second merges
   `main` in.
7. **Review.** The reviewer checks the PR and reports "ready to merge".
8. **Merge.** The maintainer merges (merge queue). After the merge the
   overview pings the reviewer, updates `docs/planning/`, and starts any
   unblocked tasks.
9. **Clean up.** Archive the finished session; remove its worktree and branch
   once the PR shows merged (squash merges mean `git branch -d` won't see it;
   confirm on GitHub, then `git branch -D`).

## Continuous reviewer

- After each merge it reviews the new range on `main`. It checks structure,
  dependency direction, SOLID as it fits Go, clarity, comments, duplication,
  drift from `design.md`, and the quality focus below.
- Findings get IDs: letter + number (R, F, M, N, H series so far) and a
  severity. They go into `docs/planning/next.md`, or into the active phase's
  *Remaining work* if they block the phase.
- It runs fix sessions for its findings (same lifecycle as tasks) and manages
  them. Fix PRs mark their items done in `docs/planning/` in the same change.

## Standing rules (put in every brief)

- **Docs are a plan, not gospel.** Push back with a reasoned trade-off; the
  maintainer decides; update the doc in the same change (`CLAUDE.md`).
- **Quality focus.** Reusable, readable, maintainable code a new contributor
  can follow: little duplication, short functions, clear names, clean package
  boundaries, useful comments.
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

## Repo and GitHub facts

- `main` is protected: the `CI / test` check is required and merges go through
  a **merge queue**. CI also runs `CI / docker` (image build).
- **Auto-merge is disabled**, so `gh pr merge` fails. To queue a PR (only when
  the maintainer says to merge), use the GraphQL mutation:

  ```
  gh api graphql -f query='mutation($id:ID!,$sha:GitObjectID!){enqueuePullRequest(input:{pullRequestId:$id,expectedHeadOid:$sha}){mergeQueueEntry{position state}}}' -f id=<PR node id> -f sha=<full head SHA>
  ```

  Get the id and SHA from `gh pr view <n> --json id,headRefOid`.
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
   Docker is optional but needed for the milestone 5 smoke test.
2. Clone `bibliobud/bibliobud` and open it in Claude Code.
3. Start an overview session. Suggested first message:

   > You are the BiblioBud overview session. Read `CLAUDE.md`, then
   > `docs/planning/README.md`, `workflow.md`, the active phase doc and
   > `next.md`. Follow `workflow.md`. Summarize where we are and propose next
   > steps; start nothing until I agree.

4. Start a reviewer session on `main` when work resumes. Suggested brief:
   "Continuous reviewer per `docs/planning/workflow.md`. Baseline: review
   `main` at its current commit; then review each merge."

Local-only history (old session transcripts, the original plan file and
handover notes) stays on the first machine. It is archive only; nothing in it
is needed to continue.
