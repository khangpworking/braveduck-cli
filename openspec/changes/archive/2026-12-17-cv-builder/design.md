# Design

## Context

See proposal.md for motivation. Today a CV arrives as an uploaded base
file (R-DOC02) or as Markdown versions from the user's own AI
(R-DOC04); there is no structured document, draft, or editor. The
constraints that shape the design: one Go binary with no cgo and no
new production service, per-user data directories with owner-only
files, the board embedded in the binary, behaviour in
`internal/service` with the CLI, REST API and MCP server as thin
adapters, and the approved rules R-DOC04 to R-DOC06 and R-APL01/R-APL02
holding as written. R-DOC04's limit is 100,000 Unicode characters
(owner decision, 17 December 2026); the 1 MiB HTTP payload limit is a
separate request-size cap.

## Goals / Non-Goals

**Goals:**

- A structured master CV and per-job copies that a new user can create
  in the board with no upload, profile, job, or model key.
- Autosaved drafts that cannot silently lose or overwrite edits, and
  immutable saved versions that share numbering and the 30-version
  cap with legacy Markdown versions.
- One server PDF path so preview, web download, CLI and assisted
  apply hand over the exact reviewed document.

**Non-Goals:**

- No model calls, external uploads, sending or submitting; the editor
  never writes CV text for the user (R-DOC05, R-DOC06, R-APL01).
- No Reactive Resume dependency or copied code, fonts or icons (see
  proposal deviation), and no promise of perfect reconstruction when
  importing existing CV text.
- No change to historical Markdown versions or to the approved rule
  text in `openspec/specs/`.

## Decisions

- **Native structured document.** The schema, validation, HTML and
  Markdown rendering, text import and keyword check live in
  `internal/core/cvdoc`, implemented natively for braveduck. The
  document carries `schema_version` (currently 1); validation rejects
  unsupported versions before anything is stored. Alternative —
  adapting Reactive Resume packages — was dropped because they are
  private workspace modules; only the plan's section shapes informed
  this design.
- **Storage is appended migration 17.** `cv_master` (single row),
  `cv_drafts` (one per job) and `cv_snapshots` (keyed by job and
  version) sit beside the existing tables; historical Markdown files
  are untouched. Master and drafts carry revision counters for
  optimistic concurrency, snapshots record the renderer revision and
  the commit request ID, and a unique index on non-empty
  `request_id` backs idempotent commits. Keying snapshots by the
  existing CV version is what makes structured and Markdown versions
  share one numbering and one 30 cap.
- **Draft writes are revision-checked.** Every autosave carries the
  expected revision; a stale write is refused as a conflict instead
  of overwriting, and the editor offers reload or a local download of
  the user's copy. The editor keeps only the newest pending edit: a
  retry after a failed write sends the newest content, flushing waits
  for the in-flight write, and Saved is shown only after the server
  confirms the newest edit. A local JSON download is produced in the
  editor itself so it works offline. All close paths (×, Escape,
  backdrop, Close button) share one handler that waits for the save
  or asks before discarding, including in a conflict state.
- **Commit pins the reviewed draft revision.** Save version carries
  the draft revision the user reviewed, the expected current version,
  and a stable request ID. The store checks the request ID first — a
  retry after a lost response returns the original version even if
  the draft has since changed — then, in one transaction, checks the
  draft revision and current version before allocating a number and
  writing the snapshot. A stale draft revision is refused with 409
  and leaves the draft and numbering unchanged. A draft with no
  visible content (empty sections, or everything hidden) is refused
  before any slot is allocated, while still autosaving as a draft.
- **One PDF path, exact versions.** `Service.RenderDocumentPDF`
  renders a structured document and `Service.JobCVPDF` resolves a
  job's version; preview, web download, `braveduck cv <id> --pdf`
  and assisted apply all go through them, with bundled subset Noto
  fonts (Apache-2.0) so Vietnamese text renders without system
  fonts. The Markdown renderer stays only for legacy versions.
  Assisted apply passes the exact committed version it read — never
  "latest" under that version's name — and a broken committed CV is
  an error, not a silent swap for the base file. The ATS view shows
  text extracted from the exported PDF, not a separate rendering.
