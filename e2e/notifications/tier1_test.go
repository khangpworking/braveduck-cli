//go:build e2e

package notifications_e2e

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// --- F1: Notification Settings CRUD & AES-256-GCM Sealed Storage (5 tests) ---

func TestTier1_F1_DefaultNotificationSettings(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	got := srv.client.GetNotifications(t)

	if got.Enabled {
		t.Fatalf("expected default enabled=false, got true")
	}
	if got.Ntfy.TokenSaved || got.Email.PasswordSaved || got.Webhook.SecretSaved || got.Zalo.TokenSaved || got.Telegram.BotTokenSaved {
		t.Fatalf("expected all *_saved flags false on fresh DB, got %+v", got)
	}
	if got.ScheduleTime != "" {
		if _, err := time.Parse("15:04", got.ScheduleTime); err != nil {
			t.Fatalf("default schedule_time %q is not valid HH:MM: %v", got.ScheduleTime, err)
		}
	}
}

func TestTier1_F1_SaveAndReadAllChannelConfigs(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	const (
		ntfyTok = "ntfy-tok-alpha-91"
		smtpPwd = "smtp-pass-beta-92"
		hookSec = "webhook-sec-gamma-93"
		zaloTok = "zalo-tok-delta-94"
		tgTok   = "123456:tg-secret-epsilon-95"
	)

	upd := NotificationUpdate{
		Enabled:       boolPtr(true),
		ScheduleTime:  strPtr("08:30"),
		ClosingOnlyAB: boolPtr(true),
		Ntfy: &NtfyUpdate{
			Enabled:  boolPtr(true),
			URL:      strPtr("http://127.0.0.1:8088"),
			Topic:    strPtr("braveduck-jobs"),
			Priority: strPtr("high"),
			Token:    strPtr(ntfyTok),
		},
		Email: &EmailUpdate{
			Enabled:  boolPtr(true),
			Host:     strPtr("127.0.0.1"),
			Port:     intPtr(2525),
			TLSMode:  strPtr("none"),
			Username: strPtr("mailer@example.com"),
			Password: strPtr(smtpPwd),
			From:     strPtr("alerts@example.com"),
			To:       strPtr("user@example.com"),
		},
		Webhook: &WebhookUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr("http://127.0.0.1:8089/hook"),
			Secret:  strPtr(hookSec),
		},
		Zalo: &ZaloUpdate{
			Enabled:     boolPtr(true),
			EndpointURL: strPtr("http://127.0.0.1:8790/alerts/kuma"),
			Token:       strPtr(zaloTok),
		},
		Telegram: &TelegramUpdate{
			Enabled:  boolPtr(true),
			ChatID:   strPtr("987654321"),
			APIBase:  strPtr("http://127.0.0.1:8099"),
			BotToken: strPtr(tgTok),
		},
	}

	code, putCfg, putRaw := srv.client.PutNotifications(t, upd)
	if code != http.StatusOK {
		t.Fatalf("PUT /api/notifications = %d: %s", code, string(putRaw))
	}
	assertNoSecretLeak(t, "PUT /api/notifications", string(putRaw), ntfyTok, smtpPwd, hookSec, zaloTok, tgTok)

	_, _, getRaw, err := srv.client.DoRaw(http.MethodGet, "/api/notifications", nil, nil)
	if err != nil {
		t.Fatalf("GET /api/notifications: %v", err)
	}
	assertNoSecretLeak(t, "GET /api/notifications", string(getRaw), ntfyTok, smtpPwd, hookSec, zaloTok, tgTok)

	var got NotificationSettings
	if err := json.Unmarshal(getRaw, &got); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	if !got.Enabled || got.ScheduleTime != "08:30" || !got.ClosingOnlyAB {
		t.Fatalf("top-level mismatch: %+v (put=%+v)", got, putCfg)
	}
	if !got.Ntfy.TokenSaved || !got.Email.PasswordSaved || !got.Webhook.SecretSaved || !got.Zalo.TokenSaved || !got.Telegram.BotTokenSaved {
		t.Fatalf("expected all *_saved flags true, got %+v", got)
	}
	if got.Ntfy.Topic != "braveduck-jobs" || got.Email.To != "user@example.com" || got.Zalo.EndpointURL != "http://127.0.0.1:8790/alerts/kuma" || got.Telegram.ChatID != "987654321" {
		t.Fatalf("non-secret fields mismatch: %+v", got)
	}
}

func TestTier1_F1_SealedCiphertextInSQLiteSettings(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	secrets := map[string]string{
		"notify_ntfy_token":     "ntfy-seal-secret-111",
		"notify_smtp_pass":      "smtp-seal-secret-222",
		"notify_webhook_secret": "hook-seal-secret-333",
		"notify_zalo_token":     "zalo-seal-secret-444",
		"notify_telegram_token": "111222:tg-seal-secret-555",
	}

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr("09:00"),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8081"), Topic: strPtr("t"), Token: strPtr(secrets["notify_ntfy_token"])},
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr("127.0.0.1"), Port: intPtr(2525), TLSMode: strPtr("none"), From: strPtr("a@b.com"), To: strPtr("c@d.com"), Password: strPtr(secrets["notify_smtp_pass"])},
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8082/h"), Secret: strPtr(secrets["notify_webhook_secret"])},
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr("http://127.0.0.1:8790/alerts/kuma"), Token: strPtr(secrets["notify_zalo_token"])},
		Telegram:     &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("1001"), BotToken: strPtr(secrets["notify_telegram_token"])},
	})

	for key, plain := range secrets {
		assertSealedHexSecret(t, srv.opts.DBPath, key, plain)
	}
	// Confirm plaintext secrets do not appear anywhere in the entire settings table.
	all := listAllSettings(t, srv.opts.DBPath)
	for k, v := range all {
		for _, plain := range secrets {
			if strings.Contains(v, plain) {
				t.Fatalf("settings[%q] leaked plaintext secret %q", k, plain)
			}
		}
	}
}

func TestTier1_F1_NilPreservesAndEmptyClearsSecret(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr("09:00"),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8081"), Topic: strPtr("t"), Token: strPtr("keep-me-token")},
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8082/w"), Secret: strPtr("clear-me-secret")},
	})

	beforeBlob := assertSealedHexSecret(t, srv.opts.DBPath, "notify_ntfy_token", "keep-me-token")

	// nil (omitted) for ntfy.token keeps ciphertext; "" for webhook.secret clears it.
	after := srv.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy:    &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8081"), Topic: strPtr("t2"), Token: nil},
		Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8082/w"), Secret: strPtr("")},
	})

	if !after.Ntfy.TokenSaved {
		t.Fatalf("expected ntfy.token_saved=true when token is nil")
	}
	if after.Webhook.SecretSaved {
		t.Fatalf("expected webhook.secret_saved=false when secret is empty string")
	}
	afterBlob, ok := getSetting(t, srv.opts.DBPath, "notify_ntfy_token")
	if !ok || afterBlob != beforeBlob {
		t.Fatalf("expected ntfy sealed blob preserved across nil update: before=%q after=%q", beforeBlob, afterBlob)
	}
	if cleared, ok := getSetting(t, srv.opts.DBPath, "notify_webhook_secret"); ok && cleared != "" {
		t.Fatalf("expected webhook sealed blob cleared, got %q", cleared)
	}
}

