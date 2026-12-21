# Tasks

## 1. Local delivery candidate

- [x] 1.1 Add the opt-in owner-only handler and document the flag. Verify default refusal, live tool discovery and two isolated boards with the hosted Muse tests.
- [x] 1.2 Reuse Facebook intake and eligibility checks. Verify negative filters, accent matching, scanner duplicates, paused groups and missing public verification in the service tests.
- [x] 1.3 Commit receipts with jobs and document seen semantics in the design. Verify rollback, replay after restart, concurrent retries and conflict rejection with the service Muse tests.
- [x] 1.4 Run go test ./..., go vet ./... and race tests for the affected packages. Require successful exits.

## 2. Approval and rollout

- [x] 2.1 Obtain an owner decision on R-HST03 and R-HST13. Reconcile the pilot draft R-HST12 with the agreed scope and validate both proposals.
- [x] 2.2 Confirm Muse can consume individual results in a mixed receipt. Verify its plan preserves pending batches on a lost response and skips seen updates for filtered posts.
- [x] 2.3 After authorization, follow group 1092167969340374 on the owner board. Verify public status, the enabled source, search terms and no duplicate group alias.
- [x] 2.4 After deployment approval, back up both boards and configuration, deploy with the live flag and verify the HTTPS tool description and unauthorized challenge.
- [ ] 2.5 Verify a real delivery and replay with Muse. Check that job count is stable after retry, no other board changed, and the schedule remains off until separately approved.

## 3. Settings integration

- [x] 3.1 Test owner-only config discovery, multiple followed groups, filters, independent due times, off state and stale submissions.
- [x] 3.2 Verify that the English and Vietnamese job source controls update the MCP response using an isolated browser test.
- [x] 3.3 Enable the configuration flag and verify the two tools and eligible groups over production HTTPS.
- [x] 3.4 Confirm that Muse polls configuration, honors due flags and preserves existing seen and pending data.


## Evidence at archive on 2026-12-21

Muse confirmed it keeps the pending payload and processes each committed
result separately. A live nonempty replay on 2026-12-19 returned identical
receipts with four filtered posts and no new seen entries. Scheduling was
authorized separately. Isolated checks covered mixed receipts, one new
job, replay across restart and an unchanged second board. Task 2.5 stays
open for evidence of a real import and replay with the same board checks.
