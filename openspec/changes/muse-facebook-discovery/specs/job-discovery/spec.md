# Spec Delta

## ADDED Requirements

### Requirement: R-CRW13 Per-group Muse scan status

On the configured owner's board, the Facebook group list SHALL show each
group's Muse scan state, last successful scan, next due, new jobs, funnel
counts and failure streak. Other boards and the legacy scanner status
MUST NOT gain or share this status, and no new dashboard or schedule
controls are added.

#### Scenario: Quiet group explained

- **WHEN** a complete scan discovers 12 posts, 10 recruitment, all 10
  already seen
- **THEN** the group shows completed/all-seen with the funnel
  discovered → recruitment → already seen → submitted → imported /
  duplicate / filtered, instead of an unexplained empty heartbeat
- **AND** states distinguish never reported, history unknown, disabled, paused, pending,
  overdue, incomplete, no recruitment, all seen, all filtered, all
  duplicate and imported, in English and Vietnamese

#### Scenario: Overdue and unavailable counts

- **WHEN** the shared due time plus a 15-minute grace period passes with
  no new report, or a pending scan exceeds the grace period
- **THEN** the group shows overdue with the localized safe failure
  category (never raw client error text) and consecutive failure count
- **AND** missing historical counts show as unavailable, not zero, and
  incremental counts are labelled as covering the scanned range

#### Scenario: Other board

- **WHEN** a non-owner board lists its Facebook groups
- **THEN** no Muse scan status is present

#### Scenario: Explain the first filter that excluded each post

- **WHEN** a new Muse report contains filtered recruitment posts
- **THEN** each filtered result identifies its first failed check in the existing order of search terms, required title, excluded title, excluded content and excluded company
- **AND** the owner's group status counts each post once across all received parts, including after retry, with no matched keyword or post text in the breakdown
- **AND** older filtered results without a recorded reason remain unclassified and the board shows the unavailable count
- **AND** imported and duplicate posts have no filter reason, and filtered posts remain eligible for later scans
