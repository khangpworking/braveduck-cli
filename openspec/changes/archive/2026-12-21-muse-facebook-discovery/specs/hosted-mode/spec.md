# Spec Delta

## ADDED Requirements

### Requirement: R-HST15 Muse scan reporting and split delivery

Configured Muse delivery SHALL accept optional `scan_stats` (scan ID,
part index/count, mode, actual lower bound for incremental scans, and
discovered/recruitment/already-seen totals). Omitting it SHALL keep the
legacy payload, digest and receipt replay unchanged. Coverage SHALL
advance only when every part of a complete scan commits and its range
reaches the previous coverage end.

#### Scenario: Split scan delivered out of order

- **WHEN** a 23-post complete scan (30 discovered, 25 recruitment, 2
  already seen) arrives as parts 3, 1, a replay of 1, and after a restart
  part 2
- **THEN** exactly 23 outcomes are recorded, totals count once, coverage
  advances only after part 2, and replays return identical receipts
- **AND** a complete scan submits exactly recruitment minus already_seen
  posts across parts of at most ten, with one empty part when nothing is
  submitted

#### Scenario: Missing or conflicting part

- **WHEN** one part of a scan never arrives
- **THEN** the group shows pending, then overdue after the grace period,
  and coverage does not advance
- **WHEN** a part index is reused with different posts, a post ID repeats
  across parts, or metadata drifts between parts
- **THEN** the delivery fails without side effects

#### Scenario: Old client and incomplete scan

- **WHEN** a payload without `scan_stats` is replayed after the upgrade
- **THEN** it hashes to its original digest, returns its original
  receipt, and coverage stays unknown until a full reported scan
- **WHEN** an incomplete scan reports a reason with partial results
- **THEN** its attempt consumes the scheduled slot, coverage does not
  advance, and eligibility and filters were still re-enforced at import,
  with filtered posts staying eligible for later evaluation

### Requirement: R-HST16 Incremental scan hints behind a rollout switch

Incremental Facebook scanning SHALL be off unless the operator enables a
server-side switch, invisible in user settings. Configuration MAY then
carry per-group `scan_mode`/`scan_from` hints; the shared interval,
24-hour lookback and envelope MUST NOT change.

#### Scenario: Switch off or coverage unproven

- **WHEN** the switch is off, or a group lacks proven coverage, or it is
  the group's first use, reactivation, a filter change, an incomplete or
  pending scan, or a coverage gap beyond 24 hours
- **THEN** the group is asked for a full scan

#### Scenario: Incremental scan and daily reconciliation

- **WHEN** incremental mode is on and coverage is proven
- **THEN** the scan starts at the later of the window start and the
  coverage end minus 30 minutes, records its actual lower bound, and
  advances coverage only when that bound reaches the previous coverage
  end
- **AND** the first scan of each Vietnam calendar day is a full
  reconciliation at an existing shared slot

#### Scenario: Ordering, unknown history and safe failure categories

- **WHEN** an older delivery (either format) arrives after a newer outcome,
  including equal window ends
- **THEN** its receipt and eligible posts commit, but the newer outcome,
  streak, pending fields and filter metadata are not rewound; a newer
  legacy report is not masked by a pending multipart scan
- **WHEN** only a pre-upgrade attempt cursor exists
- **THEN** the group shows history unknown with its due time preserved and
  counts unavailable, not a verified failure with zero counts
- **WHEN** an incomplete scan reports free-text failure detail
- **THEN** only a safe failure category is stored and shown, localized,
  with a generic fallback; raw text appears in no telemetry, receipt, API
  response or log, and the input digest still identifies retries
- **WHEN** a scan submits more than 200 posts across parts of ten
- **THEN** every part commits without aggregate truncation, each part
  being one hand-over under R-CRW11 (interpretation for owner
  confirmation)

#### Scenario: Gap, switch-off start and filter drift earn no credit

- **WHEN** an incremental scan starts after a gap, with a shortened
  overlap, before the daily full reconciliation, beyond the lookback, or
  while the rollout switch is off
- **THEN** its posts commit but it is recorded incomplete, coverage and
  last success do not advance, the failure streak is not reset, and a
  full scan is required next; identical committed retries still replay,
  and a multipart scan started while the switch was on may finish during
  rollback
- **WHEN** filters change between parts of a scan
- **THEN** a full scan under stable filters is required before incremental
  scanning resumes, and a late part never clears that requirement
- **WHEN** a submitted post lies outside the actual scanned interval
  `[scan_from, to)`, or `scan_from` lies outside the envelope
- **THEN** dry and live validation both reject it; the lower bound is
  inclusive and the upper exclusive