func TestTier1_F1_SettingsPersistAcrossRestart(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")
	ntfyMock := newMockHTTPChannel(t)

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr("07:45"),
		Ntfy: &NtfyUpdate{
			Enabled:  boolPtr(true),
			URL:      strPtr(ntfyMock.Server.URL),
			Topic:    strPtr("persist"),
			Priority: strPtr("default"),
			Token:    strPtr("persisted-ntfy-tok"),
		},
	})
	if err := srv1.Stop(); err != nil {
		t.Fatalf("stop srv1: %v", err)
	}

	srv2 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	got := srv2.client.GetNotifications(t)
	if !got.Enabled || got.ScheduleTime != "07:45" || !got.Ntfy.TokenSaved || got.Ntfy.Topic != "persist" {
		t.Fatalf("restarted settings mismatch: %+v", got)
	}

	code, raw := srv2.client.TestNotification(t, "ntfy")
	if code != http.StatusOK {
		t.Fatalf("POST /api/notifications/test after restart = %d: %s", code, string(raw))
	}
	reqs := ntfyMock.WaitFor(t, 1, 5*time.Second)
	if reqs[0].Headers.Get("Authorization") != "Bearer persisted-ntfy-tok" {
		t.Fatalf("expected persisted bearer token, got %q", reqs[0].Headers.Get("Authorization"))
	}
}

// --- F2: ntfy Outbound Channel (5 tests) ---

func TestTier1_F2_NtfyTestSendBasic(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	ntfyMock := newMockHTTPChannel(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy: &NtfyUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr(ntfyMock.Server.URL),
			Topic:   strPtr("braveduck-alerts"),
		},
	})

	code, raw := srv.client.TestNotification(t, "ntfy")
	if code != http.StatusOK {
		t.Fatalf("test ntfy = %d: %s", code, string(raw))
	}
	reqs := ntfyMock.WaitFor(t, 1, 5*time.Second)
	if reqs[0].Method != http.MethodPost || reqs[0].Path != "/braveduck-alerts" {
		t.Fatalf("unexpected ntfy request: %s %s", reqs[0].Method, reqs[0].Path)
	}
	if strings.TrimSpace(reqs[0].Headers.Get("Title")) == "" || strings.TrimSpace(reqs[0].Body) == "" {
		t.Fatalf("expected non-empty Title header and body, got title=%q body=%q", reqs[0].Headers.Get("Title"), reqs[0].Body)
	}
}

func TestTier1_F2_NtfyBearerTokenAndPriority(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	ntfyMock := newMockHTTPChannel(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy: &NtfyUpdate{
			Enabled:  boolPtr(true),
			URL:      strPtr(ntfyMock.Server.URL),
			Topic:    strPtr("prio-topic"),
			Priority: strPtr("high"),
			Token:    strPtr("tk_ntfy_secret_42"),
		},
	})

	code, raw := srv.client.TestNotification(t, "ntfy")
	if code != http.StatusOK {
		t.Fatalf("test ntfy = %d: %s", code, string(raw))
	}
	reqs := ntfyMock.WaitFor(t, 1, 5*time.Second)
	if gotAuth := reqs[0].Headers.Get("Authorization"); gotAuth != "Bearer tk_ntfy_secret_42" {
		t.Fatalf("Authorization = %q, want Bearer tk_ntfy_secret_42", gotAuth)
	}
	prio := strings.ToLower(reqs[0].Headers.Get("Priority"))
	if prio != "high" && prio != "4" {
		t.Fatalf("Priority header = %q, want high or 4", prio)
	}
}

func TestTier1_F2_NtfyTrailingSlashNormalization(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	ntfyMock := newMockHTTPChannel(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy: &NtfyUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr(ntfyMock.Server.URL + "///"),
			Topic:   strPtr("alerts"),
		},
	})

	code, raw := srv.client.TestNotification(t, "ntfy")
	if code != http.StatusOK {
		t.Fatalf("test ntfy = %d: %s", code, string(raw))
	}
	reqs := ntfyMock.WaitFor(t, 1, 5*time.Second)
	if reqs[0].Path != "/alerts" {
		t.Fatalf("expected normalized path /alerts, got %q", reqs[0].Path)
	}
}

func TestTier1_F2_NtfyCustomSubpathBaseURL(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	ntfyMock := newMockHTTPChannel(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy: &NtfyUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr(ntfyMock.Server.URL + "/ntfy"),
			Topic:   strPtr("jobs"),
		},
	})

	code, raw := srv.client.TestNotification(t, "ntfy")
	if code != http.StatusOK {
		t.Fatalf("test ntfy = %d: %s", code, string(raw))
	}
	reqs := ntfyMock.WaitFor(t, 1, 5*time.Second)
	if reqs[0].Path != "/ntfy/jobs" {
		t.Fatalf("expected subpath /ntfy/jobs, got %q", reqs[0].Path)
	}
}

func TestTier1_F2_NtfyDailyAlertDelivery(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	ntfyMock := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:     "Backend Go Developer",
		Company:   "Ntfy Corp",
		Status:    "saved",
		SavedAt:   now,
		ExpiresAt: expireOffsetDate(now, 3),
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy: &NtfyUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr(ntfyMock.Server.URL),
			Topic:   strPtr("daily"),
		},
	})

	reqs := ntfyMock.WaitFor(t, 1, singleWaitTimeout)
	combined := reqs[0].Headers.Get("Title") + "\n" + reqs[0].Body
	if len(reqs) > 1 {
		for _, r := range reqs[1:] {
			combined += "\n" + r.Headers.Get("Title") + "\n" + r.Body
		}
	}
	if !strings.Contains(combined, "1 job found today") {
		t.Fatalf("expected '1 job found today' in ntfy delivery, got: %s", combined)
	}
	if !strings.Contains(combined, "1 job is nearly closed, please send cv") {
		t.Fatalf("expected '1 job is nearly closed, please send cv' in ntfy delivery, got: %s", combined)
	}
}

// --- F3: Email (SMTP) Outbound Channel (5 tests) ---

func TestTier1_F3_EmailPlaintextMockSMTP(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	smtpSrv := startMockSMTP(t, mockSMTPOpts{})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Email: &EmailUpdate{
			Enabled: boolPtr(true),
			Host:    strPtr(smtpSrv.Host),
			Port:    intPtr(smtpSrv.Port),
			TLSMode: strPtr("none"),
			From:    strPtr("braveduck@example.com"),
			To:      strPtr("candidate@example.com"),
		},
	})

	code, raw := srv.client.TestNotification(t, "email")
	if code != http.StatusOK {
		t.Fatalf("test email = %d: %s", code, string(raw))
	}
	emails := smtpSrv.WaitFor(t, 1, 5*time.Second)
	if emails[0].MailFrom != "braveduck@example.com" || len(emails[0].RcptTo) != 1 || emails[0].RcptTo[0] != "candidate@example.com" {
		t.Fatalf("unexpected envelope: from=%q to=%v", emails[0].MailFrom, emails[0].RcptTo)
	}
	if strings.TrimSpace(emails[0].Subject) == "" || strings.TrimSpace(emails[0].Body) == "" {
		t.Fatalf("expected non-empty email Subject and Body, got subject=%q body=%q", emails[0].Subject, emails[0].Body)
	}
}

