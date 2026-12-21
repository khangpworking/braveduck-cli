# Tasks

## 1. Scan reporting and reliable delivery

- [x] 1.1 Optional `scan_stats` in schema and Go types; old payloads hash
  and replay identically (hosted digest test).
- [x] 1.2 Split batches, out-of-order parts, conflicting-part and
  repeated-post rejection, totals counted once, pending/overdue parts.
- [x] 1.3 Attempt vs coverage cursors; incomplete attempts consume their
  slot without advancing coverage; legacy coverage unknown.
- [x] 1.4 Regression tests: 0/1/10/23 posts (parts 3,1,replay,restart,2),
  missing part, changed digest, invalid totals, rollback, concurrent
  duplicate, eligibility, two boards, tenant capacity.

## 2. Board status

- [x] 2.1 Owner-only `muse` status on `GET /api/facebook-groups`.
- [x] 2.2 Group-list UI: states, last success, next due, new jobs, funnel,
  failure reason/streak, EN/VI, readable at 375px.

## 3. Relevance in BraveDuck

- [x] 3.1 Config filters kept for compatibility; eligibility re-enforced
  at import; filtered stays eligible and passes after a filter change.
- [x] 3.2 Vietnamese / irrelevant / duplicate produce distinct outcomes.

## 4. Incremental scanning

- [x] 4.1 `--muse-incremental` rollout switch, `scan_mode`/`scan_from`
  hints, daily full reconciliation, 30-minute overlap, coverage validation.
- [x] 4.2 Synthetic page-request comparison (full vs incremental, late
  posts, edits, overlapping pages, boundaries, unordered feed).

## 5. Docs and handoff

- [x] 5.1 Contract fixtures, operator runbook, owner-forwardable message
  checked against the implemented contract.
- [x] 5.2 Owner reviewed the per-delivery interpretation of R-CRW11 and
  authorized rollout. Archive the pilot and delivery rules in order
  before R-HST15 and R-HST16.
- [ ] 5.3 Rollout per runbook gates; watcher retirement separately.

## 6. Owner review of da561d4 (seven regression checks)

- [x] 6.1 Pre-upgrade groups show history unknown, not failed/zero counts.
- [x] 6.2 One deterministic ordering rule for legacy and reported scans.
- [x] 6.3 Safe failure categories; raw reason text dropped everywhere.
- [x] 6.4 Gap/shortened-overlap/rollover/beyond-lookback recorded
  incomplete with full recovery (short-overlap test reconciled with
  R-HST16 and documented).
- [x] 6.5 Rollout switch gates new incremental starts server-side;
  committed retries and already-started multipart recovery defined.
- [x] 6.6 Filter generation at scan start; drift requires stable full.
- [x] 6.7 Validator enforces the actual `[scan_from, to)` interval.
- [x] 6.8 R-CRW11 interpretation documented for owner confirmation;
  201 submissions across 21 parts tested without truncation.


## Operator follow-up at archive on 2026-12-21

The owner board uses Muse for scheduled discovery with the shared
Facebook interval. The watcher still verifies visibility and handles
manual reads. Incremental scanning remains off. Task 5.3 keeps the
remaining operational checks in docs/facebook-discovery-runbook.md open.
This archive does not retire the watcher or enable incremental scans.
