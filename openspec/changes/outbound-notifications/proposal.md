# Proposal

## Why

Today braveduck only surfaces browser desktop notifications while the web board is open (`R-WEB09`), so users miss newly discovered jobs and approaching deadlines unless they keep the board open in a browser tab. Users want braveduck to proactively send daily outbound alerts for jobs found today and unapplied jobs closing within 7 days over their chosen external channels (`ntfy`, `email`, `custom webhook`, `Zalo`, `Telegram`), isolated per user in hosted mode.

## What Changes

- Add a new capability, `notifications`, with rules `R-NTF01` to `R-NTF14` covering five configurable outbound channels (`ntfy`, `email`, `custom webhook`, `Zalo` via `zalo-bot`, and `Telegram`), SSRF URL validation, write-only AES-256-GCM credential sealing, hosted multi-user isolation, daily minute-scheduler dispatch, `"<N> job found today"` and `"<N> job is nearly closed, please send cv"` alert messages with `sent_closing_reminders` deduplication, REST endpoints, and the Settings UI with `vi.json` parity.
- Clarify `openspec/config.yaml` and `R-DOC05` (`profile-and-documents`) so braveduck still never sends application emails to employers while user-configured outbound alert emails to the user themselves are permitted.

Out of scope: submitting job applications or sending application emails to employers (`R-APL01`, `R-DOC05`), replacing the existing client-side browser match popup switch (`R-WEB09`), or modifying the external `/home/pkhang/zalo-bot` service.

## Capabilities

### New Capabilities

- `notifications`: `R-NTF01` to `R-NTF14`.

### Modified Capabilities

- `profile-and-documents`: `R-DOC05` and Purpose (scope the email prohibition to employer application emails).

## Impact

- `openspec/config.yaml` and `openspec/specs/` (`notifications`, `profile-and-documents`)
- `internal/store`: sequential migration #16 (`sent_closing_reminders` with `ON DELETE CASCADE`) plus today-count and reminder tracking queries
- `internal/core/notify`: pure-Go (`CGO_ENABLED=0`) channel senders (`ntfy`, `email` via `net/smtp`, `custom webhook`, `Zalo` HTTP bridge, `Telegram` Bot API with token redaction) and outbound URL SSRF guard
- `internal/service`: write-only sealed credential slots, notification configuration validation, `RunScheduler` daily trigger, closing-job evaluation and deduplication
- `internal/hosted`: multi-user isolation of notification settings, sealed secrets, schedules, and sent-reminder records
- `internal/api` and `tygo.yaml`: `GET /api/notifications`, `PUT /api/notifications`, `POST /api/notifications/test`, and regenerated `web/src/lib/gen/` TypeScript DTOs
- `web/src/`: `NotificationsWindow` in Settings, `web/src/locales/vi.json` parity, Vitest tests, and rebuilt `internal/api/app/` bundle