func TestTier1_F3_EmailSMTPAuthPlain(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	smtpSrv := startMockSMTP(t, mockSMTPOpts{
		RequireAuth: true,
		WantUser:    "smtp-user@example.com",
		WantPass:    "smtp-auth-secret-77",
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Email: &EmailUpdate{
			Enabled:  boolPtr(true),
			Host:     strPtr(smtpSrv.Host),
			Port:     intPtr(smtpSrv.Port),
			TLSMode:  strPtr("none"),
			Username: strPtr("smtp-user@example.com"),
			Password: strPtr("smtp-auth-secret-77"),
			From:     strPtr("smtp-user@example.com"),
			To:       strPtr("me@example.com"),
		},
	})

	code, raw := srv.client.TestNotification(t, "email")
	if code != http.StatusOK {
		t.Fatalf("test authenticated email = %d: %s", code, string(raw))
	}
	emails := smtpSrv.WaitFor(t, 1, 5*time.Second)
	if emails[0].AuthUser != "smtp-user@example.com" || emails[0].AuthPass != "smtp-auth-secret-77" {
		t.Fatalf("SMTP auth mismatch: user=%q pass=%q", emails[0].AuthUser, emails[0].AuthPass)
	}
}

func TestTier1_F3_EmailSTARTTLS(t *testing.T) {
	t.Parallel()
	bundle := newTestTLSBundle(t)
	srv := startSingleServer(t, singleServerOpts{
		ExtraEnv: []string{"SSL_CERT_FILE=" + bundle.CAFile},
	})
	smtpSrv := startMockSMTP(t, mockSMTPOpts{
		AllowStartTLS: true,
		TLSConfig:     bundle.TLSConfig,
		RequireAuth:   true,
		WantUser:      "tls-user",
		WantPass:      "tls-pass-99",
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Email: &EmailUpdate{
			Enabled:  boolPtr(true),
			Host:     strPtr(smtpSrv.Host),
			Port:     intPtr(smtpSrv.Port),
			TLSMode:  strPtr("starttls"),
			Username: strPtr("tls-user"),
			Password: strPtr("tls-pass-99"),
			From:     strPtr("alerts@example.com"),
			To:       strPtr("me@example.com"),
		},
	})

	code, raw := srv.client.TestNotification(t, "email")
	if code != http.StatusOK {
		t.Fatalf("test STARTTLS email = %d: %s", code, string(raw))
	}
	emails := smtpSrv.WaitFor(t, 1, 5*time.Second)
	if !emails[0].UsedStartTLS {
		t.Fatalf("expected STARTTLS negotiation to occur")
	}
}

func TestTier1_F3_EmailImplicitTLS(t *testing.T) {
	t.Parallel()
	bundle := newTestTLSBundle(t)
	srv := startSingleServer(t, singleServerOpts{
		ExtraEnv: []string{"SSL_CERT_FILE=" + bundle.CAFile},
	})
	smtpSrv := startMockSMTP(t, mockSMTPOpts{
		ImplicitTLS: true,
		TLSConfig:   bundle.TLSConfig,
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Email: &EmailUpdate{
			Enabled: boolPtr(true),
			Host:    strPtr(smtpSrv.Host),
			Port:    intPtr(smtpSrv.Port),
			TLSMode: strPtr("tls"),
			From:    strPtr("alerts@example.com"),
			To:      strPtr("me@example.com"),
		},
	})

	code, raw := srv.client.TestNotification(t, "email")
	if code != http.StatusOK {
		t.Fatalf("test implicit TLS email = %d: %s", code, string(raw))
	}
	emails := smtpSrv.WaitFor(t, 1, 5*time.Second)
	if !emails[0].UsedTLS {
		t.Fatalf("expected implicit TLS connection")
	}
}

func TestTier1_F3_EmailDailyAlertSubjectAndBody(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	smtpSrv := startMockSMTP(t, mockSMTPOpts{})

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:     "Platform Engineer",
		Company:   "SMTP Co",
		Status:    "saved",
		SavedAt:   now,
		ExpiresAt: expireOffsetDate(now, 2),
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Email: &EmailUpdate{
			Enabled: boolPtr(true),
			Host:    strPtr(smtpSrv.Host),
			Port:    intPtr(smtpSrv.Port),
			TLSMode: strPtr("none"),
			From:    strPtr("braveduck@example.com"),
			To:      strPtr("candidate@example.com"),
		},
	})

	emails := smtpSrv.WaitFor(t, 1, singleWaitTimeout)
	var allText strings.Builder
	for _, em := range emails {
		allText.WriteString(em.Subject + "\n" + em.Body + "\n")
	}
	txt := allText.String()
	if !strings.Contains(txt, "1 job found today") {
		t.Fatalf("email missing '1 job found today': %s", txt)
	}
	if !strings.Contains(txt, "1 job is nearly closed, please send cv") {
		t.Fatalf("email missing '1 job is nearly closed, please send cv': %s", txt)
	}
	if !strings.Contains(txt, "Platform Engineer") {
		t.Fatalf("email missing closing job title 'Platform Engineer': %s", txt)
	}
}

// --- F4: Custom Webhook Outbound Channel (5 tests) ---

func TestTier1_F4_WebhookTestSendJSON(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Webhook: &WebhookUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr(hook.Server.URL + "/notify"),
		},
	})

	code, raw := srv.client.TestNotification(t, "webhook")
	if code != http.StatusOK {
		t.Fatalf("test webhook = %d: %s", code, string(raw))
	}
	reqs := hook.WaitFor(t, 1, 5*time.Second)
	if reqs[0].Method != http.MethodPost || reqs[0].Path != "/notify" {
		t.Fatalf("unexpected webhook req: %s %s", reqs[0].Method, reqs[0].Path)
	}
	if !strings.Contains(reqs[0].Headers.Get("Content-Type"), "application/json") {
		t.Fatalf("expected application/json Content-Type, got %q", reqs[0].Headers.Get("Content-Type"))
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(reqs[0].Body), &payload); err != nil {
		t.Fatalf("webhook body is not valid JSON: %v (%s)", err, reqs[0].Body)
	}
}

func TestTier1_F4_WebhookSecretHeader(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	const secretVal = "whsec_e2e_test_secret_123"
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Webhook: &WebhookUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr(hook.Server.URL + "/secure"),
			Secret:  strPtr(secretVal),
		},
	})

	code, raw := srv.client.TestNotification(t, "webhook")
	if code != http.StatusOK {
		t.Fatalf("test webhook = %d: %s", code, string(raw))
	}
	reqs := hook.WaitFor(t, 1, 5*time.Second)
	auth := reqs[0].Headers.Get("Authorization")
	xSec := reqs[0].Headers.Get("X-Webhook-Secret")
	xSig := reqs[0].Headers.Get("X-Signature-256")
	if auth != "Bearer "+secretVal && xSec != secretVal && xSig == "" {
		t.Fatalf("expected webhook secret/signature header when secret configured, got headers=%v", reqs[0].Headers)
	}
}

func TestTier1_F4_WebhookAccepts201And204(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Webhook: &WebhookUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr(hook.Server.URL + "/hook"),
		},
	})

	for _, status := range []int{http.StatusCreated, http.StatusNoContent} {
		hook.SetResponse(status, "")
		code, raw := srv.client.TestNotification(t, "webhook")
		if code != http.StatusOK {
			t.Fatalf("webhook status %d caused /test = %d: %s", status, code, string(raw))
		}
	}
}

