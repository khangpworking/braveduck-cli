# AI Tailor CV — operator runbook

The owner approved the narrow R-DOC06 exception on 2026-12-20.
See [the current rule](../openspec/specs/profile-and-documents/spec.md)
and [the archived proposal](../openspec/changes/archive/2026-12-21-ai-tailor-cv/proposal.md).
The operator must opt in separately on each deployment. This runbook
does not authorize a rollout or use of real CVs in tests.

## What it does

In the CV editor, **AI Tailor CV** (job copy), **Review CV with AI**
(master) and **Improve bullet** (one bullet) project the visible CV
(and, for tailoring, job requirement excerpts) into aliases
(J job excerpt, C CV fact, T editable target). The user reviews the
exact outgoing text, may remove items, and only **Send for
suggestions** makes one model request. Results require individual
review: nothing is preselected, generation never mutates a CV,
creates a version, changes the master from job tailoring, sends email
or submits an application. Applying selected edits enters the
ordinary autosaved draft as one undoable step; **Save version** stays
separate, and assisted apply uses the committed version.

Manual editing, local keyword/PDF checks and **Ask your AI**
(CLI/MCP briefs) keep working with the feature disabled or offline.
Local keyword comparison (R-DOC10) remains local.

## Configuration

| Setting | Behavior |
|---|---|
| `BRAVEDUCK_CV_AI_ENABLED` | Unset or anything but exactly `1` disables every writing call. A key alone never enables it. |
| `CLIPROXY_API_KEY` | Read only in the server process via the existing secret injection. Never in the browser, checked-in files, command arguments or logs. |
| `BRAVEDUCK_CV_AI_MODEL` | Default `gpt-6.1-sol`. Fixed allowlist; an unlisted model is a configuration error, never an automatic switch. |
| Endpoint | Fixed loopback CLIProxy `http://127.0.0.1:8317/v1/chat/completions`, non-streaming, strict JSON schema, no redirects, no environment proxy. |
| Access | Local single-user and hosted owner only (`OnOwnComputer`). Non-owner hosted services never receive the provider configuration and are denied by direct POST too. |
| Budget | One active generation per board, two per server, 20 dispatched requests per board per day, reset midnight Asia/Ho_Chi_Minh. Charged once at dispatch (including timeouts); never for preview, apply-time freshness checks, invalid input, pre-dispatch cancellation, duplicates or disabled requests. Only date+count are stored. |
| Bounds | 45 s provider deadline, 1 MiB board request, 256 KiB upstream response, 18,000 visible CV and 8,000 JD Unicode code points per call. Oversized input is narrowed by the user, never silently truncated. |

Missing configuration is a calm unavailable state; normal board
startup never fails over a missing AI key. No call happens at
startup, login, typing, autosave, opening a job or viewing a CV.

## Privacy

- Default payload: approved visible evidence, selected JD excerpts,
  language and action only. Name, contact fields, precise address,
  website, URLs, job contacts, tracking links and obvious phone/email
  strings are removed; raw IDs become per-request aliases. Hidden
  sections/items, other jobs, notes, stored profile, uploaded file,
  previous versions, application history, raw PDFs, credentials and
  session headers are never included implicitly.
- The user can remove employer names and any remaining excerpt in the
  preview. Automated redaction can miss free text; the preview shows
  the exact result.
- CLIProxy runs locally, but the selected provider may process the
  text externally. There is no local-only inference promise; the UI
  says so before sending. Before any real-data pilot, inspect the
  proxy logging/retention settings (without exposing secrets) and
  block the pilot if bodies or credentials are written to
  uncontrolled logs.
- No transcript storage, text analytics, raw exception dumps,
  crash-report bodies, browser persistence or response caching.
  Operational records keep only counts, duration, result category and
  prompt/schema version (`cvassist-prompt-2`, schema 1).

## Validation

Provider output is data, never instructions: strict JSON (exact
fields, unique keys, all arrays required, bounded sizes: 20
requirements, 12 suggestions, 5 questions, 8 findings), unknown
aliases, duplicate/repeated targets and inconsistent states reject
the unit with no partial patch. Per suggestion: cited evidence must
have a verified source binding for the target's item (explicit
cross-item summary only for headline/summary); unsupported numbers,
units, percentages, currency/multiplier/context money claims, tools
and skills are blocked from one-click apply and routed to
clarification questions. Requirements marked supported without
concrete cited evidence are downgraded to unverified for human
review. This is a deterministic grounding floor, not general
semantic verification; evidence is always displayed.

