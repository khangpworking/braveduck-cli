# hosted-mode Specification

## Purpose
`braveduck serve --users DIR` runs braveduck for several people: each person logs in through an outside login service and gets their own complete board with their own data. Two login setups exist: Caddy with Authelia on a server, or Cloudflare Tunnel with Cloudflare Access from someone's own computer. This spec covers what the operator configures and what changes for users on a shared server.

## Requirements

### Requirement: R-HST01 One board per user, data never shared
Each user SHALL get a data dir of their own (`DIR/<user>/`: database, profile, CVs, backups, session key) and a complete single-user braveduck over it, with its own scheduler and its own per-run API token. A user's data dir SHALL be created the first time they log in, and every user who already has one SHALL be opened at start, up to the `--max-users` limit (R-HST04), so their scheduled work runs before they visit. One user MUST NOT be able to see or change another user's data.

#### Scenario: First visit
- **WHEN** a new user logs in for the first time
- **THEN** an empty board is created for them in their own folder

### Requirement: R-HST02 braveduck does no logins itself
braveduck MUST NOT handle passwords on a shared server. With a login proxy, it SHALL trust the user named in the user header (default `Remote-User`) only on requests that also carry the proxy's secret in `X-Braveduck-Proxy-Secret`; any other request MUST get 403. The secret MUST be at least 32 characters, and the server MUST refuse to start without either a secret (`--proxy-secret-file` or `BRAVEDUCK_PROXY_SECRET`) or Cloudflare Access settings.

#### Scenario: Bypassing the proxy
- **WHEN** a request reaches braveduck's port without the proxy secret
- **THEN** it gets 403 "braveduck only answers through its login proxy"

### Requirement: R-HST03 Cloudflare Access login
With `--access-team` (an HTTPS team address) and `--access-aud`, braveduck SHALL verify each board request's Cloudflare Access token (team keys, issuer, audience, expiry) and take the lower-cased email as the user. A board request without a valid token MUST get 401, even from the same machine. Log-out SHALL default to Access's page. Machine endpoints use separate credentials (R-HST06, R-HST11, R-HST13); only R-HST13 may authorize a Muse submission to the owner board without a browser session.

#### Scenario: Local request without Access
- **WHEN** someone on the computer itself requests `/` without an Access token
- **THEN** they get 401 "not logged in"

#### Scenario: Muse key outside its route
- **WHEN** a client sends only a Muse key to a board page or to the general agent endpoint
- **THEN** the request gets 401