func TestTier1_F4_WebhookDailyAlertPayloadFields(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:     "Staff Infrastructure Engineer",
		Company:   "Webhook Inc",
		Status:    "saved",
		SavedAt:   now,
		ExpiresAt: expireOffsetDate(now, 1),
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook: &WebhookUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr(hook.Server.URL + "/daily"),
		},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	var bodyMap map[string]any
	if err := json.Unmarshal([]byte(reqs[0].Body), &bodyMap); err != nil {
		t.Fatalf("webhook daily JSON invalid: %v (%s)", err, reqs[0].Body)
	}
	if !strings.Contains(reqs[0].Body, "1 job found today") || !strings.Contains(reqs[0].Body, "1 job is nearly closed, please send cv") {
		t.Fatalf("webhook daily payload missing required alert strings: %s", reqs[0].Body)
	}
}

func TestTier1_F4_WebhookURLWithQueryParamsPreserved(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Webhook: &WebhookUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr(hook.Server.URL + "/ingest?env=prod&source=braveduck"),
		},
	})

	code, raw := srv.client.TestNotification(t, "webhook")
	if code != http.StatusOK {
		t.Fatalf("test webhook = %d: %s", code, string(raw))
	}
	reqs := hook.WaitFor(t, 1, 5*time.Second)
	if reqs[0].Path != "/ingest" || reqs[0].RawQuery != "env=prod&source=braveduck" {
		t.Fatalf("query params not preserved: path=%q query=%q", reqs[0].Path, reqs[0].RawQuery)
	}
}

// --- F5: Zalo Outbound Channel (zalo-bot bridge) (5 tests) ---

func TestTier1_F5_ZaloBridgeRequestFormat(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "zalo-bridge-token-1"})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{
			Enabled:     boolPtr(true),
			EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"),
			Token:       strPtr("zalo-bridge-token-1"),
		},
	})

	code, raw := srv.client.TestNotification(t, "zalo")
	if code != http.StatusOK {
		t.Fatalf("test zalo = %d: %s", code, string(raw))
	}
	reqs := zalo.Requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request to zalo-bot, got %d", len(reqs))
	}
	if reqs[0].Method != http.MethodPost || reqs[0].Path != "/alerts/kuma" {
		t.Fatalf("unexpected zalo-bot req: %s %s", reqs[0].Method, reqs[0].Path)
	}
	if reqs[0].Headers.Get("Authorization") != "Bearer zalo-bridge-token-1" {
		t.Fatalf("Authorization = %q", reqs[0].Headers.Get("Authorization"))
	}
	var payload map[string]string
	if err := json.Unmarshal([]byte(reqs[0].Body), &payload); err != nil || strings.TrimSpace(payload["msg"]) == "" {
		t.Fatalf("expected JSON {\"msg\":...}, got %s", reqs[0].Body)
	}
}

func TestTier1_F5_ZaloCustomRouteName(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	zalo := newMockZaloBot(t, map[string]string{"braveduck-alerts": "route-tok-2"})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{
			Enabled:     boolPtr(true),
			EndpointURL: strPtr(zalo.Server.URL + "/alerts/braveduck-alerts"),
			Token:       strPtr("route-tok-2"),
		},
	})

	code, raw := srv.client.TestNotification(t, "zalo")
	if code != http.StatusOK {
		t.Fatalf("test zalo custom route = %d: %s", code, string(raw))
	}
	reqs := zalo.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/alerts/braveduck-alerts" {
		t.Fatalf("expected /alerts/braveduck-alerts, got %+v", reqs)
	}
}

func TestTier1_F5_ZaloDailyAlertMessageFormat(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "zalo-daily-tok"})

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:     "Distributed Systems Engineer",
		Company:   "Zalo Corp",
		Status:    "saved",
		SavedAt:   now,
		ExpiresAt: expireOffsetDate(now, 4),
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Zalo: &ZaloUpdate{
			Enabled:     boolPtr(true),
			EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"),
			Token:       strPtr("zalo-daily-tok"),
		},
	})

	msgs := zalo.WaitForMessages(t, 1, singleWaitTimeout)
	joined := strings.Join(msgs, "\n")
	if !strings.Contains(joined, "1 job found today") || !strings.Contains(joined, "1 job is nearly closed, please send cv") {
		t.Fatalf("zalo daily alert missing required phrases: %s", joined)
	}
}

func TestTier1_F5_ZaloPayloadUnder64KiB(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "zalo-cap-tok"})

	for i := 0; i < 10; i++ {
		seedJob(t, srv.opts.DBPath, jobSeed{
			Title:     fmt.Sprintf("Closing Job %d", i+1),
			Company:   fmt.Sprintf("Company %d", i+1),
			Status:    "saved",
			SavedAt:   now,
			ExpiresAt: expireOffsetDate(now, i%7),
		})
	}

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Zalo: &ZaloUpdate{
			Enabled:     boolPtr(true),
			EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"),
			Token:       strPtr("zalo-cap-tok"),
		},
	})

	zalo.WaitForMessages(t, 1, singleWaitTimeout)
	for i, req := range zalo.Requests() {
		if len(req.Body) > zaloMaxBodyBytes {
			t.Fatalf("zalo request %d exceeded 64 KiB: %d bytes", i, len(req.Body))
		}
	}
}

func TestTier1_F5_ZaloLoopbackAllowedLocalMode(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "local-loop-tok"})

	cfg := srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{
			Enabled:     boolPtr(true),
			EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"),
			Token:       strPtr("local-loop-tok"),
		},
	})
	if !cfg.Zalo.Enabled || !cfg.Zalo.TokenSaved {
		t.Fatalf("expected local loopback zalo saved, got %+v", cfg.Zalo)
	}
	code, raw := srv.client.TestNotification(t, "zalo")
	if code != http.StatusOK {
		t.Fatalf("local loopback zalo test failed: %d %s", code, string(raw))
	}
}

// --- F6: Telegram Outbound Channel & Token Redaction (5 tests) ---

func TestTier1_F6_TelegramTestSendMessage(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	tg := newMockTelegram(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Telegram: &TelegramUpdate{
			Enabled:  boolPtr(true),
			ChatID:   strPtr("5544332211"),
			APIBase:  strPtr(tg.Server.URL),
			BotToken: strPtr("111222:TG_TEST_TOKEN"),
		},
	})

	code, raw := srv.client.TestNotification(t, "telegram")
	if code != http.StatusOK {
		t.Fatalf("test telegram = %d: %s", code, string(raw))
	}
	calls := tg.WaitFor(t, 1, 5*time.Second)
	if calls[0].Token != "111222:TG_TEST_TOKEN" || calls[0].ChatID != "5544332211" || strings.TrimSpace(calls[0].Text) == "" {
		t.Fatalf("unexpected telegram call: %+v", calls[0])
	}
}

func TestTier1_F6_TelegramDailyAlertDelivery(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	tg := newMockTelegram(t)

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:     "Rust Compiler Engineer",
		Company:   "TG Labs",
		Status:    "saved",
		SavedAt:   now,
		ExpiresAt: expireOffsetDate(now, 5),
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Telegram: &TelegramUpdate{
			Enabled:  boolPtr(true),
			ChatID:   strPtr("424242"),
			APIBase:  strPtr(tg.Server.URL),
			BotToken: strPtr("444555:TG_DAILY_TOKEN"),
		},
	})

	calls := tg.WaitFor(t, 1, singleWaitTimeout)
	var combined strings.Builder
	for _, c := range calls {
		combined.WriteString(c.Text + "\n")
	}
	txt := combined.String()
	if !strings.Contains(txt, "1 job found today") || !strings.Contains(txt, "1 job is nearly closed, please send cv") {
		t.Fatalf("telegram daily message missing required phrases: %s", txt)
	}
}

