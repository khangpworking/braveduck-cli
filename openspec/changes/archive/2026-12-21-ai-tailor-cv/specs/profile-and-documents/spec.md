# Spec Delta

## MODIFIED Requirements

### Requirement: R-DOC06 Text is written by the user's AI
braveduck MUST NOT call an AI to write CVs or emails, except under this
narrow exception: BraveDuck MAY request CV suggestions from an explicitly
configured provider when the user reviews the exact outgoing data and
requests that action. Results SHALL require individual review before
changing a draft; nothing is preselected and generation never mutates a
CV, creates a version, or modifies the master from job tailoring. Briefs
for CVs and application emails SHALL remain available both to an agent
over MCP and as paste-ready text from the CLI (`braveduck cv <id>`,
`braveduck draft <id>`), so any AI chat can do the writing. BraveDuck
MUST never generate CV text in the background, send email, submit an
application, or use this permission to write application emails. The
feature SHALL be off by default; a configured key alone never enables
it. Hosted access SHALL be owner-only for the pilot. Local keyword
comparison in R-DOC10 remains local; any AI analysis is a separately
initiated action. The reviewed text may reach an external provider even
when the gateway (for example CLIProxy) runs on loopback: a loopback
connection still counts as a model call, and the UI SHALL say so before
sending. No promise of local-only inference is made.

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
