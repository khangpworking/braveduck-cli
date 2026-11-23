# Tasks

- [x] Add `github.com/getsentry/sentry-go` (v0.50.0, Go 1.25) and `internal/core/errreport`: init, off switch, DataCollection off, fixed server name, no stdout.
- [x] Scrubber for events, transactions and breadcrumbs, with a unit test per rule and one through the real SDK.
- [x] Start reporting in `cmd/braveduck` for every face; release and environment from the build info; flush on exit; report panics and crash as before.
- [x] Wrap the board's handler (single-user and shared server) with `sentryhttp`; report 500 answers.
- [x] Report failed scheduled runs (crawlers, TopCV sync, Jev rating) with job and site tags.
- [x] README: what is sent, what is removed, how to turn it off.
- [x] Verified with a temporary panicking route against the real Sentry project; the route was removed.
- [ ] Owner: turn on "Prevent Storing of IP Addresses" in the Sentry project's Security & Privacy settings (Sentry derives a location from the sending address).
- [ ] Move R-ERR01 to R-ERR05 into `openspec/specs/error-reports/spec.md` when the change is archived.
