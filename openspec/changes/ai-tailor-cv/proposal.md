## Why

Users tailor a CV per job in the editor, but comparing job requirements
with CV evidence and rewriting bullets is manual. An opt-in, review-first
assistant can propose evidence-linked changes the user accepts one by one,
while manual editing, local checks and the external-AI brief keep working
with the assistant disabled or offline.

This conflicts with R-DOC06, which currently prohibits BraveDuck from
calling AI to write CVs or emails. This draft proposes a narrow exception
for owner review. The owner approved it on 2026-12-20 (see Owner
decision below); before that approval only baseline, contracts,
synthetic fixtures, local diagnostics and a disconnected UI prototype
were built, with no writing model wired in.

## What Changes

- R-DOC06 delta (approved 2026-12-20, pending archive): BraveDuck may request CV
  suggestions from an explicitly configured provider when the user reviews
  the exact outgoing data and requests that action. Results require
  individual review before changing a draft. CV and application email
  briefs via CLI and MCP remain. Never generate CV text in the background,
  send email, submit an application, or write application emails.
- Off by default (`BRAVEDUCK_CV_AI_ENABLED` unset/0). A key alone never
  enables it. Pilot access: local single-user and hosted owner only.
- One job-level Tailor action, one focused bullet action, master Review,
  and a review panel. Nothing preselected; Apply selected is explicit,
  with one-step undo. Generation never mutates a CV or creates a version.
- Local keyword comparison (R-DOC10) remains local. Any AI analysis is a
  separately initiated action after data review.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `profile-and-documents`: narrow R-DOC06 exception above, with scenarios
  for off-by-default, owner-only hosted access, explicit data review,
  stale inputs, no write on generation, unsupported claims, selected
  edits, unavailable provider and unchanged manual tools.

## Impact

New pure-Go `internal/core/cvassist` contracts, service/API routes behind
existing auth, editor review components, EN/VI strings, runbook and
third-party notices (ResumeSkills MIT, pinned). No schema migration, no
transcript storage, no new MCP tool. Owner decision on the R-DOC06
exception was approved 2026-12-20; a separate deployment decision
remains pending and is not implied by that approval.

## Capability introduction update

On archive, the profile-and-documents purpose statement is updated to
match: braveduck stores and prints these documents, never sends
application email, and writes CV text only as individually reviewed
suggestions under the narrow R-DOC06 exception. The reviewed text may
reach an external provider even when the gateway runs on loopback.

## Owner decision (recorded 2026-12-20)

Owner Khang approved the narrow R-DOC06 exception exactly as drafted in
this change on 2026-12-20. Implementation may proceed on the feature
branch `feat/ai-tailor-cv`: provider adapter, quotas, routes, editor
integration and acceptance tests, with synthetic data only in tests and
the feature off by default (`BRAVEDUCK_CV_AI_ENABLED` unset/0; a key
alone never enables it; hosted pilot access owner-only).

This approval does not enable production AI, does not authorize
transmitting a real CV for testing, and is not a deployment decision:
merge, push and deploy each still require a separate explicit owner
decision. The approved spec in `openspec/specs/` is unchanged until this
draft is archived under the normal OpenSpec workflow; no unrelated draft
is archived by this decision.
