# Spec Delta

## MODIFIED Requirements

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

## ADDED Requirements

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
