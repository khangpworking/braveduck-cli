# Spec Delta

## ADDED Requirements

### Requirement: R-DOC07 Master CV and job copies
A user SHALL be able to create and edit a structured master CV in the
board without an uploaded file, a profile, a job, or a model key, and to
tailor a copy for a job starting from the master, the job's current
version, or blank. The uploaded base file (R-DOC02), the master, and each
job copy are separate: editing one MUST NOT rewrite another, the rating
profile, or a submitted version. Sections (experience, education, skills,
projects, certifications, languages, custom) and items can be added,
edited, removed, hidden and reordered, with bullets, date ranges, current
positions and optional links. Starting from existing CV text puts the
extracted text in an editable import review; unclassified text is kept,
nothing is invented, and no perfect reconstruction is promised.

#### Scenario: New user, no upload
- **WHEN** a user with no uploaded CV opens My CV and chooses Create CV
- **THEN** they can write a master CV, it survives a restart, and no AI
  account or profile is needed

#### Scenario: Independence
- **WHEN** two jobs are tailored from one master and one copy is edited
- **THEN** the master and the other job's copy are unchanged

### Requirement: R-DOC08 Drafts, conflicts and saved versions
Edits SHALL autosave as a private draft with Saving/Saved/Unsaved/Retry
states. Draft writes carry the expected revision; a stale write is
refused as a conflict and the user can reload or download their copy —
never silently overwritten. Only an explicit Save version freezes
content, template, style and renderer revision as an immutable version;
autosaves, previews, exports and retries never consume a slot. Versions
share numbering and the 30-version cap with Markdown submissions
(R-DOC04); version 31 is refused and the draft is preserved. Commits
carry a stable request ID, so a retry after a lost response returns the
original version instead of a duplicate. Old versions can be listed,
previewed and restored into the draft without overwriting history. The
committed version used for applying is labelled; assisted apply never
uses an unsaved draft, and a broken committed CV is an error, never a
silent swap for the base file.

#### Scenario: Competing tabs
- **WHEN** the same draft is edited in two tabs and both save
- **THEN** the second save is refused as a conflict and neither copy is
  lost

#### Scenario: Cap
- **WHEN** a job already has 30 versions and Save version is pressed
- **THEN** it is refused, the draft stays, and downloads still work

### Requirement: R-DOC09 Templates, PDF and export
Three complete A4 templates (classic single-column, compact, two
columns) with bounded font, size, spacing, margin and accent controls
SHALL render through one server path, so the exact PDF preview, the web
download, `braveduck cv <id> --pdf` and assisted apply produce the same
document for a committed version. Switching templates preserves content
and ordering. Vietnamese text, long URLs and multi-page entries render
without clipping or overlap; user text is escaped and only http, https
and mailto links survive. Master and job drafts download as PDF without
a job-site login, and export as JSON (with schema version, re-importable)
and readable Markdown. Unsupported schema versions are rejected without
modifying saved work.

#### Scenario: Same PDF everywhere
- **WHEN** a committed version is downloaded from the board and via the
  CLI
- **THEN** both PDFs carry the same text in the same order

### Requirement: R-DOC10 Keyword check stays local and honest
From a job, the editor SHALL show the job description beside the CV and
may highlight matching and missing keywords by local text comparison
only. The check MUST state that it gives no hiring-system guarantee, and
the A–F fit rating stays separate. No CV content leaves the machine for
the check (R-DOC06).

#### Scenario: Keyword check
- **WHEN** the user checks keywords for a job asking for Kubernetes
- **THEN** Kubernetes is shown as missing if the CV never mentions it,
  with the no-guarantee note
