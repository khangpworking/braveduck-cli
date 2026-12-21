# Proposal

## Why

Empty Muse heartbeats cannot distinguish a quiet group from upstream
filtering or deduplication, a scan with more than ten new posts has no
split-batch protocol, and a failed attempt currently advances the same
cursor a successful scan does. The owner also cannot see, per group, why a
scan produced no new jobs.

## What Changes

- Optional `scan_stats` on the configured multi-group delivery contract:
  stable `scan_id`, part index/count, mode, actual `scan_from`, and
  discovered/recruitment/already-seen totals counted once per scan.
  Old clients keep working: omitted `scan_stats` hashes and replays exactly
  as before. The single-group pilot contract is unchanged.
- Split batches of at most ten posts, out-of-order parts, pending/overdue
  missing parts, and attempt-vs-coverage cursor separation. Coverage
  advances only when every part of a complete scan commits and the scanned
  range reaches the previous coverage end.
- Owner-only scan status in the existing Facebook group list
  (`GET /api/facebook-groups` extension), EN/VI, with funnel counts,
  failure reason and consecutive failures, and a 15-minute overdue grace.
- Relevance filtering stays in BraveDuck: config filter fields are kept
  for compatibility, eligibility and filters are re-enforced at import,
  and filtered posts stay eligible after a filter change.
- Incremental scanning behind a server-side rollout switch
  (`--muse-incremental`, off by default, invisible in settings) with
  optional `scan_mode`/`scan_from` config hints, daily full reconciliation,
  30-minute overlap, and full-scan fallback whenever coverage is unproven.
- Legacy watcher retirement is out of scope; its gates are documented in
  `docs/facebook-discovery-runbook.md` for a separate owner decision.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `hosted-mode`: adds R-HST15 (scan reporting and split delivery) and
  R-HST16 (incremental scan hints behind a rollout switch). R-HST12/13/14
  from the pilot/delivery drafts are still unarchived; this change does
  not renumber or silently amend them.
- `job-discovery`: adds R-CRW13 (per-group Muse scan status on the board).
  R-CRW02-04, R-CRW08-12 are preserved; see design.md for the R-CRW11
  per-hand-over cap clarification the owner is asked to confirm.

## Impact

Hosted MCP handler and schema, Facebook intake service, delivery
transaction (settings-table state only, no schema migration), board group
list and translations. No production change, push, merge, deploy or CI in
this branch; rollout follows the runbook gates.