func TestTier1_F6_TelegramNegativeGroupChatID(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	tg := newMockTelegram(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Telegram: &TelegramUpdate{
			Enabled:  boolPtr(true),
			ChatID:   strPtr("-1001234567890"),
			APIBase:  strPtr(tg.Server.URL),
			BotToken: strPtr("777888:TG_GROUP_TOKEN"),
		},
	})

	code, raw := srv.client.TestNotification(t, "telegram")
	if code != http.StatusOK {
		t.Fatalf("test telegram negative group id = %d: %s", code, string(raw))
	}
	calls := tg.WaitFor(t, 1, 5*time.Second)
	if calls[0].ChatID != "-1001234567890" {
		t.Fatalf("chat_id = %q, want -1001234567890", calls[0].ChatID)
	}
}

func TestTier1_F6_TelegramLongMessageSplit4096(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	tg := newMockTelegram(t)

	// Seed 60 long-titled closing jobs so the formatted digest exceeds 4096 runes.
	for i := 0; i < 60; i++ {
		seedJob(t, srv.opts.DBPath, jobSeed{
			Title:     fmt.Sprintf("Principal Distributed Systems Architect Role #%02d - %s", i+1, strings.Repeat("X", 60)),
			Company:   fmt.Sprintf("Global Tech Corp %02d", i+1),
			Status:    "saved",
			SavedAt:   now,
			ExpiresAt: expireOffsetDate(now, i%7),
		})
	}

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Telegram: &TelegramUpdate{
			Enabled:  boolPtr(true),
			ChatID:   strPtr("999000"),
			APIBase:  strPtr(tg.Server.URL),
			BotToken: strPtr("666777:TG_SPLIT_TOKEN"),
		},
	})

	tg.WaitFor(t, 2, singleWaitTimeout)
	waitForLastDailyDate(t, srv.opts.DBPath, localTodayDate(now), 10*time.Second)
	calls := tg.Calls()
	if len(calls) < 2 {
		t.Fatalf("expected >= 2 telegram chunks, got %d", len(calls))
	}
	var full strings.Builder
	for i, c := range calls {
		if len([]rune(c.Text)) > 4096 {
			t.Fatalf("telegram chunk %d exceeded 4096 runes: %d", i, len([]rune(c.Text)))
		}
		full.WriteString(c.Text)
		full.WriteByte('\n')
	}
	if !strings.Contains(full.String(), "60 job is nearly closed, please send cv") {
		t.Fatalf("split telegram alert missing closing header: %s", full.String())
	}
}

func TestTier1_F6_TelegramBotTokenNeverInSettingsRead(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	const secretTok = "998877:TG_TOP_SECRET_DO_NOT_LEAK"

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Telegram: &TelegramUpdate{
			Enabled:  boolPtr(true),
			ChatID:   strPtr("12345"),
			BotToken: strPtr(secretTok),
		},
	})

	_, _, raw, err := srv.client.DoRaw(http.MethodGet, "/api/notifications", nil, nil)
	if err != nil {
		t.Fatalf("GET /api/notifications: %v", err)
	}
	assertNoSecretLeak(t, "GET /api/notifications", string(raw), secretTok, "TG_TOP_SECRET_DO_NOT_LEAK")
	var got NotificationSettings
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !got.Telegram.BotTokenSaved {
		t.Fatalf("expected bot_token_saved=true, got false")
	}
}

// --- F7: SSRF Policy (CheckPublicURL vs local/owner) (5 tests) ---

func TestTier1_F7_LocalModePermitsLoopbackAllHTTPChannels(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)
	hook := newMockHTTPChannel(t)
	zalo := newMockZaloBot(t, map[string]string{"kuma": "tok"})
	tg := newMockTelegram(t)

	// Mix 127.0.0.1 and localhost across all 4 HTTP channels.
	localHookURL := strings.Replace(hook.Server.URL, "127.0.0.1", "localhost", 1)
	localTgURL := strings.Replace(tg.Server.URL, "127.0.0.1", "localhost", 1)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy:     &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("t")},
		Webhook:  &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(localHookURL + "/w")},
		Zalo:     &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("tok")},
		Telegram: &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("123"), APIBase: strPtr(localTgURL), BotToken: strPtr("11:tok")},
	})

	for _, ch := range []string{"ntfy", "webhook", "zalo", "telegram"} {
		code, raw := srv.client.TestNotification(t, ch)
		if code != http.StatusOK {
			t.Fatalf("local loopback %s test = %d: %s", ch, code, string(raw))
		}
	}
}

func TestTier1_F7_HostedOwnerPermitsLoopback(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{Owner: "alice"})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "owner-tok"})
	alice := h.UserClient("alice")

	alice.MustPutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{
			Enabled:     boolPtr(true),
			EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"),
			Token:       strPtr("owner-tok"),
		},
	})
	code, raw := alice.TestNotification(t, "zalo")
	if code != http.StatusOK {
		t.Fatalf("hosted owner loopback test = %d: %s", code, string(raw))
	}
}

func TestTier1_F7_HostedNonOwnerAcceptsPublicHTTPSConfig(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{Owner: "alice"})
	bob := h.UserClient("bob")

	got := bob.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr("09:00"),
		Ntfy: &NtfyUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr("https://ntfy.sh"),
			Topic:   strPtr("braveduck-public-test"),
		},
		Webhook: &WebhookUpdate{
			Enabled: boolPtr(true),
			URL:     strPtr("https://example.com/webhook"),
		},
	})
	if !got.Ntfy.Enabled || !got.Webhook.Enabled {
		t.Fatalf("expected public HTTPS config accepted for non-owner, got %+v", got)
	}
}

func TestTier1_F7_HostedNonOwnerBlocksLoopbackOnSaveAndTest(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{Owner: "alice"})
	bob := h.UserClient("bob")
	trap := newMockHTTPChannel(t)
	localhostURL := strings.Replace(trap.Server.URL, "127.0.0.1", "localhost", 1)

	cases := []struct {
		name string
		upd  NotificationUpdate
	}{
		{"ntfy 127.0.0.1", NotificationUpdate{Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(trap.Server.URL), Topic: strPtr("t")}}},
		{"webhook localhost", NotificationUpdate{Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(localhostURL + "/hook")}}},
		{"zalo 127.0.0.1", NotificationUpdate{Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(trap.Server.URL + "/alerts/kuma"), Token: strPtr("tok")}}},
		{"telegram api_base localhost", NotificationUpdate{Telegram: &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("123"), APIBase: strPtr(localhostURL), BotToken: strPtr("11:tok")}}},
	}

	for _, tc := range cases {
		code, _, raw := bob.PutNotifications(t, tc.upd)
		if code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400 SSRF block, got %d: %s", tc.name, code, string(raw))
		}
	}
	if len(trap.Requests()) != 0 {
		t.Fatalf("SSRF trap received %d requests, want 0", len(trap.Requests()))
	}
}