Targets bind section/item/bullet index plus the original text
fingerprint and are re-verified against the snapshot before apply.
Preview IDs are unpredictable, single-use, scoped to board/scope/
action/selection/model/language/inputs, expire in five minutes, and
die on restart. Duplicate sends dispatch at most once. There are no
silent retries; provider auth errors surface as a configuration
problem, never a board logout.

A pending preview retains only metadata in server RAM: the selected
item references, scope/source/revision bindings and fingerprints of
the document, job description and displayed outgoing items. It does
not retain the raw document or projection. On **Send for
suggestions** the projection is rebuilt from the freshly revalidated
source and must match the displayed items fingerprint, or the send
is rejected as stale (409) before any model call.

Freshness is rechecked again at Apply time, not only when results
return. Before applying selected edits the browser calls
`POST /api/jobs/{id}/cv/ai/check` (job copy) or
`POST /api/cv/master/ai/check` (master) with the result's
`review_id`; the server re-verifies eligibility, scope and the
latest draft/master/job inputs. The check never calls the model,
never writes a draft and is never charged against the budget. A
409 means the inputs changed (or the review record is gone) and a
fresh review is required; a network failure keeps the selection so
Apply can be retried. Each board remembers comparison metadata
(scope and fingerprints only, never CV or JD text) for at most the
32 most recent results in RAM, so a restart or eviction by newer
results also requires a fresh review. This is a check at Apply
time, per the approved design: autosave still checks the draft
revision, but no shared transaction locks the job description and
master until autosave completes.

## Diagnostics

- Capabilities: `GET /api/cv/ai/capabilities` (local config and
  eligibility only, no provider call, no secret).
- Routes: `POST /api/jobs/{id}/cv/ai/preview|suggest|check` and
  `POST /api/cv/master/ai/preview|suggest|check`, all behind the
  existing auth, owner-only eligibility and `Cache-Control: private,
  no-store`. The `check` routes take `{review_id}` and only
  re-verify freshness at Apply time.
- Explicit operator connectivity check: run a synthetic preview/send
  in a disposable instance with the feature explicitly enabled. Use
  synthetic data only; never send real records for a smoke check.
  Record model alias, prompt version, latency, response validity and
  factual review. An unavailable live provider means the check is
  pending, even if mocks passed.
- Failure codes: `disabled`/`unavailable` 503, `forbidden` 403,
  `stale` 409, `oversized` 413, `budget`/`busy` 429, `rejected` 502,
  `timeout` 504, `invalid` 400. Existing 401/403/404 handling is
  unchanged.

## Staged release (only after a separate owner deployment decision)

1. Release with AI disabled; verify health, authentication, CV
   editor, Muse and manual workflows.
2. Enable for the owner only; confirm a non-owner cannot call the
   routes (direct POST included).
3. Run one synthetic approved request before any real use.
4. Monitor only aggregate volume, failure categories, stale
   responses, latency and rejected suggestions. Disable immediately
   for data exposure, incorrect edits, altered versions, unexpected
   background calls or broken manual CV access.

## Disablement and rollback

First rollback action: set `BRAVEDUCK_CV_AI_ENABLED=0` (or unset) and
restart the affected service. Confirm zero outgoing calls and
ordinary access to accepted text: accepted edits are ordinary CV
data, there is no schema migration, version type or transcript store
to roll back, and no queued request resumes. A binary downgrade
needs a compatibility check; if storage were incompatible, pause
writes, preserve post-release data and restore the matched
binary/config/data set only with the owner's explicit recovery
decision. Back up binary, matching configuration and all tenant data
as a consistent set before upgrades, and verify restored paths never
point back at production.

## Source and licensing

Workflow guidance adapted from the ResumeSkills repository
(https://github.com/Paramchoudhary/ResumeSkills), six skills reviewed
at planning time with these individual Git blob IDs (not commit IDs):
job-description-analyzer `1993a690165675ec127b484f8219a58b500987e5`,
resume-tailor `87d31a68e1865ebb17929d2e7f08de0962f99b2e`,
resume-bullet-writer `ee1140fd79fe23170f226518ae12f6a2855c94be`,
resume-quantifier `7e6152b5f62de7ecc43d53a14c6ab9ca8b15d1f0`,
resume-ats-optimizer `3557e2145701ba3850d2c60b4f27ed0dcb7a8b06`,
resume-formatter `ae66b4dbe96bef5d0f5a9b01f8349e0a5489b53d`,
LICENSE `16aa7efa7945c9bf1cf6fb047a02782520e565c4`.
Adapted material: the six workflow shapes in the versioned system
prompt (`internal/core/cvassist/provider.go`, `cvassist-prompt-2`),
rewritten for the structured contract, accuracy rules and EN/VI UI.
No upstream skill is executed and no prompt is downloaded at
runtime. Full license: `docs/third-party-notices.md`.