- **Preview is bound to content.** The exact PDF preview and ATS
  result are tied to the content (or revision) they were requested
  for: editing, undo, redo, import or restore clears them, late
  responses for older content are discarded, and blob URLs are
  revoked. The "differs from the committed version" warning compares
  draft content or revision with the committed version, so an
  autosave Saved state never clears it.
- **JSON import is its own checked path (`import-json`).** Exported
  JSON re-imports through a dedicated editor action, distinct from
  text import: the schema version and full document are validated
  before the draft or master changes, the user previews and confirms
  before replacement, and content, ordering, hidden sections/items
  and presentation round-trip. Unsupported or invalid files leave
  saved work unmodified. Text import (including from the uploaded
  base CV) instead lands in an editable review, keeps unclassified
  text, and invents nothing.
- **Character limit counts characters.** `SubmitCV` counts runes
  (`utf8.RuneCountInString`), the board counts code points, and
  structured validation uses the same 100,000 Unicode character
  limit; Vietnamese boundary tests pin 99,999 / 100,000 / 100,001.
  The 1 MiB HTTP payload cap stays a separate transport limit.
- **Paths re-anchor to the current data directory.** Reads such as
  the brief's current version resolve files inside the user's current
  data directory the same way the CV read does, never through a
  stored absolute path, so moving the data directory keeps the brief
  complete even if the old directory still exists. With a data
  directory configured there is no fallback to the stored path: a
  companion file missing after an incomplete restore is a clear error
  (the base CV reports as absent), never whatever now sits at the old
  location. A pending-upload journal's staged/previous paths re-anchor
  the same way, so recovery after a move — or per-tenant in hosted
  mode (R-HST01) — never renames or removes files outside the
  configured directory.
- **Thin adapters, private responses.** Endpoints sit beside the
  existing `/api/cv` contracts with private cache headers, wire types
  are regenerated with tygo, and the board editor is a lazy chunk
  with EN/VI strings. Keyword checking is local text comparison only
  and states it gives no hiring-system guarantee (R-DOC10).

## Risks / Trade-offs

- [Two tabs edit one draft] → Revision-checked writes refuse the
  stale save as a conflict; reload or local download keeps both
  copies recoverable.
- [Commit response lost, then retry] → Stable request ID checked
  before the draft revision, so the retry returns the original
  version instead of duplicating or conflicting.
- [Another tab commits between review and Save version] → The commit
  pins the reviewed draft revision and returns 409, leaving the
  newest draft and the numbering untouched.
- [Stale preview mistaken for the reviewed document] → Preview and
  ATS results are bound to content, cleared on change, and late
  responses discarded; apply renders the exact committed version.
- [Blank or all-hidden draft replaces the apply CV] → Commit refuses
  drafts with no visible content before allocating a version slot.
- [Imported JSON from a newer schema] → Validation runs before any
  mutation; unsupported versions are rejected with saved work intact.
- [Data directory moved] → File reads re-anchor to the current data
  directory instead of trusting stored absolute paths.
- [Vietnamese text, long URLs, page-spanning entries] → Bundled
  subset fonts, escaped user text, http/https/mailto-only links, and
  the single PDF path keep every output identical.

## Migration Plan

Migration 17 is appended in `internal/store` and runs on open; a
shipped migration is never edited. Existing Markdown versions stay
readable through the legacy path, and structured versions join the
same numbering and cap. Rollback restores the matching pre-upgrade
pair together: stop writes, preserve a copy of the new (upgraded) data
directory so newer work is not lost, then restore the pre-upgrade
binary and the whole pre-upgrade data directory together and run that
pair. Never start the old binary on the upgraded database, and never
mix a binary with a data directory from the other side of the upgrade.
The change lands only after
owner approval; R-DOC07 to R-DOC10 move into
`openspec/specs/profile-and-documents/spec.md` on archive.