func TestTier1_F7_HostedNonOwnerBlocksPrivateRFC1918(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{Owner: "alice"})
	bob := h.UserClient("bob")

	for _, target := range []string{
		"http://192.168.1.10/hook",
		"http://10.0.0.5/hook",
		"http://172.16.0.12/hook",
	} {
		code, _, raw := bob.PutNotifications(t, NotificationUpdate{
			Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(target)},
		})
		if code != http.StatusBadRequest {
			t.Fatalf("RFC1918 %s: expected 400, got %d: %s", target, code, string(raw))
		}
	}
}

// --- F8: Daily Schedule Trigger (RunScheduler) (5 tests) ---

func TestTier1_F8_SchedulerFiresAtConfiguredTime(t *testing.T) {
	t.Parallel()
	now := safeNowForFutureSchedule(t)
	// Set target schedule_time to next local minute and wait on real 1m tick.
	targetTime := now.Add(1 * time.Minute).Format("15:04")

	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:   "Scheduled Minute Job",
		Company: "Clock Co",
		Status:  "saved",
		SavedAt: now,
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(targetTime),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("sched")},
	})

	reqs := ntfy.WaitFor(t, 1, 130*time.Second)
	if !strings.Contains(reqs[0].Headers.Get("Title")+reqs[0].Body, "1 job found today") {
		t.Fatalf("unexpected scheduled payload: title=%q body=%q", reqs[0].Headers.Get("Title"), reqs[0].Body)
	}
}

func TestTier1_F8_SchedulerDisabledNeverFires(t *testing.T) {
	t.Parallel()
	now := time.Now()
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")
	ntfy := newMockHTTPChannel(t)

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	seedJob(t, dbPath, jobSeed{
		Title:     "Should Not Alert",
		Company:   "Quiet Co",
		Status:    "saved",
		SavedAt:   now,
		ExpiresAt: expireOffsetDate(now, 2),
	})
	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(false),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("off")},
	})
	_ = srv1.Stop()

	// Restart so iteration 0 evaluates immediately on startup, plus wait slightly.
	srv2 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	time.Sleep(2 * time.Second)
	_ = srv2
	if got := len(ntfy.Requests()); got != 0 {
		t.Fatalf("expected 0 requests when notifications disabled, got %d", got)
	}
}

func TestTier1_F8_SchedulerOncePerCalendarDay(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:   "Once Per Day Job",
		Company: "Dedup Co",
		Status:  "saved",
		SavedAt: now,
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("once")},
	})

	ntfy.WaitFor(t, 1, singleWaitTimeout)
	waitForLastDailyDate(t, srv.opts.DBPath, localTodayDate(now), 10*time.Second)

	// Wait across another 1m scheduler tick and verify no second alert fires.
	time.Sleep(65 * time.Second)
	if got := len(ntfy.Requests()); got != 1 {
		t.Fatalf("expected exactly 1 daily delivery on same calendar day, got %d", got)
	}
}

func TestTier1_F8_SchedulerCatchUpIfStartedAfterScheduledTime(t *testing.T) {
	t.Parallel()
	now := time.Now()
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")
	ntfy := newMockHTTPChannel(t)

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	seedJob(t, dbPath, jobSeed{
		Title:   "CatchUp Job",
		Company: "CatchUp Co",
		Status:  "saved",
		SavedAt: now,
	})
	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("catchup")},
	})
	_ = srv1.Stop()

	// Clear any recorded last daily date and reset mock, then boot with schedule_time already passed.
	setLastDailyDate(t, dbPath, "")
	ntfy.Reset()

	_ = startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	reqs := ntfy.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(reqs[0].Headers.Get("Title")+reqs[0].Body, "1 job found today") {
		t.Fatalf("catch-up alert missing expected count: %+v", reqs[0])
	}
}

func TestTier1_F8_SchedulerPersistsLastDailyDateCleanly(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)
	const ntfyTok = "ntfy-sched-secret-clean-99"

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:   "Scheduled Persistence Job",
		Company: "Persist Co",
		Status:  "saved",
		SavedAt: now,
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("events"), Token: strPtr(ntfyTok)},
	})

	ntfy.WaitFor(t, 1, singleWaitTimeout)
	waitForLastDailyDate(t, srv.opts.DBPath, localTodayDate(now), 10*time.Second)

	evs := srv.client.Activity(t)
	for _, ev := range evs {
		assertNoSecretLeak(t, "activity feed", ev.Message, ntfyTok)
	}
	assertNoSecretLeak(t, "scheduler logs", srv.Logs(), ntfyTok)
}

// --- F9: "Xx job found today" & "Xx job is nearly closed, please send cv" + Dedup (5 tests) ---

func TestTier1_F9_FoundTodayExactCountAndPhrase(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)

	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	for i := 0; i < 3; i++ {
		seedJob(t, srv.opts.DBPath, jobSeed{
			Title:   fmt.Sprintf("Today Job %d", i+1),
			Company: "Today Co",
			Status:  "saved",
			SavedAt: now,
		})
	}
	for i := 0; i < 2; i++ {
		seedJob(t, srv.opts.DBPath, jobSeed{
			Title:   fmt.Sprintf("Yesterday Job %d", i+1),
			Company: "Old Co",
			Status:  "saved",
			SavedAt: yesterday,
		})
	}

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/found")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(reqs[0].Body, "3 job found today") {
		t.Fatalf("expected '3 job found today', got %s", reqs[0].Body)
	}
}

func TestTier1_F9_NearlyClosedExactCountAndPhrase(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)

	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Closing Soon Alpha", Company: "Alpha", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 3)})
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Closing Soon Beta", Company: "Beta", Status: "waiting", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 7)})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/closing")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	body := reqs[0].Body
	if !strings.Contains(body, "2 job is nearly closed, please send cv") {
		t.Fatalf("expected '2 job is nearly closed, please send cv', got %s", body)
	}
	if !strings.Contains(body, "Closing Soon Alpha") || !strings.Contains(body, "Closing Soon Beta") {
		t.Fatalf("expected closing job details in payload, got %s", body)
	}
}

func TestTier1_F9_ClosingOnlyABFilterBehavior(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)

	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	sA := 4.8
	sC := 3.6
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Rated A Job", Company: "A Corp", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2), Score: &sA, ScoreLetter: "A", ScoreStatus: "scored"})
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Rated C Job", Company: "C Corp", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2), Score: &sC, ScoreLetter: "C", ScoreStatus: "scored"})
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Unrated Job", Company: "U Corp", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2)})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:       boolPtr(true),
		ScheduleTime:  strPtr(dueScheduleTime(now)),
		ClosingOnlyAB: boolPtr(true),
		Webhook:       &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/ab")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	body := reqs[0].Body
	if !strings.Contains(body, "1 job is nearly closed, please send cv") {
		t.Fatalf("expected only 1 closing job under closing_only_ab=true, got %s", body)
	}
	if !strings.Contains(body, "Rated A Job") || strings.Contains(body, "Rated C Job") || strings.Contains(body, "Unrated Job") {
		t.Fatalf("A/B filter leaked wrong job in payload: %s", body)
	}
}

