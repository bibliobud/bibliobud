# Next phase (phase 3)

Status: **Living.** Goals, order and open questions for the phase after
[phase 2](phase-2-hardening.md). The tasks are the
[Phase 3 milestone](https://github.com/bibliobud/bibliobud/milestone/5); see
[README › Tasks are GitHub issues](README.md#tasks-are-github-issues).

## Goal

Maintainer, 2026-12-27: use BiblioBud for real. Done when the maintainer and their
family use it on their phones, away from home, with their real books in it.

## Order

1. **Host it** [#120](https://github.com/bibliobud/bibliobud/issues/120): at home on a Raspberry Pi behind an outbound tunnel, with no
   open router ports. A cheap rented server is the fallback.
2. **Before relying on it:** nightly backups outside the home [#121](https://github.com/bibliobud/bibliobud/issues/121), with the
   backup steps for Compose [#95](https://github.com/bibliobud/bibliobud/issues/95); scanning on iPhones [#64](https://github.com/bibliobud/bibliobud/issues/64); showing in search
   what you own [#111](https://github.com/bibliobud/bibliobud/issues/111); and trying the navigation on a real phone [#113](https://github.com/bibliobud/bibliobud/issues/113).
3. **Before anyone else joins:** the security check [#122](https://github.com/bibliobud/bibliobud/issues/122), resetting a lost
   password [#93](https://github.com/bibliobud/bibliobud/issues/93), and updates and a warning when it is down [#123](https://github.com/bibliobud/bibliobud/issues/123).

In between: the bugs people would meet first, [#69](https://github.com/bibliobud/bibliobud/issues/69), [#71](https://github.com/bibliobud/bibliobud/issues/71), [#72](https://github.com/bibliobud/bibliobud/issues/72), [#75](https://github.com/bibliobud/bibliobud/issues/75) and
[#110](https://github.com/bibliobud/bibliobud/issues/110).

After this phase, reading history and half-star ratings [#55](https://github.com/bibliobud/bibliobud/issues/55) come first among the
product features (maintainer, 2026-12-26).

## Open questions for the maintainer

- Does the library you will import have half stars or books read more than once?
  Imports round the first and keep one start and finish date, so [#55](https://github.com/bibliobud/bibliobud/issues/55) would then
  have to come before the import.
- Which Raspberry Pi models are there, and can the router keep one apart from the
  rest of the home network?
