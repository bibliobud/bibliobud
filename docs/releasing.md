# Releasing

For maintainers. Pushing a version tag tests the code and builds an image
for each platform. A maintainer then approves the run, which publishes the
images to `ghcr.io/bibliobud/bibliobud` and drafts the GitHub release. The
workflow is [`release.yml`](../.github/workflows/release.yml).

- [Make a release](#make-a-release)
- [Test the newest `main`](#test-the-newest-main)
- [When something fails](#when-something-fails)
- [Who can do what](#who-can-do-what)
- [First-time setup](#first-time-setup)

## Make a release

1. Read the README and [self-hosting.md](self-hosting.md) as a new user of this
   version would, and fix them on `main` first. The guide at the tag can't be
   changed afterwards.
2. Check that `main` is green, then push a signed tag:

   ```sh
   git switch main && git pull
   git tag -s vX.Y.Z -m "BiblioBud vX.Y.Z"
   git push origin vX.Y.Z
   ```

   Versions look like `vX.Y.Z`, or `vX.Y.Z-rc.1` for a pre-release. Push
   the tag with git. Don't create it by publishing a release on GitHub: a
   published release can't be changed, so the workflow stops.
3. Open the run on the [Actions page](https://github.com/bibliobud/bibliobud/actions/workflows/release.yml).
   When the tests have passed, read the smoke test reports on the run page.
   Then choose **Review deployments**, tick `release` and approve. A run
   that isn't approved within 30 days fails.
4. Open the new draft on the [releases page](https://github.com/bibliobud/bibliobud/releases).
   Write the notes; they are the changelog. For a patch to an older version,
   untick **Set as the latest release**. Publish.

Publishing the release is final: its tag and files can't change after that,
and the workflow won't replace its image. Only the title and notes can be
edited.

What the approval publishes:
- **`vX.Y.Z`**, for amd64 and arm64. `vX.Y.Z-amd64` and `vX.Y.Z-arm64` are
  its two parts.
- **`latest`**, moved to it only if it is the newest stable version. A
  pre-release or a patch to an older version leaves `latest` alone.
- **An attestation:** a signed record that this workflow published the image
  from this tag. Self-hosters can
  [check it](self-hosting.md#check-where-an-image-came-from).

## Test the newest `main`

On the [Actions page](https://github.com/bibliobud/bibliobud/actions/workflows/release.yml),
choose **Run workflow** on `main`. This dry run does everything except
publish. To run the image it tested, download it from the run (use
`release-arm64` and `image-arm64.tar` on ARM):

```sh
gh run download <run id> -n release-amd64
docker load -i image-amd64.tar      # loads bibliobud:ci
```

## When something fails

Nothing is published, and `latest` doesn't move, unless every test passes.

| What happened | What to do |
|---|---|
| A test failed for a passing reason, such as a network error | **Re-run failed jobs** |
| A test found a real problem | Fix it on `main` and release the next version. Leave the tag. |
| `publish` failed halfway | **Re-run failed jobs** and approve again. It pushes the same tested images. |
| `check` says the approval isn't set up | Do the [first-time setup](#first-time-setup), then re-run |
| `latest` didn't move | A newer `v*` tag exists, even if its release failed. Release a version newer than that tag. |
| A published release is bad | Release a fixed version. Don't move or delete the old tag. |

## Who can do what

| Group | Who | CI |
|---|---|---|
| **Maintainers** | The [`maintainers`](https://github.com/orgs/bibliobud/teams/maintainers) team, the only people with write access | Runs on their pushes and PRs. They can start, re-run and approve runs. |
| **Approved contributors** | Members of the organization, with read access | Runs on their PRs. They can't start runs, push or release. |
| **Everyone else** | The public | Nothing runs on their PR until a maintainer approves it. |

To add a maintainer, add them to the team. To approve a contributor, add
them to the organization. Don't give anyone write access outside the team.

| Action | Who | What enforces it |
|---|---|---|
| Create a `v*` tag | Maintainers and admins | The "Who can create release tags" ruleset |
| Move or delete a `v*` tag | Nobody | The "Release tags never change" ruleset |
| Start a dry run, re-run a workflow | Maintainers | Write access |
| Publish and attest an image, move `latest` | Maintainers, by approving the run | The `release` environment |
| Publish the GitHub release | Maintainers | Write access |
| Change these rules or the package's visibility | Admins | GitHub |
| Any of the above | Never AI agents | Agreement only, see below |

What these locks don't do:
- **The approval covers only jobs that name the `release` environment.** A
  maintainer could push a branch with a different workflow and publish
  without approval. The team is the real lock, so keep it small. The
  [attestation check](self-hosting.md#check-where-an-image-came-from) catches
  such an image, because it names both `release.yml` and the tag. It needs
  both: an edited `release.yml` on a branch has the same name.
- **Nothing checks that a tag is signed.** The ruleset checks the signature of
  the commit, not of the tag, so always use `git tag -s`.
- **With one maintainer, the same person pushes the tag and approves.** When
  there is a second, turn on **Prevent self-review** on the environment.
- **GitHub can't tell an agent from the person whose login it uses.** Agents
  must not push tags, approve runs or publish; nothing technical stops them.

Rules for workflows:
- Never use the `pull_request_target` trigger. It runs without the approval
  that outside contributors need, and with more rights.
- Only the `publish` job in `release.yml` may have write permissions.

## First-time setup

Done once, by an admin. Until step 2 is done, every release run fails.

1. **Team.** Organization → Teams: create a visible team `maintainers` and
   give it the **Maintain** role on this repository.
2. **Approval.** Repository → Settings → Environments: create `release`.
   - **Required reviewers:** the `maintainers` team.
   - **Allow administrators to bypass configured protection rules:** off.
   - **Deployment branches and tags:** selected, with the tag rule `v*`.
3. **Tags.** Repository → Settings → Rules → Rulesets: two tag rulesets for
   `v*`. They are separate because a bypass applies to every rule in a ruleset.
   - "Who can create release tags": restrict creations. Bypass: admins and
     the `maintainers` team.
   - "Release tags never change": restrict updates and deletions, block force
     pushes, require signed commits. Bypass: nobody. To remove a mistyped
     tag, an admin has to disable this ruleset first.
4. **Outside contributors.** Repository → Settings → Actions → General:
   **Require approval for all external contributors**.
5. **Package, after the first image is published.** It starts private.
   Organization → Packages → `bibliobud` → Package settings → Change
   visibility → **Public**. This can't be undone. Then check that it pulls
   without a login:

   ```sh
   docker logout ghcr.io
   docker pull ghcr.io/bibliobud/bibliobud:v0.2.0-rc.1
   ```

Make the first release a pre-release, such as `v0.2.0-rc.1`. It tries every
step and doesn't touch `latest`.