func TestTier1_F9_ClosingReminderDeduplicatedAcrossDays(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")
	hook := newMockHTTPChannel(t)

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	jobID := seedJob(t, dbPath, jobSeed{
		Title:     "Remind Once Job",
		Company:   "Dedup Corp",
		Status:    "saved",
		SavedAt:   yesterday,
		ExpiresAt: expireOffsetDate(now, 5),
	})

	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/day1")},
	})

	hook.WaitFor(t, 1, singleWaitTimeout)
	rows := waitForClosingReminders(t, dbPath, 1, 10*time.Second)
	if len(rows) != 1 || rows[0].JobID != jobID {
		t.Fatalf("expected sent_closing_reminders=[%d], got %+v", jobID, rows)
	}
	waitForLastDailyDate(t, dbPath, localTodayDate(now), 10*time.Second)
	_ = srv1.Stop()

	// Simulate next day by setting last daily date to yesterday and adding a today job so day 2 still sends a digest.
	setLastDailyDate(t, dbPath, localYesterdayDate(now))
	seedJob(t, dbPath, jobSeed{Title: "Fresh Day 2 Job", Company: "Day2 Co", Status: "saved", SavedAt: now})
	hook.Reset()

	_ = startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if strings.Contains(reqs[0].Body, "Remind Once Job") || strings.Contains(reqs[0].Body, "nearly closed") {
		t.Fatalf("job %d was re-reminded on day 2: %s", jobID, reqs[0].Body)
	}
	if !strings.Contains(reqs[0].Body, "1 job found today") {
		t.Fatalf("day 2 digest missing '1 job found today': %s", reqs[0].Body)
	}
}

func TestTier1_F9_ClosingReminderTracksBothSavedAndWaiting(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)

	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	idSaved := seedJob(t, srv.opts.DBPath, jobSeed{Title: "Saved Closing", Company: "S Co", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 4)})
	idWaiting := seedJob(t, srv.opts.DBPath, jobSeed{Title: "Waiting Closing", Company: "W Co", Status: "waiting", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 6)})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:       boolPtr(true),
		ScheduleTime:  strPtr(dueScheduleTime(now)),
		ClosingOnlyAB: boolPtr(false),
		Webhook:       &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/stages")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(reqs[0].Body, "2 job is nearly closed, please send cv") {
		t.Fatalf("expected both saved & waiting jobs in closing alert, got %s", reqs[0].Body)
	}
	rows := waitForClosingReminders(t, srv.opts.DBPath, 2, 10*time.Second)
	if len(rows) != 2 || rows[0].JobID != idSaved || rows[1].JobID != idWaiting {
		t.Fatalf("expected both IDs %d and %d in sent_closing_reminders, got %+v", idSaved, idWaiting, rows)
	}
}

// --- F10: Hosted Multi-User Isolation (5 tests) ---

func TestTier1_F10_HostedPerUserSettingsIsolation(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{Owner: "alice"})
	alice := h.UserClient("alice")
	bob := h.UserClient("bob")

	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr("10:15"),
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr("http://127.0.0.1:8790/alerts/kuma"), Token: strPtr("alice-zalo-secret")},
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("https://ntfy.sh"), Topic: strPtr("alice-topic"), Token: strPtr("alice-ntfy-secret")},
	})

	bobGot := bob.GetNotifications(t)
	if bobGot.Enabled || bobGot.Zalo.Enabled || bobGot.Zalo.TokenSaved || bobGot.Ntfy.Enabled || bobGot.Ntfy.TokenSaved || bobGot.Ntfy.Topic != "" {
		t.Fatalf("bob observed alice's settings: %+v", bobGot)
	}
}

func TestTier1_F10_HostedPerUserVaultKeyIsolation(t *testing.T) {
	t.Parallel()
	usersDir := filepath.Join(t.TempDir(), "users")
	h := startHostedServer(t, hostedServerOpts{UsersDir: usersDir})
	alice := h.UserClient("alice")
	bob := h.UserClient("bob")

	const identicalSecret = "shared-identical-secret-value-123"
	alice.MustPutNotifications(t, NotificationUpdate{
		Telegram: &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("1"), BotToken: strPtr(identicalSecret)},
	})
	bob.MustPutNotifications(t, NotificationUpdate{
		Telegram: &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("2"), BotToken: strPtr(identicalSecret)},
	})

	aliceKey, err := os.ReadFile(filepath.Join(usersDir, "alice", "session.key"))
	if err != nil {
		t.Fatalf("read alice session.key: %v", err)
	}
	bobKey, err := os.ReadFile(filepath.Join(usersDir, "bob", "session.key"))
	if err != nil {
		t.Fatalf("read bob session.key: %v", err)
	}
	if bytes.Equal(aliceKey, bobKey) {
		t.Fatalf("alice and bob share identical session.key")
	}

	aliceBlob := assertSealedHexSecret(t, filepath.Join(usersDir, "alice", "braveduck.db"), "notify_telegram_token", identicalSecret)
	bobBlob := assertSealedHexSecret(t, filepath.Join(usersDir, "bob", "braveduck.db"), "notify_telegram_token", identicalSecret)
	if aliceBlob == bobBlob {
		t.Fatalf("expected different ciphertexts for identical secrets across users")
	}
}

func TestTier1_F10_HostedPerUserJobsAndRemindersIsolation(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	usersDir := filepath.Join(t.TempDir(), "users")
	h := startHostedServer(t, hostedServerOpts{UsersDir: usersDir, Owner: "alice"})
	alice := h.UserClient("alice")
	bob := h.UserClient("bob")

	aliceHook := newMockHTTPChannel(t)
	bobSMTP := startMockSMTP(t, mockSMTPOpts{})

	aliceDB := filepath.Join(usersDir, "alice", "braveduck.db")
	bobDB := filepath.Join(usersDir, "bob", "braveduck.db")

	seedJob(t, aliceDB, jobSeed{Title: "Alice Secret Role 1", Company: "A1", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2)})
	seedJob(t, aliceDB, jobSeed{Title: "Alice Secret Role 2", Company: "A2", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 3)})

	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(aliceHook.Server.URL + "/alice")},
	})
	bob.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(bobSMTP.Host), Port: intPtr(bobSMTP.Port), TLSMode: strPtr("none"), From: strPtr("a@b.com"), To: strPtr("bob@b.com")},
	})

	reqs := aliceHook.WaitFor(t, 1, hostedWaitTimeout)
	if !strings.Contains(reqs[0].Body, "2 job is nearly closed, please send cv") {
		t.Fatalf("alice expected 2 closing jobs, got %s", reqs[0].Body)
	}
	if len(bobSMTP.Emails()) != 0 {
		t.Fatalf("bob received alert for alice's jobs: %+v", bobSMTP.Emails())
	}
	if rows := sentClosingReminders(t, bobDB); len(rows) != 0 {
		t.Fatalf("bob sent_closing_reminders should be empty, got %+v", rows)
	}
}

func TestTier1_F10_HostedPerUserIndependentSchedules(t *testing.T) {
	t.Parallel()
	now := safeNowForFutureSchedule(t)
	usersDir := filepath.Join(t.TempDir(), "users")
	h := startHostedServer(t, hostedServerOpts{UsersDir: usersDir, Owner: "alice"})
	alice := h.UserClient("alice")
	bob := h.UserClient("bob")

	aliceHook := newMockHTTPChannel(t)
	bobSMTP := startMockSMTP(t, mockSMTPOpts{})

	seedJob(t, filepath.Join(usersDir, "alice", "braveduck.db"), jobSeed{Title: "Alice Due Job", Company: "A", Status: "saved", SavedAt: now})
	seedJob(t, filepath.Join(usersDir, "bob", "braveduck.db"), jobSeed{Title: "Bob Future Job", Company: "B", Status: "saved", SavedAt: now})

	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(aliceHook.Server.URL + "/a")},
	})
	bob.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(futureScheduleTime(now)),
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(bobSMTP.Host), Port: intPtr(bobSMTP.Port), TLSMode: strPtr("none"), From: strPtr("a@b.com"), To: strPtr("bob@b.com")},
	})

	aliceHook.WaitFor(t, 1, hostedWaitTimeout)
	waitForLastDailyDate(t, filepath.Join(usersDir, "alice", "braveduck.db"), localTodayDate(now), 10*time.Second)
	time.Sleep(1 * time.Second)
	if got := len(bobSMTP.Emails()); got != 0 {
		t.Fatalf("bob with future schedule_time fired early: %+v", bobSMTP.Emails())
	}
}

