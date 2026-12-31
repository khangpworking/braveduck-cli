# profile-and-documents Specification

## Purpose
BraveDuck stores the user's profile, base CV, onboarding checklist, tailored CVs and application email drafts. It can print documents. Only the owner can confirm one Gmail delivery under R-DOC11. Under R-DOC06 it can request individually reviewed CV suggestions. Approved excerpts may reach an external provider even through a local gateway.

## Requirements

### Requirement: R-DOC01 The profile file
The profile SHALL be a Markdown file in the data dir, created from a template on first use with owner-only permissions, and an existing file MUST never be overwritten by that step. The profile counts as filled once any line survives after removing comments, headings, bare bullets and empty "Label:" lines. A saved profile MUST be refused when it is over 100,000 characters.

#### Scenario: First run
- **WHEN** the user runs `braveduck profile` on a new install
- **THEN** the profile file is created from the template and reported as not filled in

### Requirement: R-DOC02 Uploading the base CV
The user SHALL be able to upload one base CV as PDF, .docx, Markdown or HTML, up to 5 MB and 50,000 characters of text. The file SHALL be kept for applying, and its text SHALL go into the profile's "About me" section. When "About me" already has the user's own text, the upload MUST be refused unless the user asks to replace it.

#### Scenario: About me already written
- **WHEN** the user uploads a CV while "About me" has their own text and replace is not set
- **THEN** the upload fails asking whether to replace it, and the profile is unchanged

#### Scenario: File too big
- **WHEN** the user uploads a 7 MB PDF
- **THEN** the upload is refused as over 5 MB

### Requirement: R-DOC03 Getting started
The getting-started status SHALL report: base CV uploaded, "About me" filled, what the user is looking for filled (any other profile section), the number of search terms, and the optional location and TopCV login. It SHALL be done once "About me", what they want and at least one search term are in place.

#### Scenario: Profile done, no search terms
- **WHEN** "About me" and what the user wants are filled but there are no search terms
- **THEN** getting started is not done

### Requirement: R-DOC04 Tailored CVs from the user's own AI
For a job, braveduck SHALL give the user's AI a brief (profile, job, instructions, current version if any) and store the Markdown CV it returns as a new version, at most 100,000 characters and at most 30 versions per job. The current version SHALL be available as a PDF.

#### Scenario: Thirty-first version
- **WHEN** an agent submits a CV for a job that already has 30 versions
- **THEN** it is refused

#### Scenario: PDF
- **WHEN** the user runs `braveduck cv 12 --pdf out.pdf`
- **THEN** job 12's current CV is written as a PDF

#### Scenario: Character limit counts Unicode characters
- **WHEN** a Markdown CV of exactly 100,000 Unicode characters is
  submitted, and then one of 100,001 characters
- **THEN** the first is accepted and the second is refused, however
  many bytes the text encodes to; the separate 1 MiB HTTP payload
  limit does not change the character limit

#### Scenario: Brief after the data directory moves
- **WHEN** the user's data directory is moved, the profile is filled,
  a current CV version exists in the moved directory, and a brief is
  requested for that job
- **THEN** the brief includes that current version, read from the
  moved directory — even if the old directory still exists and holds
  a different file at the old path

