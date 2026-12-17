# Proposal

## Why

A person with no uploaded CV cannot start today: My CV only accepts an
upload, and a tailored CV can only arrive as Markdown from the user's own
AI. The owner asked for a built-in CV builder (plan
`braveduck-cv-builder-plan.md`, 2026-12-17): create a master CV in the
board, tailor a copy to a real job, reopen it after restart, and take the
exact reviewed PDF into assisted apply, while years of saved CVs stay
intact.

## What Changes

- New rules R-DOC07 to R-DOC10 in `profile-and-documents`: a structured
  master CV and per-job copies, autosaved drafts with revision/conflict
  handling, immutable saved versions sharing the existing 30-version cap
  and numbering with Markdown submissions, three A4 templates rendered
  through one PDF path, JSON/Markdown export and import-for-review.
- R-DOC04 is unchanged in behaviour, but see the decision below.
- R-APL02 holds as written; the committed version (never an unsaved
  draft) is what assisted apply hands over, and the uploaded base file is
  the fallback only when no tailored version exists.
- R-WEB06, R-HST01, R-DAT02/R-DAT03 hold: EN/VI editor, per-user data
  directories, owner-only files, appended SQLite migration (17).
- No model calls, no external uploads, no sending or submitting
  (R-DOC05, R-DOC06, R-APL01 unchanged). No new production service; one
  Go binary (R-DAT07).

## Owner decision (17 December 2026): R-DOC04 unit

R-DOC04 says a tailored CV is "at most 100,000 characters".
`SubmitCV` in `internal/service/documents.go` checks Go byte length
(`len(markdown) > 100_000`), so Vietnamese text hits the cap at fewer
characters. This change keeps that behaviour exactly as it is and flags
the discrepancy: either the rule means characters (then the check should
count runes and a Vietnamese boundary test pins it) or it means bytes
(then the rule text should say so). Structured documents validate by
runes (100,000) meanwhile, which makes the asymmetry visible. The HTTP
payload limit (1 MiB JSON) stays separate either way.

## Deviation from the plan's Reactive Resume suggestion

The plan suggested adapting selected Reactive Resume code (MIT,
reference revision `649d04bc5e832822f12f6603e1c0ca8187254ea3`). Its
packages are private workspace modules, so the schema, editor and
templates here are implemented natively for braveduck; no upstream code,
fonts or icons are copied, and no MIT notice is therefore owed. The
section shapes were informed by the plan only.

## Capabilities

### Modified Capabilities

- `profile-and-documents`: R-DOC07 to R-DOC10 added; R-DOC04 flagged.

## Impact

- `internal/core/cvdoc` (schema, validation, HTML/Markdown rendering,
  import, keyword check), migration 17 (`cv_master`, `cv_drafts`,
  `cv_snapshots`), `internal/store/cvbuilder.go`,
  `internal/service/cvbuilder.go`, `internal/api/cvbuilder.go`, board
  editor under `web/src/components/cv/`.
- One PDF rendering path (`Service.JobCVPDF` /
  `RenderDocumentPDF`) shared by web download, CLI `cv --pdf`, preview
  and assisted apply; the Markdown renderer stays for legacy versions.
- Owner approval is required before this lands; the implementation sits
  on the `cv-builder` branch for review.

Resolution: the owner kept the spec at 100,000 characters. `SubmitCV`
counts `utf8.RuneCountInString`, the board counts code points, the
separate 1 MiB HTTP payload cap is unchanged, and Vietnamese boundary
tests (99,999 / 100,000 / 100,001) pin the behaviour. The native
implementation (no Reactive Resume dependency) was accepted. Formal
approval of this change is still pending after the mandatory
verification round.