func TestTier1_F10_HostedExistingUsersOpenedOnBoot(t *testing.T) {
	t.Parallel()
	now := time.Now()
	usersDir := filepath.Join(t.TempDir(), "users")
	aliceHook := newMockHTTPChannel(t)
	bobSMTP := startMockSMTP(t, mockSMTPOpts{})

	// Boot 1: provision alice & bob via proxy, seed jobs and due schedules, then shut down.
	h1 := startHostedServer(t, hostedServerOpts{UsersDir: usersDir, Owner: "alice"})
	alice := h1.UserClient("alice")
	bob := h1.UserClient("bob")

	seedJob(t, filepath.Join(usersDir, "alice", "braveduck.db"), jobSeed{Title: "Boot Alice Job", Company: "A", Status: "saved", SavedAt: now})
	seedJob(t, filepath.Join(usersDir, "bob", "braveduck.db"), jobSeed{Title: "Boot Bob Job", Company: "B", Status: "saved", SavedAt: now})

	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(aliceHook.Server.URL + "/a")},
	})
	bob.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(bobSMTP.Host), Port: intPtr(bobSMTP.Port), TLSMode: strPtr("none"), From: strPtr("b@example.com"), To: strPtr("bob@example.com")},
	})
	_ = h1.Stop()

	// Reset dates & mock recorders so Boot 2 proves schedulers auto-open before any HTTP visit.
	setLastDailyDate(t, filepath.Join(usersDir, "alice", "braveduck.db"), "")
	setLastDailyDate(t, filepath.Join(usersDir, "bob", "braveduck.db"), "")
	aliceHook.Reset()
	bobBeforeBoot2 := len(bobSMTP.Emails())

	_ = startHostedServer(t, hostedServerOpts{UsersDir: usersDir, Owner: "alice"})
	aliceHook.WaitFor(t, 1, hostedWaitTimeout)
	bobSMTP.WaitFor(t, bobBeforeBoot2+1, hostedWaitTimeout)
}

// --- F11: REST Auth, Security Headers & Embedded Settings UI Bundle (5 tests) ---

func TestTier1_F11_NotificationsEndpointsRequireBearerToken(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	endpoints := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/notifications", ""},
		{http.MethodPut, "/api/notifications", `{"enabled":false}`},
		{http.MethodPost, "/api/notifications/test", `{"channel":"ntfy"}`},
	}

	for _, ep := range endpoints {
		for _, auth := range []string{"", "Bearer wrong-token-000"} {
			var r io.Reader
			if ep.body != "" {
				r = strings.NewReader(ep.body)
			}
			code, _, raw, err := srv.client.DoRaw(ep.method, ep.path, r, map[string]string{"Authorization": auth})
			if err != nil {
				t.Fatalf("%s %s err: %v", ep.method, ep.path, err)
			}
			if code != http.StatusUnauthorized {
				t.Fatalf("%s %s (auth=%q) = %d, want 401 (%s)", ep.method, ep.path, auth, code, string(raw))
			}
		}
	}
}

func TestTier1_F11_LoopbackHostGuardOnNotificationsAPI(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	code, _, raw, err := srv.client.DoRaw(http.MethodGet, "/api/notifications", nil, map[string]string{
		"Host": "evil.example:8080",
	})
	if err != nil {
		t.Fatalf("Host guard request failed: %v", err)
	}
	if code != http.StatusForbidden {
		t.Fatalf("non-loopback Host returned %d, want 403 (%s)", code, string(raw))
	}
}

func TestTier1_F11_BoardHTMLHasTokenAndSecurityHeaders(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	code, hdr, raw, err := srv.client.DoRaw(http.MethodGet, "/", nil, map[string]string{"Authorization": ""})
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	if code != http.StatusOK {
		t.Fatalf("GET / = %d", code)
	}
	if hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", hdr.Get("Cache-Control"))
	}
	if hdr.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("X-Frame-Options = %q, want DENY", hdr.Get("X-Frame-Options"))
	}
	if hdr.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", hdr.Get("X-Content-Type-Options"))
	}
	if hdr.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q, want no-referrer", hdr.Get("Referrer-Policy"))
	}
	if !tokenMetaRE.Match(raw) {
		t.Fatalf("GET / missing <meta name=\"braveduck-token\" content=\"...\">")
	}
}

func TestTier1_F11_EmbeddedUIBundleHasNotificationSettings(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{Lang: "en"})

	// Crawl index.html -> referenced /assets/*.js -> chunk imports (SettingsContent / NotificationsWindow).
	assetRE := regexp.MustCompile(`assets/[A-Za-z0-9_.-]+\.js`)
	_, _, indexRaw, err := srv.client.DoRaw(http.MethodGet, "/", nil, map[string]string{"Authorization": ""})
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}

	seen := map[string]bool{}
	queue := assetRE.FindAllString(string(indexRaw), -1)
	var allJS strings.Builder

	for len(queue) > 0 && len(seen) < 60 {
		asset := queue[0]
		queue = queue[1:]
		if seen[asset] {
			continue
		}
		seen[asset] = true
		code, _, jsRaw, err := srv.client.DoRaw(http.MethodGet, "/"+asset, nil, map[string]string{"Authorization": ""})
		if err != nil || code != http.StatusOK {
			continue
		}
		text := string(jsRaw)
		allJS.WriteString(text)
		allJS.WriteByte('\n')
		for _, sub := range assetRE.FindAllString(text, -1) {
			if !seen[sub] {
				queue = append(queue, sub)
			}
		}
	}

	bundle := allJS.String()
	for _, marker := range []string{"/api/notifications", "ntfy", "Telegram", "Zalo", "webhook"} {
		if !strings.Contains(strings.ToLower(bundle), strings.ToLower(marker)) {
			t.Fatalf("embedded JS bundle missing notification UI marker %q (scanned %d chunks)", marker, len(seen))
		}
	}
}

func TestTier1_F11_HealthzUnauthenticatedOK(t *testing.T) {
	t.Parallel()
	s := startSingleServer(t, singleServerOpts{})
	h := startHostedServer(t, hostedServerOpts{})

	for name, base := range map[string]string{"single": s.client.BaseURL, "hosted": h.BaseURL} {
		resp, err := http.Get(base + "/healthz")
		if err != nil {
			t.Fatalf("%s GET /healthz: %v", name, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"ok"`) {
			t.Fatalf("%s /healthz = %d %s", name, resp.StatusCode, string(body))
		}
	}
}

// Keep unused import check clean if rand/bytes referenced in future extensions.
var _ = rand.Reader
var _ = bytes.Compare
