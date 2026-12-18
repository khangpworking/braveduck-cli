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
- R-CRW11 caps a hand-over at 200 posts. A Muse scan is now several
  hand-overs (parts of ten); totals validation bounds a scan at 100,000
  discovered, which is far above 200 submitted. The owner is asked to
  confirm whether a per-scan submitted cap should apply; until then the
  per-part cap of ten and tenant job capacity are the binding limits.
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
  server always asks for a full scan.
- Filter-change detection uses a hash of the keyword sets stored with the
  group summary; reactivation and incomplete scans force a full scan.

## Risks

- A client can lie about totals; the server validates internal
  consistency, part sizes, post identity and eligibility, but cannot
  verify upstream counts. Totals are diagnostics, never authorization.
- Scan records accumulate one small settings row per scan, like receipts;
  deleting them would break totals-once and pending-part reporting.
