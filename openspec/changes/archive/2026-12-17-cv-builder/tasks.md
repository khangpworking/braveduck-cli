# Tasks

- [x] Structured schema, validation, HTML/Markdown rendering, import and
  keyword check in `internal/core/cvdoc` (native implementation; no
  Reactive Resume code copied — see proposal deviation).
- [x] Migration 17 (`cv_master`, `cv_drafts`, `cv_snapshots`); historical
  Markdown versions untouched and readable.
- [x] Store draft/master revision checks; snapshot commits sharing
  `SaveCV`'s lock, cap and numbering, with request-ID idempotency.
- [x] Service layer: master/draft/commit/versions/import/keywords, one
  PDF path for web, CLI, preview and assisted apply; atomic file writes.
- [x] API endpoints beside the existing `/api/cv` contracts, private
  cache headers, wire types regenerated with tygo.
- [x] Board editor (lazy chunk): master from My CV, Tailor CV from a job,
  autosave states, conflict recovery, undo/redo, reorder/hide, three
  templates, live + exact PDF preview, versions list/restore, export,
  import review, keyword check, EN/VI strings.
- [x] Unit/API/browser tests and isolated end-to-end verification with
  synthetic data (see branch handoff for commands and results).
- [x] Owner decision (17 Dec 2026): R-DOC04 stays 100,000 characters;
  Go counts runes (`utf8.RuneCountInString`), the frontend counts code
  points, the HTTP payload cap (1 MiB) stays separate, and Vietnamese
  boundary tests cover 99,999 / 100,000 / 100,001 characters.
- [x] Bundled subset Noto fonts (Apache-2.0, see
  `internal/core/cvdoc/fonts/`), import from the uploaded base CV, and
  the ATS view showing text extracted from the exported PDF.
- [x] Second review (e10e9b4) fixes: Save version binds to click-time
  content (edit/undo/restore during the flush cancels the commit, draft
  kept), commit replies carry the exact snapshot/current version/
  replayed flag for the difference warning, and data-directory reads
  never fall back to stored old paths (incomplete restore, brief, base
  CV, legacy versions, apply, pending-upload journal).
- [x] Final review (cfc59a3) fix in acf1cf2. If a committed legacy CV is
  missing, choosing Current version reports the error and lets the user
  choose a different source. Service and browser regression tests pass.
- [x] Owner approved the change on 17 December 2026. Archive R-DOC07
  through R-DOC10 and the additional R-DOC04 scenarios in
  `openspec/specs/profile-and-documents/spec.md`.