### Requirement: R-DOC05 Application email drafts
BraveDuck MUST NOT send application email except under R-DOC11. A draft SHALL have an optional recipient (the job's contact email when none is given; when present it MUST be a valid address), a subject of 1–300 characters and a body of 20–20,000 characters, and is stored ready to review. When the user says they sent it from their own mail app, the draft SHALL be marked sent and a Saved or Waiting job moved to Applied; rejecting a draft discards it.

#### Scenario: Mark as sent
- **WHEN** the user runs `braveduck draft 12 --sent` for a Saved job with a draft
- **THEN** the draft is marked sent and job 12 moves to Applied

#### Scenario: Bad recipient
- **WHEN** a draft's recipient is "hr at example"
- **THEN** it is refused as not an email address

### Requirement: R-DOC06 Text is written by the user's AI
braveduck MUST NOT call an AI to write CVs or emails, except under this
narrow exception: BraveDuck MAY request CV suggestions from an explicitly
configured provider when the user reviews the exact outgoing data and
requests that action. Results SHALL require individual review before
changing a draft; nothing is preselected and generation never mutates a
CV, creates a version, or modifies the master from job tailoring.

#### Scenario: Writing tools and limits of the exception
- **WHEN** a board provides CV or email writing tools
- **THEN** Briefs for CVs and application emails SHALL remain available both to an
  agent over MCP and as paste-ready text from the CLI (`braveduck cv <id>`, `braveduck
  draft <id>`), so any AI chat can do the writing.
- **AND** AI writing tools MUST never generate CV text in the background, send email, submit
  an application, or use this permission to write application emails.
- **AND** The feature SHALL be off by default; a configured key alone never enables
  it. Hosted access SHALL be owner-only for the pilot.
- **AND** Local keyword comparison in R-DOC10 remains local; any AI analysis is a
  separately initiated action.
- **AND** The reviewed text may reach an external provider even when the gateway (for
  example CLIProxy) runs on loopback: a loopback connection still counts as a model
  call, and the UI SHALL say so before sending. No promise of local-only inference is
  made.

#### Scenario: CLI brief
- **WHEN** the user runs `braveduck draft 12 --notes "mention my n8n work"`
- **THEN** a brief including those notes is printed for the user's AI

#### Scenario: Off by default
- **WHEN** the feature switch is unset or 0, or only a key is configured
- **THEN** no writing model is called and manual tools work unchanged

#### Scenario: Hosted non-owner denied, even by direct POST
- **WHEN** a hosted non-owner board calls the preview, suggest or
  apply-time check route directly, bypassing the UI
- **THEN** the request is denied before any projection or model call, no
  CV or job data is disclosed, and the board's existing tools are
  unchanged

#### Scenario: Explicit data review
- **WHEN** the user opens AI Tailor CV
- **THEN** the exact outgoing text, model, language and redactions are
  shown, the user is told the text may reach an external provider even
  through a loopback gateway, and only Send for suggestions makes a
  model request

#### Scenario: Cancel preview leaves the original unchanged
- **WHEN** the user cancels at preview, or closes the review without
  applying
- **THEN** the draft, master and saved versions are byte-for-byte the
  original, no version is created, and manual editing continues

#### Scenario: No write on generation
- **WHEN** suggestions return
- **THEN** the draft, master and saved versions are unchanged until the
  user explicitly applies selected suggestions

#### Scenario: Apply only selected edits, one undo
- **WHEN** the user selects two of five suggestions and chooses Apply
  selected
- **THEN** exactly those two edits enter the draft as one change, the
  other three leave no trace, and one undo restores the entire previous
  document (one redo reapplies both)

#### Scenario: Unsupported claim
- **WHEN** a suggestion adds a metric, tool or skill with no CV evidence
- **THEN** it cannot be applied as a one-click edit and is routed to a
  clarification question instead

#### Scenario: Stale inputs
- **WHEN** the draft, job or version changed after preview, or the
  draft, master or job changed after results were displayed but
  before the user applies selected suggestions
- **THEN** freshness is rechecked at Apply time (job:
  `POST /api/jobs/{id}/cv/ai/check`, master:
  `POST /api/cv/master/ai/check`, each with the result's
  `review_id`), stale suggestions are blocked with a stale (409)
  response requiring a fresh review, and manual drafts stay
  recoverable; the check itself never calls a model, never writes
  a draft and is never charged against the generation budget

#### Scenario: Preview retains metadata only
- **WHEN** a preview is awaiting confirmation
- **THEN** the server retains only selected item references,
  scope/source/revision bindings and fingerprints in RAM, not the
  raw document or projection, and on Send the projection is rebuilt
  from freshly revalidated inputs and must match the displayed
  items or the send is rejected as stale before any model call

#### Scenario: Unavailable provider
- **WHEN** the provider is missing, disabled or failing
- **THEN** a calm unavailable state offers Ask your AI and local checks,
  with no automatic retry and no false logout

### Requirement: R-DOC07 Master CV and job copies
A user SHALL be able to create and edit a structured master CV in the
board without an uploaded file, a profile, a job, or a model key, and
tailor a separate copy for a job. Editing the master, a job copy, or
an import review MUST NOT rewrite any of the others, the rating
profile, the uploaded base file, or a submitted version. Uploading or
replacing the base file still follows R-DOC02 ("About me" update).

#### Scenario: New user, no upload
- **WHEN** a user with no uploaded CV opens My CV and chooses Create CV
- **THEN** they can write a master CV, it survives a restart, and no AI
  account or profile is needed

#### Scenario: Independence
- **WHEN** two jobs are tailored from one master and one copy is edited
- **THEN** the master and the other job's copy are unchanged

#### Scenario: Tailoring starting points
- **WHEN** a user tailors a CV for a job
- **THEN** they can start from the master, from the job's current
  version, or from blank, and the result is that job's own copy

#### Scenario: Sections and items
- **WHEN** a user edits a master CV or a job copy
- **THEN** sections (experience, education, skills, projects,
  certifications, languages, custom) and their items can be added,
  edited, removed, hidden and reordered, with bullets, date ranges,
  current positions and optional links

#### Scenario: Import review from existing text
- **WHEN** a user starts from existing CV text, such as the uploaded
  base CV
- **THEN** the extracted text lands in an editable import review,
  unclassified text is kept, nothing is invented, and no perfect
  reconstruction is promised

### Requirement: R-DOC08 Drafts, conflicts and saved versions
Edits SHALL autosave as a private draft with visible Saving, Saved,
Unsaved and Retry states, guarded by draft revisions so a stale write
never silently overwrites newer work. Only an explicit Save version
SHALL freeze an immutable saved version; assisted apply SHALL use a
committed version, never an unsaved draft.

#### Scenario: Competing tabs
- **WHEN** the same draft is edited in two tabs and both save, the
  second write carrying a stale expected revision
- **THEN** the second save is refused as a conflict, neither copy is
  silently overwritten, and the user can reload the saved draft or
  download their own copy

#### Scenario: Closing with unsaved changes
- **WHEN** the user closes the editor — by the × button, Escape,
  clicking outside, or the Close button — while it shows Unsaved
  changes, Saving, or a conflict, including on a slow or offline
  connection
- **THEN** the editor does not close silently and lose the edits: it
  waits for the save to finish, or lets the user keep the editor
  open, download a local copy, or explicitly confirm discarding the
  changes

#### Scenario: Autosave retry sends the newest edit
- **WHEN** a write of edit A is in flight, the user edits further to
  B, the write of A then fails, and the user presses Retry
- **THEN** the retry sends B, not A again; flushing waits for the
  in-flight write, and Saved is shown only once the server has
  confirmed the newest edit

#### Scenario: Local copy while offline
- **WHEN** autosave cannot reach the server
- **THEN** the user can still download the current draft as JSON from
  the editor itself, without a server round-trip

#### Scenario: Only Save version freezes a version
- **WHEN** a draft is autosaved, previewed, exported or retried, and
  then Save version is pressed
- **THEN** only the explicit Save version freezes content, template,
  style and renderer revision as an immutable version; the earlier
  actions consume no version slot

#### Scenario: Shared numbering and cap
- **WHEN** structured versions and Markdown submissions (R-DOC04)
  exist for the same job
- **THEN** they share one numbering and the 30-version cap

#### Scenario: Cap
- **WHEN** a job already has 30 versions and Save version is pressed
- **THEN** it is refused, the draft stays, and downloads still work

#### Scenario: Commit pins the reviewed draft revision
- **WHEN** tab A has autosaved draft revision 1, tab B then saves
  revision 2, and tab A's Save version arrives carrying draft
  revision 1
- **THEN** the commit is refused with 409, no version is created, the
  draft at revision 2 and the version numbering are unchanged, and
  tab A is told to review the newest draft before saving a version

#### Scenario: Commit retry after a lost response
- **WHEN** a Save version commit succeeds but its response is lost,
  the draft is edited further, and the commit is retried with the
  same stable request ID
- **THEN** the retry returns the originally created version instead
  of a duplicate or a conflict, and consumes no extra version slot

#### Scenario: Editing while Save version is in flight
- **WHEN** the user presses Save version and then edits, undoes, redoes
  or restores content before the commit is sent
- **THEN** no version is frozen from the newer content: the commit is
  cancelled, the newest edits stay autosaved as a draft, and the user
  is told to review them and save a version again; a version is created
  only by that explicit new save

#### Scenario: Lost-response retry shows the real snapshot
- **WHEN** a Save version commit succeeds but its response is lost, the
  draft is edited further, and Save version is pressed again with the
  same stable request ID
- **THEN** the user is told that version was already saved and their
  newest edits are still a draft, the difference warning is judged
  against the server-returned snapshot of the current version (which
  may be a newer version someone else committed), and the next version
  is created only by a further explicit Save version; if the snapshot
  cannot be read, the draft is never claimed to match it

#### Scenario: Incomplete restore never reads the old location
- **WHEN** the data directory is moved or restored without a committed
  CV file (or the uploaded base file), and a different file now sits at
  the stored old path
- **THEN** reading that CV, its brief, its PDF and assisted apply fail
  with a clear error, and the base CV reports as absent — nothing is
  read, rendered, renamed or removed outside the configured data
  directory, including by a pending-upload journal recorded before the
  move; when the file is present in the new directory it is used,
  whether or not the old path still exists

#### Scenario: Blank draft cannot be committed
- **WHEN** Save version is pressed on a draft with no visible
  content — for example a fresh Blank draft of empty sections, or a
  draft whose sections are all hidden or empty
- **THEN** the commit is refused, the current version and the version
  count are unchanged, and the empty draft itself can still be
  autosaved

#### Scenario: Restoring an old version
- **WHEN** the user lists and previews old versions and restores one
- **THEN** it is restored into the draft without overwriting or
  renumbering the saved history

#### Scenario: Apply uses the exact reviewed version
- **WHEN** a job is read for assisted apply at committed version 1,
  version 2 is committed before the apply step runs, and the apply
  step produces the CV file
- **THEN** the file contains exactly version 1, matching the version
  it is named for, or the user is asked to review again — never
  version 2 content under version 1's name

#### Scenario: Apply never swaps silently
- **WHEN** assisted apply runs for a job
- **THEN** it uses the labelled committed version, never an unsaved
  draft; a broken committed CV is an error, never a silent swap for
  the uploaded base file, which is the fallback only when no
  tailored version exists

### Requirement: R-DOC09 Templates, PDF and export
Three complete A4 templates with bounded style controls SHALL render
through one server PDF path, so preview, web download, CLI and
assisted apply produce the same document for a committed version.
Drafts SHALL export as re-importable JSON and readable Markdown
without a job-site login.

#### Scenario: Same PDF everywhere
- **WHEN** a committed version is downloaded from the board and via
  the CLI (`braveduck cv <id> --pdf`)
- **THEN** both PDFs carry the same text in the same order, and the
  exact PDF preview and assisted apply produce that same document

#### Scenario: Templates and style controls
- **WHEN** the user switches between the classic single-column,
  compact and two-column templates or adjusts font, size, spacing,
  margin and accent within their bounds
- **THEN** content and ordering are preserved and the result still
  renders as a complete A4 document

#### Scenario: Difficult text renders safely
- **WHEN** a CV contains Vietnamese text, long URLs and entries that
  span pages
- **THEN** it renders without clipping or overlap, user text is
  escaped, and only http, https and mailto links survive

#### Scenario: Preview follows the current content
- **WHEN** the user views the exact PDF preview or the ATS text view
  and then edits, undoes, redoes, imports or restores content
- **THEN** the old preview and ATS result are cleared or replaced for
  the new content, a late response for the old content is discarded
  rather than shown, and the old preview blob is released

#### Scenario: Difference warning survives autosave
- **WHEN** the draft differs from the committed version used for
  applying and autosave then reports Saved
- **THEN** the difference warning remains, because it is based on the
  draft content or revision versus the committed version, not on the
  autosave state

#### Scenario: JSON export re-imports through the editor
- **WHEN** a master or job draft exported as JSON (with its schema
  version) is imported again through the editor's JSON import
- **THEN** the full content, ordering, hidden sections and items, and
  presentation are restored, after the user previews and confirms
  before it replaces the master or draft

#### Scenario: Unsupported JSON schema
- **WHEN** a JSON file with an unsupported schema version, or one
  that fails schema validation, is imported
- **THEN** it is rejected before any draft changes, and saved work is
  unmodified

#### Scenario: Draft downloads and Markdown export
- **WHEN** the user downloads a master or job draft
- **THEN** they get a PDF without a job-site login, and can also
  export readable Markdown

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

### Requirement: R-DOC11 User-confirmed Gmail delivery
Gmail delivery SHALL be optional and disabled by default. Only a local user or hosted owner in the board UI MAY request delivery of one reviewed, unsent draft for a Saved or Waiting job using gmail.send. A separate explicit confirmation MUST bind the connected sender, single recipient, exact subject, body and PDF bytes to that board and job. Saving a draft, OAuth consent, a model action, MCP, a scheduler or an agent key MUST NOT send mail.

#### Scenario: Valid confirmation
- **WHEN** the user confirms an unchanged preview and Gmail returns a message ID
- **THEN** BraveDuck records the receipt and marks the draft sent and the job Applied under R-PIP03

#### Scenario: Stale or reused preview
- **WHEN** a field or the CV changes, confirmation expires or two requests claim the same review
- **THEN** a stale or reused approval cannot cause a send and at most one request reaches Gmail

#### Scenario: Ambiguous outcome
- **WHEN** delivery cannot be confirmed after a request may have reached Gmail
- **THEN** the user is prompted to check their Sent folder, no automatic retry occurs and the job does not move to Applied

#### Scenario: Unauthorized access
- **WHEN** an agent or another hosted account requests an owner preview or delivery
- **THEN** the request is denied without exposing credentials, CV contents or message data
