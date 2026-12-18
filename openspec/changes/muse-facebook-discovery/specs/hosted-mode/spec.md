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
