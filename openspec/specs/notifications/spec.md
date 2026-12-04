# notifications Specification

## Purpose
Built-in daily outbound job notifications over ntfy, email (SMTP), custom webhook, Zalo, and Telegram with per-user sealed credentials, SSRF protection, and closing-job reminder deduplication.

## Requirements

### Requirement: R-NTF01 Outbound notification channels
braveduck SHALL support built-in outbound job alerts over five configurable channels: ntfy, email (SMTP), custom webhook, Zalo (via the zalo-bot HTTP alert bridge), and Telegram. Any subset of channels SHALL be allowed to be enabled at once, and each enabled channel MUST validate its required fields before saving.

#### Scenario: Enable multiple channels
- **WHEN** a user enables ntfy and Telegram with valid configuration
- **THEN** both channels are saved and receive dispatched alerts

#### Scenario: Missing required field on enabled channel
- **WHEN** a user enables Telegram without `chat_id`
- **THEN** saving fails with 400 invalid input and existing settings remain unchanged

### Requirement: R-NTF02 ntfy channel delivery
When enabled, the ntfy channel SHALL send an HTTP POST with alert title, priority, and body to the configured ntfy server URL and topic using optional bearer token auth. Non-2xx responses or transport errors MUST fail delivery cleanly without exposing saved credentials.

#### Scenario: Deliver ntfy alert
- **WHEN** ntfy is enabled with server URL, topic, and bearer token
- **THEN** an HTTP POST is sent with `Authorization: Bearer <token>` and the alert title and body

#### Scenario: ntfy server returns 500
- **WHEN** the ntfy server responds with HTTP 500
- **THEN** delivery returns an error without exposing the bearer token

### Requirement: R-NTF03 Email (SMTP) channel delivery
When enabled, the email channel SHALL send user-configured alert emails using pure-Go SMTP with STARTTLS, implicit TLS, or plain local transport for testing, authenticating with username and password when set. Invalid addresses, ports, or SMTP errors MUST fail delivery cleanly.

#### Scenario: Send user alert email
- **WHEN** SMTP host, port, TLS mode, sender, and recipient are configured
- **THEN** pure-Go SMTP delivers the alert email to the user's recipient address

#### Scenario: Invalid recipient email
- **WHEN** `to` is `"not-an-email"`
- **THEN** validation refuses it as invalid input

### Requirement: R-NTF04 Custom webhook channel delivery
When enabled, the custom webhook channel SHALL send an HTTP POST JSON payload containing event metadata, alert counts, summary text, and closing-job summaries to the configured URL, with an optional sealed secret header. Non-2xx responses or transport errors MUST fail delivery cleanly.

#### Scenario: Webhook delivery with secret
- **WHEN** webhook URL and secret are configured
- **THEN** HTTP POST sends the JSON alert payload with the configured secret header and accepts 2xx responses

#### Scenario: Webhook returns 404
- **WHEN** the webhook endpoint responds with HTTP 404
- **THEN** delivery returns an error without leaking the secret

### Requirement: R-NTF05 Zalo channel delivery (zalo-bot bridge)
When enabled, the Zalo channel SHALL send an HTTP POST JSON payload `{"msg": "<text>"}` (at most 64 KiB) with `Authorization: Bearer <token>` to the configured zalo-bot `/alerts/<route>` endpoint. Non-2xx responses (400, 401, 404, 413, 502, 503) and network errors MUST fail delivery cleanly.

#### Scenario: Deliver via zalo-bot bridge
- **WHEN** Zalo endpoint `.../alerts/kuma` and bearer token are configured
- **THEN** POST sends `{"msg": "..."}` with `Authorization: Bearer <token>` and accepts `200 {"ok": true}`

#### Scenario: Zalo account not logged in
- **WHEN** `zalo-bot` responds 503 `"Zalo account is not logged in"`
- **THEN** delivery returns an error and the scheduler continues running

### Requirement: R-NTF06 Telegram channel delivery and token redaction
When enabled, the Telegram channel SHALL send alerts to the configured chat_id via the Telegram Bot API sendMessage endpoint, splitting messages over 4096 characters. Any returned, logged, or error-reported failure MUST redact the bot token from URLs and error text.

#### Scenario: Split long Telegram message
- **WHEN** an alert exceeds 4096 characters
- **THEN** Telegram sends multiple sequential `sendMessage` requests each within 4096 characters

#### Scenario: Token redaction on network error
- **WHEN** the Telegram HTTP request fails with a `*url.Error` containing `bot<token>`
- **THEN** the returned error and logs contain `[redacted]` in place of the token

### Requirement: R-NTF07 Outbound URL SSRF policy
Outbound HTTP channels (ntfy, custom webhook, Zalo, Telegram) MUST reject non-HTTP(S) schemes and validate destination URLs against SSRF at save and dial time. Hosted non-owner users MUST only reach public unicast addresses; local single-user boards and the hosted owner SHALL be permitted to reach loopback addresses.

#### Scenario: Hosted non-owner targets loopback
- **WHEN** a hosted non-owner configures `http://127.0.0.1:8790/alerts/kuma`
- **THEN** it is refused at save and dial time as a non-public address

#### Scenario: Local or owner targets local zalo-bot
- **WHEN** a local board or hosted `--owner` configures `http://127.0.0.1:8790/alerts/kuma`
- **THEN** the loopback URL is permitted while private non-loopback LAN and metadata IPs remain blocked

