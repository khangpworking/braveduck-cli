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
- [ ] 5.2 Owner review of this change (including R-CRW11 cap question and
  archiving R-HST12-14 drafts) before any deploy.
- [ ] 5.3 Rollout per runbook gates; watcher retirement separately.
