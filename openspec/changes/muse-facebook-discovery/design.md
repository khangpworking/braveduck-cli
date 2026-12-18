# Design

## Context

Configured Muse delivery (R-HST14 draft) already commits jobs and a
receipt atomically, but carries no scan totals, caps a scan at one batch of
ten, and sets `muse.last_scan.<group>` for incomplete deliveries too.
Approved rules checked: R-CRW02-04, R-CRW08-12, R-ADD04/07/08,
R-HST01/03/06/09/11, R-MCP07, plus drafts
`openspec/changes/muse-facebook-{pilot,delivery}/`.

## Rule mismatches found (for owner decision, not silently changed)

- R-HST12, R-HST13 and R-HST14 exist only in unarchived draft changes;
  `openspec/specs/hosted-mode/spec.md` ends at R-HST11. This change adds
  R-HST15/16 on top and asks the owner to archive the drafts in order.
- R-CRW11 caps a hand-over at 200 posts. Interpretation implemented for
  owner confirmation (owner review of da561d4): each separately committed
  MCP delivery is one hand-over, at most ten posts per Muse part, and
  there is no 200-post aggregate scan cutoff (tested with 201 submissions
  across 21 parts, none truncated); the per-part cap of ten and tenant
  job capacity are the binding limits, and the legacy `MaxGroupPosts`
  path is unchanged. If a scan-wide cap is wanted instead, it needs an
  explicit rule and a resumable overflow protocol first.
- R-CRW04 lists schedule defaults but not the Facebook external-tool
  default of 360 minutes (bounds 5-1440, 0 = off already match the
  external-tool minimum). No behavior change; wording only.
- R-CRW08/R-CRW09 cover external-tool run reports and the crawl status
  panel. Muse scan status is separate per-group state (R-CRW13), not a
  crawl report, and is not coupled to legacy scanner health.
- The delivery draft's "Independent schedules" scenario name predates the
  shared-interval decision; the implemented behavior is one shared
  interval with per-group due times, as the plan fixes.

## Decisions

- State lives in the owner board's settings table (scan record, bounded
  group summary, coverage and last-full cursors), written inside the
  existing delivery transaction via a merge callback, so jobs, receipt,
  part state and coverage are atomic and cross-process safe. No migration,
  no post text in telemetry, no scanning historical receipts per poll.
- Attempt cursor (`muse.last_scan.*`, existing) drives due times; coverage
  cursor is separate and only complete, fully-parted, range-validated
  scans advance it. Legacy deliveries never advance coverage.
- Incremental mode is a server flag, default off. Config hints are
  optional fields old clients may ignore; without proven coverage the
  server always asks for a full scan. The switch also gates new
  incremental starts server-side at delivery: a fresh incremental scan
  while off commits its posts but earns no coverage or success credit.
  Identical committed retries replay regardless; a multipart scan started
  while on may finish during rollback, one started while off stays
  invalid until a full scan recovers.
- Coverage credit is judged at scan start: switch on, proven coverage
  within the lookback, daily full reconciliation done, no recovery
  outstanding, filters matching the last stable full scan, and the actual
  lower bound reaching the previous coverage end minus the full
  30-minute overlap. Anything else (gap, shortened overlap, rollover,
  beyond-lookback, drift) is recorded incomplete with a full scan
  required. This reconciles the earlier shortened-overlap behaviour with
  R-HST16 in favour of the whole overlap.
- Health ordering is one deterministic rule for legacy and reported
  deliveries: greatest `(window end, scan_id, batch_id)` wins. Older
  deliveries commit posts and receipts without rewinding newer health.
- Filter-change detection stores the filter generation at scan start; any
  drift requires a stable full reconciliation, a late part can re-impose
  but never clear that, and only a stable full scan stamps the new
  generation. Reactivation and incomplete scans likewise force full.
- Failure reasons are classified into safe categories at the boundary and
  raw text dropped (never persisted, returned or logged); the input
  digest is preserved for retry identity.
- A pre-upgrade attempt cursor without a summary is unknown history, not
  a verified failure; unsupported counts are absent, never zero.

## Risks

- A client can lie about totals; the server validates internal
  consistency, part sizes, post identity and eligibility, but cannot
  verify upstream counts. Totals are diagnostics, never authorization.
- Scan records accumulate one small settings row per scan, like receipts;
  deleting them would break totals-once and pending-part reporting.
