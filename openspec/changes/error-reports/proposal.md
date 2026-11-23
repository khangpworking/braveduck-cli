# Proposal

## Why

When braveduck breaks on a user's machine (a crash, a crawler that stops
finding jobs after a site changes, a TopCV sync that fails), the developer
only hears about it if the user reports it. The owner approved (2026-11-23)
sending error reports to Sentry: always on, with an off switch, and with
strong scrubbing of personal data, since braveduck holds CVs, job-site logins
and sealed sessions.

## What Changes

- A new capability, `error-reports`, with rules R-ERR01 to R-ERR05: what is
  reported, the off switch, what is scrubbed before a report leaves the
  machine, and that reporting never writes to stdout or stops braveduck.
- Every face (CLI, `serve`, `serve --users`, `mcp`) starts reporting once at
  start-up; panics are reported and then crash as before.
- The board's HTTP handler reports handler panics and 500 answers, and
  traces requests (all of them in development builds, 1 in 10 otherwise).
- Failed scheduled runs (built-in crawlers, the TopCV sync, Jev rating) are
  reported with `job` and `site` tags. What the runs do is unchanged.
- The README says what is sent, what is removed and how to turn it off, and
  no longer says nothing leaves the machine.

Out of scope: the board's front end (`web/`), error reports from the PDF
reader child process, MCP tool errors (they are answered to the agent), and
CLI usage errors (they are the user's to read).

## Capabilities

### New Capabilities

- `error-reports`: R-ERR01 to R-ERR05.

### Modified Capabilities

None. R-MCP01 (nothing but MCP on stdout) and R-SES05 (session data never
leaves the vault) hold as they are; R-ERR04 and R-ERR05 restate them for
reports.

## Impact

- New dependency: `github.com/getsentry/sentry-go` v0.50.0 (pure Go, needs
  Go 1.25, so R-DAT07 holds).
- New package `internal/core/errreport` (init, scrubbing, tests);
  `cmd/braveduck` (init, release and environment from the build info);
  `internal/api` (500s), `internal/service` (scheduled runs),
  `internal/hosted` (scheduler panics).
- Network: reports go to Sentry's ingest host (`*.ingest.de.sentry.io`).
