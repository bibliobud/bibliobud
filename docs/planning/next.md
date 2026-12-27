# Next phases (3 and 4)

Status: **Living.** Goals, order and open questions for the phases after
[phase 2](phase-2-hardening.md). The tasks are the
[Phase 3](https://github.com/bibliobud/bibliobud/milestone/6) and
[Phase 4](https://github.com/bibliobud/bibliobud/milestone/5) milestones; see
[README › Tasks are GitHub issues](README.md#tasks-are-github-issues).

## Phase 3: redesign and uniformity

Goal (maintainer, 2026-12-27): make BiblioBud nice to use, visually pleasing and
distinct. It comes before hosting, so that what goes online is fairly stable.

Suggested order:

1. **Design every page** [#125](https://github.com/bibliobud/bibliobud/issues/125) before building, so that the pages match.
2. **The library:** filters [#107](https://github.com/bibliobud/bibliobud/issues/107), sorting and the table [#100](https://github.com/bibliobud/bibliobud/issues/100). It shares its
   rows with search, which then shows what you own [#111](https://github.com/bibliobud/bibliobud/issues/111).
3. **The book page** [#108](https://github.com/bibliobud/bibliobud/issues/108).
4. **Forms and messages everywhere:** errors [#110](https://github.com/bibliobud/bibliobud/issues/110), messages [#75](https://github.com/bibliobud/bibliobud/issues/75), wording
   [#79](https://github.com/bibliobud/bibliobud/issues/79), adding a book [#71](https://github.com/bibliobud/bibliobud/issues/71), submitting twice [#72](https://github.com/bibliobud/bibliobud/issues/72) and long notes [#69](https://github.com/bibliobud/bibliobud/issues/69).
5. **Changing several books at once** [#101](https://github.com/bibliobud/bibliobud/issues/101), which needs the table.

Trying the navigation on a real phone [#113](https://github.com/bibliobud/bibliobud/issues/113) can happen at any time.

## Phase 4: deployment and monitoring

Goal (maintainer, 2026-12-27): the maintainer and their family use BiblioBud on their
phones, away from home, with their real books in it.

- **Host it** [#120](https://github.com/bibliobud/bibliobud/issues/120): from the published image. Suggested, not decided: a Raspberry Pi at home,
  behind an outbound tunnel, with no open router ports. A cheap rented server is the
  fallback.
- **Before relying on it:** nightly backups outside the home [#121](https://github.com/bibliobud/bibliobud/issues/121), the backup steps
  for Compose [#95](https://github.com/bibliobud/bibliobud/issues/95), and scanning on iPhones [#64](https://github.com/bibliobud/bibliobud/issues/64).
- **Before anyone else joins:** the security check [#122](https://github.com/bibliobud/bibliobud/issues/122), resetting a lost password
  [#93](https://github.com/bibliobud/bibliobud/issues/93), and updates and a warning when it is down [#123](https://github.com/bibliobud/bibliobud/issues/123).

## Later

Reading history and half-star ratings [#55](https://github.com/bibliobud/bibliobud/issues/55) come first among the product features
(maintainer, 2026-12-26).

## Open questions for the maintainer

- Does the library you will import have half stars or books read more than once?
  Imports round the first and keep one start and finish date, so [#55](https://github.com/bibliobud/bibliobud/issues/55) would then
  have to come before the import, in phase 4 at the latest.