### Requirement: R-NTF08 Write-only sealed credentials
Channel secrets (ntfy token, SMTP password, webhook secret, Zalo token, Telegram bot token) MUST be sealed with AES-256-GCM bound to per-slot AAD in settings and MUST never be returned, logged, or shown again. Updates MUST keep a nil secret, clear on empty string, and refuse whitespace or line breaks.

#### Scenario: Read settings after saving secret
- **WHEN** a user saves a Telegram bot token and calls `GET /api/notifications`
- **THEN** the response sets `bot_token_saved: true` and contains no token text

#### Scenario: Preserve or clear secret
- **WHEN** an update sends `nil` for a secret, `""` for another, and `"bad token"` for a third
- **THEN** `nil` keeps the existing secret, `""` deletes it, and `"bad token"` is refused with 400

### Requirement: R-NTF09 Hosted multi-user isolation
On a shared server (braveduck serve --users), notification settings, sealed credentials, daily schedule state, sent-reminder records, and alert deliveries MUST be isolated per user via each user's database and session.key file. One user's config or delivery failure MUST never affect another.

#### Scenario: Separate users on shared server
- **WHEN** user Alice configures Telegram and user Bob configures ntfy
- **THEN** Alice's alerts never read Bob's credentials or send to Bob's channels

#### Scenario: Disabled user paused
- **WHEN** Alice is disabled in `--login-users-file`
- **THEN** Alice's daily alert scheduler skips ticks while Bob's continues normally

### Requirement: R-NTF10 Daily schedule trigger
While the board runs, the minute scheduler SHALL check notifications on each tick, skipping paused hosted users. When daily alerts and at least one channel are enabled, it SHALL fire once per local calendar day once local time reaches or passes the configured HH:MM, recording the local date.

#### Scenario: Fires once after configured HH:MM
- **WHEN** schedule is `09:00` and local clock ticks `09:00` then `09:01`
- **THEN** daily notifications run once at `09:00` and skip `09:01` on the same local date

#### Scenario: Restart later same day
- **WHEN** the board restarts at `14:00` after `09:00` already ran today
- **THEN** persisted `last_daily_alert_date` prevents duplicate alerts today

### Requirement: R-NTF11 Daily found-today and closing-soon alert messages
On a daily trigger, braveduck SHALL count jobs saved in the current local day and query Saved or Waiting jobs closing in 0 to 7 days (optionally filtered to A or B ratings). It SHALL dispatch "<N> job found today" when N > 0 and "<N> job is nearly closed, please send cv" when unreminded closing jobs > 0.

#### Scenario: Both alerts fire
- **WHEN** 3 jobs were saved today and 2 unreminded Saved jobs close within 7 days
- **THEN** enabled channels receive `"3 job found today"` and `"2 job is nearly closed, please send cv"` with job details

#### Scenario: Excludes applied and out-of-window jobs
- **WHEN** a job is in Applied, closes in 8 days, or closed yesterday
- **THEN** it is excluded from the closing alert

#### Scenario: Nothing to alert
- **WHEN** 0 jobs were saved today and 0 unreminded closing jobs qualify
- **THEN** no alert message is dispatched

### Requirement: R-NTF12 Closing-job reminder deduplication
braveduck SHALL record each reminded closing job's ID in sent_closing_reminders only after delivery succeeds to at least one enabled channel. Subsequent daily triggers MUST exclude recorded jobs so each qualifying job is reminded at most once.

#### Scenario: Reminded at most once
- **WHEN** job 42 triggers a closing reminder today and succeeds
- **THEN** tomorrow's daily trigger skips job 42 even while it remains within 7 days of closing

#### Scenario: Delivery failure preserves retry
- **WHEN** all enabled channels fail while sending job 42's closing alert
- **THEN** job 42 is not recorded in `sent_closing_reminders` and remains eligible on the next run

### Requirement: R-NTF13 Notification REST API
braveduck SHALL expose GET /api/notifications, PUT /api/notifications, and POST /api/notifications/test behind the board API bearer token. GET/PUT SHALL return settings with Saved booleans and no secrets, return 400 on invalid input, and test-send SHALL return 502 on channel delivery failure.

#### Scenario: Unauthorized request
- **WHEN** a client calls `GET /api/notifications` without the bearer token
- **THEN** it receives HTTP 401

#### Scenario: Test-send delivery failure
- **WHEN** `POST /api/notifications/test` fails to deliver to the target channel
- **THEN** it returns HTTP 502 with a redacted error message

### Requirement: R-NTF14 Notification Settings UI and translations
The web board Settings SHALL provide a Notifications window to configure daily schedule time, optional A/B closing filter, all five channels, write-only secret inputs, and a test-send action. Every English UI string SHALL have a Vietnamese translation in web/src/locales/vi.json.

#### Scenario: Configure and test in Settings
- **WHEN** a user opens Settings -> Notifications, configures schedule and a channel, and clicks Test
- **THEN** settings save via `PUT /api/notifications` and test-send invokes `POST /api/notifications/test`

#### Scenario: Vietnamese translation parity
- **WHEN** the frontend test suite runs `i18n.test.ts`
- **THEN** every English notification UI key has a matching translation in `web/src/locales/vi.json`
