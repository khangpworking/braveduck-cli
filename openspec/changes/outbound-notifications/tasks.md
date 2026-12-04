# Tasks

## 1. OpenSpec & Store Schema

- [ ] 1.1 Author OpenSpec change proposal, delta specs, synced `openspec/specs/notifications/spec.md`, updated `R-DOC05`, and scoped `openspec/config.yaml`; verify with `openspec validate --strict` on `outbound-notifications`, `notifications`, and `profile-and-documents`.
- [ ] 1.2 Append SQLite migration #16 (`sent_closing_reminders`) and implement store queries for sent reminders and local-day job counts; verify with `go test ./internal/store/...`.

## 2. Outbound Channel Senders & SSRF Policy

- [ ] 2.1 Implement pure-Go `internal/core/notify` senders for `ntfy`, `email` (`net/smtp` + `crypto/tls`), `custom webhook`, `Zalo` (`zalo-bot` `/alerts/<route>` bridge), and `Telegram` (with message splitting and strict token redaction), plus SSRF URL policy (`CheckPublicURL` for non-owners, loopback allowed for local/`--owner`); verify with `go test ./internal/core/notify/...`.

## 3. Service, Scheduler, Hosted Isolation & REST API

- [ ] 3.1 Implement notification settings persistence and per-slot AES-256-GCM sealed credentials (`nil` preserves, `""` clears, whitespace/newlines rejected) in `internal/service`.
- [ ] 3.2 Hook daily local `HH:MM` evaluation into `RunScheduler` (respecting `s.paused()` and `notify_last_daily_date`), formatting `"<N> job found today"` and `"<N> job is nearly closed, please send cv"` alerts with `sent_closing_reminders` deduplication only after channel delivery succeeds.
- [ ] 3.3 Add hosted multi-user isolation tests verifying per-user settings, credentials, schedule, and reminder state across concurrent users; verify with `go test ./internal/service/... ./internal/hosted/...`.
- [ ] 3.4 Expose `GET /api/notifications`, `PUT /api/notifications`, and `POST /api/notifications/test`, update `tygo.yaml` + regenerate `web/src/lib/gen/`, and verify with `go test ./internal/api/...`.

## 4. Settings UI, i18n & Embedded Build

- [ ] 4.1 Add the Notifications window to Settings (`NotificationsWindow`, `WindowName`, API client, write-only secret inputs, test-send action, and `web/src/locales/vi.json` parity) and rebuild `internal/api/app/`; verify with `cd web && npm run typecheck && npm run lint && npm test && npm run build`.

## 5. End-to-End Verification & Deployment

- [ ] 5.1 Run full E2E and repository verification (`go test -race ./...` and `e2e/notifications` suite) and open PR for CI checks.
- [ ] 5.2 Squash-merge PR to `main`, rebuild `braveduck`, restart `braveduck-online.service`, and verify `127.0.0.1:8090/healthz` and service logs.