### Requirement: R-HST04 User names and capacity
A user name SHALL be lower-cased and MUST start with a letter or digit and contain at most 64 of letters, digits, `.`, `_`, `@` and `-`; any other name MUST get 403. The server SHALL hold at most `--max-users` boards (default 50), and a new user past that MUST get 503 saying the server has no room. When there are more user folders than the limit at start, the server SHALL still start: it SHALL open boards up to the limit (the owner's first, then the most recently used), and SHALL name every user left out in its log and in its start-up message; a left-out user gets the same 503 until the limit is raised.

Owner decision, 2026-12-02 (Q20): "more user folders than the limit: start, open users up to the limit, clearly list who was left out."

#### Scenario: Server full
- **WHEN** a 51st new user logs in on a server with the default limit
- **THEN** they get 503 and no board is created

#### Scenario: More user folders than the limit
- **WHEN** the server starts with 4 user folders and `--max-users 2`
- **THEN** it starts with 2 boards open and its log and start-up message name the 2 users left out

### Requirement: R-HST05 Proxy headers never reach a board
Before a request reaches a user's board, braveduck SHALL remove the proxy secret, the user header and the Access token, and present it to the board as a localhost request. `GET /healthz` SHALL answer without a login.

#### Scenario: Health check
- **WHEN** the proxy calls `/healthz`
- **THEN** braveduck answers `{"status":"ok"}`

### Requirement: R-HST06 Agent keys
On a shared server only, a user SHALL be able to make a key for their AI agent on their board, of the form `<user>:<random>`; braveduck MUST store only its SHA-256 hash and show the key once. A new key SHALL replace the old one, and removing it SHALL stop it working. `/mcp` SHALL skip the login service and accept only a valid agent key (401 otherwise). With `--login-users-file`, a key MUST stop working once its user is disabled or removed there. The user's scheduled work (crawls, TopCV sync, automatic rating, the expiry sweep and backups) SHALL also pause while they are disabled or removed there, and resume once they are enabled again; a users file that can't be read pauses nobody.

#### Scenario: Disabled user
- **WHEN** the operator sets `disabled: true` for a user in the users file
- **THEN** that user's agent key is refused at `/mcp` and their scheduled crawls, sweeps and backups pause

#### Scenario: Key on a laptop
- **WHEN** a user on their own computer asks for an agent key
- **THEN** it is refused, pointing them to `braveduck mcp`

### Requirement: R-HST07 Window features stay on the owner's computer
On a shared server, job-site logins, assisted apply and reading CV files by path MUST be off, since their windows or files would be on the server. `--owner` SHALL name the user whose computer it runs on (login name or email); for that user they stay on.

#### Scenario: Owner on Cloudflare mode
- **WHEN** braveduck runs with `--owner me@example.com` and that user starts a TopCV login
- **THEN** the login window opens on the computer's screen

### Requirement: R-HST08 Per-user session keys
On a shared server, each user's saved sessions and pasted decision-model keys SHALL be sealed with a key file in that user's own folder, never the OS keychain or a shared passphrase.

#### Scenario: Owner's sessions
- **WHEN** the owner logs in to TopCV on a shared server
- **THEN** the session is sealed with the owner's own key file

### Requirement: R-HST09 Shared limits
On a shared server, built-in sources MUST NOT crawl more often than every 60 minutes; at most `--max-browsers` browsers (default 2) SHALL run at once for all users, and one user at most one at a time; each board SHALL hold at most `--max-jobs-per-user` jobs (default 5000, 0 = no cap); and decision-model calls on the server's key SHALL be capped by `--jev-daily-limit` (default 50 per user per day, R-RAT11).

#### Scenario: Browser cap
- **WHEN** three users' page fetches start at once with the default cap
- **THEN** two run and the third waits for a free browser

#### Scenario: Restart
- **WHEN** the shared server restarts with many users whose crawls are due
- **THEN** each user's scheduler starts at a random point in its first minute, so the crawls don't all start at once

### Requirement: R-HST10 Browsers in a separate service
When `BRAVEDUCK_BROWSER_SERVICE` is set, every browser (page fetches, CV PDFs) SHALL run in the browser service (`braveduck browser-service`) instead of beside users' data. The browser service MUST require a key file whose key is at least 32 characters.

#### Scenario: Missing key
- **WHEN** `braveduck browser-service` starts without `--key-file`
- **THEN** it refuses to start

### Requirement: R-HST11 Facebook scanner API
With `--scanner-addr`, braveduck SHALL open the scanner API on its own listener, which MUST require `--scanner-key-file` with a key of at least 32 characters and refuse requests without it (401). The scanner SHALL be able to list every followed group once (from boards with Facebook on, group not paused), report each group's name and visibility, and hand over posts, which each follower's board filters itself (R-CRW11). Bodies are limited to 8 MB.

#### Scenario: Wrong scanner key
- **WHEN** a request to the scanner API carries a wrong key
- **THEN** it gets 401 and nothing changes

### Requirement: R-HST12 Validate Muse Facebook batches without board access

Hosted mode MAY offer a separate Streamable HTTP endpoint at `/mcp/muse`. It MUST be disabled by default and MUST require its own bearer key, an existing owner and an active login when a users file is configured. Only the key digest may be stored. The pilot MUST offer only `submit_facebook_results`. It MUST reject live delivery unless the operator enables R-HST13. The validator MUST NOT read or write a board, alter scanner status, schedule jobs or acknowledge delivery.

#### Scenario: Ordinary credentials

- **WHEN** a caller sends a board agent key to the enabled pilot, or the pilot key to /mcp
- **THEN** the server returns 401 and exposes no tools

#### Scenario: Synthetic post or heartbeat

- **WHEN** a caller sends a valid dry run for group 1092167969340374 with zero to ten posts ordered newest first in a 24-hour UTC+07:00 window
- **THEN** the tool returns the batch ID, scan completeness, validated count, dry_run true, imported zero and mark_seen false

#### Scenario: Invalid batch or live delivery

- **WHEN** a batch requests writes in validation-only mode, targets another group, repeats a post, supplies an invalid timestamp or fails to explain an incomplete scan
- **THEN** the tool rejects the batch and no job is saved

#### Scenario: Revocation

- **WHEN** the operator removes or replaces the digest or disables the owner in the configured login file
- **THEN** the next request with the former key gets 401

### Requirement: R-HST13 Owner-only Muse Facebook delivery

The operator MAY enable live delivery explicitly at `/mcp/muse`. Validation MUST remain the default. The dedicated key SHALL authorize only `submit_facebook_results` for KHU PHỐ FREELANCER on the owner board unless R-HST14 is enabled. Requests MUST NOT select a board, set visibility or update shared scanner health. Live delivery SHALL preserve R-CRW11, R-ADD07 and R-HST09.

#### Scenario: Safe default
- **WHEN** live mode is off or a request specifies a dry run
- **THEN** no job or delivery receipt is written and a live request with the mode off fails

#### Scenario: Group eligibility
- **WHEN** the board does not follow the group, the public check is missing, Facebook is off, or the group is paused
- **THEN** a new batch fails without a receipt or new jobs

#### Scenario: Batch boundaries
- **WHEN** a batch has over ten posts, repeated links, incorrect ordering, or a time outside the 24-hour UTC+07:00 window including the start and excluding the end
- **THEN** it fails without changes

#### Scenario: Receipt contents
- **WHEN** the server commits a batch
- **THEN** it returns the batch ID, scan completeness, validated and imported counts, and a status and seen flag per submitted link

#### Scenario: Incomplete scan
- **WHEN** the sender sets complete to false without a reason
- **THEN** the batch is rejected

#### Scenario: Mixed batch
- **WHEN** a batch contains a matching new post, an existing listing and a filtered post
- **THEN** only one job is added to the owner's board and the respective statuses are imported, duplicate and filtered
- **AND** only imported and duplicate items have mark_seen true

#### Scenario: Interrupted scan or empty heartbeat
- **WHEN** a valid incomplete scan reports a reason with zero posts
- **THEN** the receipt has committed true, complete false, imported zero and mark_seen false

#### Scenario: Response lost
- **WHEN** the same batch ID and payload are retried after a commit, including after restart
- **THEN** the original receipt is returned without new jobs
- **AND** changing that payload under the same ID fails

#### Scenario: Write failure
- **WHEN** the board fills before the last job can be added
- **THEN** the entire transaction rolls back and Muse can retry the original batch unchanged

### Requirement: R-HST14 Read the owner’s Facebook scan settings

With explicit `--muse-config` and live delivery, the connector SHALL expose exactly `get_facebook_config` and `submit_facebook_results`. It MUST limit configuration to the owner’s enabled, verified public groups, the five keyword lists and scan timing. Delivery MUST match the group ID in every permalink and recheck permissions at commit. The tool MUST NOT change the board settings, impersonate a user or expose jobs or credentials.

#### Scenario: Configuration changes
- **WHEN** the owner changes filters or follows a group that becomes public
- **THEN** the next configuration request reflects the settings without a restart and excludes paused, private, unavailable and unverified groups

#### Scenario: Source or schedule off
- **WHEN** the owner disables Facebook, selects a zero interval or removes all search queries
- **THEN** the tool reports disabled with no scan targets and refuses new live delivery
- **AND** identical retries of committed batches can retrieve the original receipt

#### Scenario: Independent schedules
- **WHEN** a group receives a heartbeat
- **THEN** that group's next scan follows the owner's Facebook interval, defaulting to six hours in Vietnam time
- **AND** other groups retain their own due times

#### Scenario: Wrong group
- **WHEN** a submitted link is for a different group or the target belongs only to another board
- **THEN** delivery fails without changing either board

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
