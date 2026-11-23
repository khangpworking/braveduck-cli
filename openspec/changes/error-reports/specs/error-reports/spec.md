# Spec Delta

## ADDED Requirements

### Requirement: R-ERR01 Error reports on by default
Owner choice (2026-11-23): braveduck SHALL send error reports to its Sentry project from every face (CLI, `serve`, `serve --users`, `mcp`), started once at start-up: panics (which then crash as before), board handler panics and 500 answers, and failed scheduled runs of the built-in crawlers, the TopCV sync and Jev rating, tagged with the job and the site. Expected outcomes (a source turned off or already running, no search terms, no login, an empty profile, shutting down) MUST NOT be reported. A report SHALL carry braveduck's release and whether it is a development build; board requests SHALL be traced, all of them in development builds and 1 in 10 otherwise.

#### Scenario: Crawler fails
- **WHEN** the scheduled VietnamWorks crawl fails because the site answers 503
- **THEN** a report tagged `job=crawl`, `site=vietnamworks` is sent and the crawl panel shows the failure as before

### Requirement: R-ERR02 Off switch
`BRAVEDUCK_SENTRY=off` (also `0`, `false`, `no`) or an empty `SENTRY_DSN` SHALL turn reports off entirely; a non-empty `SENTRY_DSN` SHALL send them to that project instead. The README SHALL say what is sent, what is removed and how to turn it off.

#### Scenario: Turned off
- **WHEN** the user runs `BRAVEDUCK_SENTRY=off braveduck serve` and a handler panics
- **THEN** nothing is sent to Sentry

### Requirement: R-ERR03 Scrubbed before it leaves
A report MUST NOT contain request bodies, cookies, headers or query strings, the user, an IP address or the computer's name, or local variables. Email addresses, phone numbers, coordinates, IP addresses, tokens, secrets, cookies and URL query strings SHALL be removed from messages, exception values, tags, contexts, breadcrumbs and span data; home folders in paths SHALL become `~`; text that looks like a CV, a job description or a saved session SHALL be replaced whole. Error types, stack traces (functions, files, lines) and the job and site tags SHALL be kept.

#### Scenario: Error mentions a CV path and an email
- **WHEN** an error reads "open /home/lan/.braveduck/cv.pdf for lan@example.com"
- **THEN** the report reads "open ~/.braveduck/cv.pdf for [email]"

### Requirement: R-ERR04 Session data never in a report
No report MUST contain cookie values or other session data, decision-model keys or agent keys (R-SES05, R-MCP06).

#### Scenario: Session blob in an error
- **WHEN** an error's text contains a saved session's cookies
- **THEN** the report holds "[session data removed]" in its place

### Requirement: R-ERR05 Reporting stays out of the way
Error reporting MUST NOT write to stdout (R-MCP01), MUST NOT stop braveduck from starting when Sentry is unreachable or the DSN is invalid, and SHALL wait at most 2 seconds on exit to deliver reports.

#### Scenario: MCP over stdio
- **WHEN** an agent runs `braveduck mcp` with reports on
- **THEN** stdout carries only MCP messages
