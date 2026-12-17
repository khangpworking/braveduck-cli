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
- R-DOC04 keeps its approved limit of 100,000 Unicode characters;
  see the owner decision below. A separate 1 MiB HTTP payload limit
  applies to requests.
- R-APL02 holds as written; the committed version (never an unsaved
  draft) is what assisted apply hands over, and the uploaded base file is
  the fallback only when no tailored version exists.
- R-WEB06, R-HST01, R-DAT02/R-DAT03 hold: EN/VI editor, per-user data
  directories, owner-only files, appended SQLite migration (17).
- No model calls, no external uploads, no sending or submitting
  (R-DOC05, R-DOC06, R-APL01 unchanged). No new production service; one
  Go binary (R-DAT07).

## Owner decision (17 December 2026): R-DOC04 unit

The owner decided that R-DOC04 stays at 100,000 Unicode characters.
`SubmitCV` counts runes (`utf8.RuneCountInString`), the board counts
code points, and structured documents validate against the same
100,000-character limit, so Vietnamese text is measured by characters,
not by its encoded size. Vietnamese boundary tests (99,999 / 100,000 /
100,001 characters) pin the behaviour. The 1 MiB HTTP payload limit is
a separate request-size cap and does not change the character limit.

## Deviation from the plan's Reactive Resume suggestion

The plan suggested adapting selected Reactive Resume code (MIT,
reference revision `649d04bc5e832822f12f6603e1c0ca8187254ea3`). Its
packages are private workspace modules, so the schema, editor and
templates here are implemented natively for braveduck; no upstream code,
fonts or icons are copied, and no MIT notice is therefore owed. The
section shapes were informed by the plan only.

## Capabilities

### Modified Capabilities

- `profile-and-documents`: R-DOC07 to R-DOC10 added; R-DOC04
  unchanged at 100,000 Unicode characters, with the separate 1 MiB
  HTTP payload limit.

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

The native implementation (no Reactive Resume dependency) was
accepted. Formal approval of this change is still pending after the
mandatory verification round.
