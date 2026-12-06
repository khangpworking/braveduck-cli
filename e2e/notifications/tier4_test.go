//go:build e2e

package notifications_e2e

import (
	"bytes"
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

func TestTier4_SoloUserEveningDigestJourney(t *testing.T) {
	t.Parallel()
	now := time.Now()
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")

	ntfy := newMockHTTPChannel(t)
	smtpSrv := startMockSMTP(t, mockSMTPOpts{RequireAuth: true, WantUser: "solo", WantPass: "solo-smtp-secret"})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "solo-zalo-secret"})

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})

	// Step 1: Verify /healthz and embedded board HTML + braveduck-token discovery already succeeded.
	code, _, _, err := srv1.client.DoRaw(http.MethodGet, "/healthz", nil, map[string]string{"Authorization": ""})
	if err != nil || code != http.StatusOK {
		t.Fatalf("/healthz = %d (%v)", code, err)
	}

	// Step 2: Configure ntfy + email + zalo + due daily schedule via REST.
	cfg := srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("solo-evening"), Token: strPtr("solo-ntfy-secret")},
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtpSrv.Host), Port: intPtr(smtpSrv.Port), TLSMode: strPtr("none"), Username: strPtr("solo"), Password: strPtr("solo-smtp-secret"), From: strPtr("alerts@solo.local"), To: strPtr("user@solo.local")},
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("solo-zalo-secret")},
	})
	if !cfg.Ntfy.TokenSaved || !cfg.Email.PasswordSaved || !cfg.Zalo.TokenSaved {
		t.Fatalf("expected all 3 secrets saved: %+v", cfg)
	}

	// Step 3: Paste 3 jobs via POST /api/jobs, marking one as closing in 4 days.
	_ = srv1.client.CreateJob(t, "Senior Go Backend Engineer at DuckTech\nHa Noi, 40M VND")
	_ = srv1.client.CreateJob(t, "Distributed Systems Engineer at CloudVN\nHo Chi Minh, 55M VND")
	j3 := srv1.client.CreateJob(t, "Staff SRE Engineer at FinPay\nHa Noi, 60M VND, deadline soon")
	setJobFields(t, dbPath, j3.ID, now, expireOffsetDate(now, 4), nil, "", "")

	// Step 4: Wait for live scheduler tick and verify all 3 channels receive both digests.
	ntfyReqs := ntfy.WaitFor(t, 1, singleWaitTimeout)
	emails := smtpSrv.WaitFor(t, 1, singleWaitTimeout)
	zaloMsgs := zalo.WaitForMessages(t, 1, singleWaitTimeout)

	for ch, msg := range map[string]string{
		"ntfy":  ntfyReqs[0].Headers.Get("Title") + "\n" + ntfyReqs[0].Body,
		"email": emails[0].Subject + "\n" + emails[0].Body,
		"zalo":  strings.Join(zaloMsgs, "\n"),
	} {
		if !strings.Contains(msg, "3 job found today") {
			t.Fatalf("%s missing '3 job found today': %s", ch, msg)
		}
		if !strings.Contains(msg, "1 job is nearly closed, please send cv") {
			t.Fatalf("%s missing '1 job is nearly closed, please send cv': %s", ch, msg)
		}
	}

	// Step 5: Inspect SQLite settings (sealed blobs), last_daily_date, & sent_closing_reminders.
	assertSealedHexSecret(t, dbPath, "notify_ntfy_token", "solo-ntfy-secret")
	assertSealedHexSecret(t, dbPath, "notify_smtp_pass", "solo-smtp-secret")
	assertSealedHexSecret(t, dbPath, "notify_zalo_token", "solo-zalo-secret")
	waitForLastDailyDate(t, dbPath, localTodayDate(now), 10*time.Second)
	if rows := waitForClosingReminders(t, dbPath, 1, 10*time.Second); len(rows) != 1 || rows[0].JobID != j3.ID {
		t.Fatalf("expected reminder row for %d, got %+v", j3.ID, rows)
	}

	// Step 6: Restart server and verify idempotency (zero duplicate deliveries).
	if err := srv1.Stop(); err != nil {
		t.Fatalf("graceful stop: %v", err)
	}
	ntfy.Reset()
	zalo.Reset()

	_ = startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	time.Sleep(2 * time.Second)
	if len(ntfy.Requests()) != 0 || len(zalo.Messages()) != 0 || len(smtpSrv.Emails()) != 1 {
		t.Fatalf("duplicate alerts sent after same-day restart")
	}
}

func TestTier4_HostedMultiUserSharedServerJourney(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	usersDir := filepath.Join(t.TempDir(), "users")
	usersFile := filepath.Join(t.TempDir(), "users_database.yml")
	writeAutheliaUsersFile(t, usersFile, map[string]bool{
		"alice": false,
		"bob":   false,
		"carol": false,
	})

	h := startHostedServer(t, hostedServerOpts{
		UsersDir:  usersDir,
		UsersFile: usersFile,
		Owner:     "alice",
	})

	// Unauthenticated direct access must be rejected 403.
	resp, err := http.Get(h.BaseURL + "/api/notifications")
	if err != nil {
		t.Fatalf("direct GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthenticated hosted access = %d, want 403", resp.StatusCode)
	}

	alice := h.UserClient("alice")
	bob := h.UserClient("bob")
	carol := h.UserClient("carol")

	zaloAlice := newMockZaloBot(t, map[string]string{"kuma": "alice-z-tok"})
	smtpAlice := startMockSMTP(t, mockSMTPOpts{})
	smtpBob := startMockSMTP(t, mockSMTPOpts{})
	smtpCarol := startMockSMTP(t, mockSMTPOpts{})

	// Non-owner bob is blocked from loopback HTTP channels by SSRF policy.
	if code, _, raw := bob.PutNotifications(t, NotificationUpdate{
		Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8080/ssrf")},
	}); code != http.StatusBadRequest {
		t.Fatalf("bob loopback SSRF expected 400, got %d (%s)", code, string(raw))
	}

	// Disable carol via Authelia file before configuring schedules.
	writeAutheliaUsersFile(t, usersFile, map[string]bool{
		"alice": false,
		"bob":   false,
		"carol": true,
	})

	seedJob(t, filepath.Join(usersDir, "alice", "braveduck.db"), jobSeed{Title: "Alice Closing Job", Company: "ACo", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2)})
	seedJob(t, filepath.Join(usersDir, "bob", "braveduck.db"), jobSeed{Title: "Bob Today Job", Company: "BCo", Status: "saved", SavedAt: now})
	seedJob(t, filepath.Join(usersDir, "carol", "braveduck.db"), jobSeed{Title: "Carol Delayed Job", Company: "CCo", Status: "saved", SavedAt: now})

	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zaloAlice.Server.URL + "/alerts/kuma"), Token: strPtr("alice-z-tok")},
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtpAlice.Host), Port: intPtr(smtpAlice.Port), TLSMode: strPtr("none"), From: strPtr("a@h.local"), To: strPtr("alice@h.local")},
	})
	bob.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(false), URL: strPtr("https://ntfy.sh"), Topic: strPtr("bob-public"), Token: strPtr("bob-ntfy-tok")},
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtpBob.Host), Port: intPtr(smtpBob.Port), TLSMode: strPtr("none"), From: strPtr("b@h.local"), To: strPtr("bob@h.local")},
	})
	carol.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtpCarol.Host), Port: intPtr(smtpCarol.Port), TLSMode: strPtr("none"), From: strPtr("c@h.local"), To: strPtr("carol@h.local")},
		Telegram:     &TelegramUpdate{Enabled: boolPtr(false), ChatID: strPtr("111"), BotToken: strPtr("111:carol-tg-tok")},
	})

	zaloAlice.WaitForMessages(t, 1, hostedWaitTimeout)
	aliceEmails := smtpAlice.WaitFor(t, 1, hostedWaitTimeout)
	bobEmails := smtpBob.WaitFor(t, 1, hostedWaitTimeout)

	if len(smtpCarol.Emails()) != 0 {
		t.Fatalf("disabled user carol received %d email(s) while paused", len(smtpCarol.Emails()))
	}
	if !strings.Contains(aliceEmails[0].Body, "Alice Closing Job") || strings.Contains(aliceEmails[0].Body, "Bob") {
		t.Fatalf("alice email isolation violation: %s", aliceEmails[0].Body)
	}
	if !strings.Contains(bobEmails[0].Body, "1 job found today") || strings.Contains(bobEmails[0].Body, "Alice") {
		t.Fatalf("bob email isolation violation: %s", bobEmails[0].Body)
	}

	// Re-enable carol and verify catch-up delivery.
	time.Sleep(1100 * time.Millisecond)
	writeAutheliaUsersFile(t, usersFile, map[string]bool{
		"alice": false,
		"bob":   false,
		"carol": false,
	})
	smtpCarol.WaitFor(t, 1, hostedWaitTimeout)

	// Verify per-user session.key uniqueness.
	kA, _ := os.ReadFile(filepath.Join(usersDir, "alice", "session.key"))
	kB, _ := os.ReadFile(filepath.Join(usersDir, "bob", "session.key"))
	kC, _ := os.ReadFile(filepath.Join(usersDir, "carol", "session.key"))
	if bytes.Equal(kA, kB) || bytes.Equal(kB, kC) || bytes.Equal(kA, kC) {
		t.Fatalf("expected distinct session.key per hosted user")
	}
}

func TestTier4_ClosingJobPipelineProgressionJourney(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")
	hook := newMockHTTPChannel(t)

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	sA, sB, sC := 4.8, 4.2, 3.6
	j1 := seedJob(t, dbPath, jobSeed{Title: "Pipeline Job 1 (A,+2d)", Company: "P1", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2), Score: &sA, ScoreLetter: "A", ScoreStatus: "scored"})
	j2 := seedJob(t, dbPath, jobSeed{Title: "Pipeline Job 2 (B,+6d)", Company: "P2", Status: "waiting", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 6), Score: &sB, ScoreLetter: "B", ScoreStatus: "scored"})
	j3 := seedJob(t, dbPath, jobSeed{Title: "Pipeline Job 3 (A,+9d)", Company: "P3", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 9), Score: &sA, ScoreLetter: "A", ScoreStatus: "scored"})
	j4 := seedJob(t, dbPath, jobSeed{Title: "Pipeline Job 4 (C,+3d)", Company: "P4", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 3), Score: &sC, ScoreLetter: "C", ScoreStatus: "scored"})

	// Day 1: closing_only_ab = true -> alerts ONLY Job1 & Job2.
	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:       boolPtr(true),
		ScheduleTime:  strPtr(dueScheduleTime(now)),
		ClosingOnlyAB: boolPtr(true),
		Webhook:       &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/pipeline")},
	})
	d1 := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(d1[0].Body, "2 job is nearly closed, please send cv") ||
		!strings.Contains(d1[0].Body, "Pipeline Job 1") ||
		!strings.Contains(d1[0].Body, "Pipeline Job 2") ||
		strings.Contains(d1[0].Body, "Pipeline Job 3") ||
		strings.Contains(d1[0].Body, "Pipeline Job 4") {
		t.Fatalf("Day 1 unexpected closing alert: %s", d1[0].Body)
	}
	waitForClosingReminders(t, dbPath, 2, 10*time.Second)
	waitForLastDailyDate(t, dbPath, localTodayDate(now), 10*time.Second)

	// User applies to Job1, deletes Job2, and disables closing_only_ab.
	srv1.client.PatchJobStatus(t, j1, "applied")
	srv1.client.DeleteJob(t, j2)
	srv1.client.MustPutNotifications(t, NotificationUpdate{ClosingOnlyAB: boolPtr(false)})
	_ = srv1.Stop()

	// Day 2: advance Job3 to +8d (still outside 7d window!), reset last daily date -> alerts ONLY Job4.
	setJobFields(t, dbPath, j3, yesterday, expireOffsetDate(now, 8), &sA, "A", "scored")
	setLastDailyDate(t, dbPath, localYesterdayDate(now))
	hook.Reset()

	srv2 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	d2 := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(d2[0].Body, "1 job is nearly closed, please send cv") ||
		!strings.Contains(d2[0].Body, "Pipeline Job 4") ||
		strings.Contains(d2[0].Body, "Pipeline Job 3") {
		t.Fatalf("Day 2 unexpected closing alert: %s", d2[0].Body)
	}
	waitForClosingReminders(t, dbPath, 2, 10*time.Second)
	waitForLastDailyDate(t, dbPath, localTodayDate(now), 10*time.Second)
	_ = srv2.Stop()

	// Day 3: Job3 enters +7d window -> alerts ONLY Job3; Job4 already reminded once so excluded.
	setJobFields(t, dbPath, j3, yesterday, expireOffsetDate(now, 7), &sA, "A", "scored")
	setLastDailyDate(t, dbPath, localYesterdayDate(now))
	hook.Reset()

	_ = startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	d3 := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(d3[0].Body, "1 job is nearly closed, please send cv") ||
		!strings.Contains(d3[0].Body, "Pipeline Job 3") ||
		strings.Contains(d3[0].Body, "Pipeline Job 4") {
		t.Fatalf("Day 3 unexpected closing alert: %s", d3[0].Body)
	}
	waitForClosingReminders(t, dbPath, 3, 10*time.Second)
	_ = j4
}

func TestTier4_ChannelOutageRecoveryAndSecretRotationJourney(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})

	zalo := newMockZaloBot(t, map[string]string{"kuma": "zalo-old-secret"})
	zalo.SetLoggedIn(false) // 503 outage
	tg := newMockTelegram(t)
	tg.SetResponse(http.StatusUnauthorized, `{"ok":false,"description":"Unauthorized"}`, true)
	smtpSrv := startMockSMTP(t, mockSMTPOpts{RequireAuth: true, WantUser: "u", WantPass: "keep-email-pass"})

	const (
		zaloOld = "zalo-old-secret"
		zaloNew = "zalo-rotated-secret"
		tgOld   = "111:TG_REVOKED_OLD"
		tgNew   = "222:TG_ROTATED_NEW"
		mailPwd = "keep-email-pass"
	)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(false),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr(zaloOld)},
		Telegram:     &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("909"), APIBase: strPtr(tg.Server.URL), BotToken: strPtr(tgOld)},
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtpSrv.Host), Port: intPtr(smtpSrv.Port), TLSMode: strPtr("none"), Username: strPtr("u"), Password: strPtr(mailPwd), From: strPtr("a@b.com"), To: strPtr("c@d.com")},
	})

	// Test failing channels during outage: 502 with zero secret leakage.
	if code, raw := srv.client.TestNotification(t, "zalo"); code != http.StatusBadGateway {
		t.Fatalf("zalo 503 /test = %d, want 502", code)
	} else {
		assertNoSecretLeak(t, "zalo 503 /test", string(raw), zaloOld, mailPwd, tgOld)
	}
	if code, raw := srv.client.TestNotification(t, "telegram"); code != http.StatusBadGateway {
		t.Fatalf("telegram 401 /test = %d, want 502", code)
	} else {
		assertNoSecretLeak(t, "telegram 401 /test", string(raw), tgOld, "TG_REVOKED_OLD", mailPwd)
	}

	// Rotate Zalo & Telegram secrets while keeping Email password nil (untouched), bring mocks healthy.
	zalo.SetRouteToken("kuma", zaloNew)
	zalo.SetLoggedIn(true)
	tg.SetResponse(http.StatusOK, `{"ok":true,"result":{"message_id":2}}`, false)

	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Recovery Digest Job", Company: "Rec Co", Status: "saved", SavedAt: now})
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:  boolPtr(false),
		Zalo:     &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr(zaloNew)},
		Telegram: &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("909"), APIBase: strPtr(tg.Server.URL), BotToken: strPtr(tgNew)},
		Email:    &EmailUpdate{Password: nil},
	})

	for _, ch := range []string{"zalo", "telegram", "email"} {
		if code, raw := srv.client.TestNotification(t, ch); code != http.StatusOK {
			t.Fatalf("post-recovery /test %s = %d: %s", ch, code, string(raw))
		}
	}

	zalo.Reset()
	tg.Reset()
	if got := len(smtpSrv.Emails()); got != 1 {
		t.Fatalf("expected 1 email from /test before enabling scheduler, got %d", got)
	}

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled: boolPtr(true),
	})

	zalo.WaitForMessages(t, 1, singleWaitTimeout)
	tg.WaitFor(t, 1, singleWaitTimeout)
	smtpSrv.WaitFor(t, 2, singleWaitTimeout) // 1 from /test + 1 from scheduled digest
	waitForLastDailyDate(t, srv.opts.DBPath, localTodayDate(now), 10*time.Second)
}

func TestTier4_ZaloBotBridgeCompatibilityJourney(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "bridge-compat-tok"})

	// Verify /health state machine directly as part of bridge setup.
	hResp, err := http.Get(zalo.Server.URL + "/health")
	if err != nil || hResp.StatusCode != http.StatusOK {
		t.Fatalf("zalo-bot /health failed: %v", err)
	}
	_ = hResp.Body.Close()

	// Seed 15 closing jobs for a large digest.
	for i := 0; i < 15; i++ {
		seedJob(t, srv.opts.DBPath, jobSeed{
			Title:     fmt.Sprintf("Bridge Digest Role #%02d", i+1),
			Company:   fmt.Sprintf("Bridge Tech #%02d", i+1),
			Status:    "saved",
			SavedAt:   now,
			ExpiresAt: expireOffsetDate(now, i%7),
		})
	}

	// Simulate transient 503 on /test first, then recover.
	zalo.SetLoggedIn(false)
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(false),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("bridge-compat-tok")},
	})
	if code, _ := srv.client.TestNotification(t, "zalo"); code != http.StatusBadGateway {
		t.Fatalf("expected 502 on zalo-bot 503, got %d", code)
	}

	zalo.SetLoggedIn(true)
	zalo.Reset()
	srv.client.MustPutNotifications(t, NotificationUpdate{Enabled: boolPtr(true)})

	msgs := zalo.WaitForMessages(t, 1, singleWaitTimeout)
	waitForClosingReminders(t, srv.opts.DBPath, 15, 10*time.Second)
	waitForLastDailyDate(t, srv.opts.DBPath, localTodayDate(now), 10*time.Second)
	joined := strings.Join(msgs, "\n")
	if !strings.Contains(joined, "15 job found today") || !strings.Contains(joined, "15 job is nearly closed, please send cv") {
		t.Fatalf("15-job digest missing expected counts: %s", joined)
	}
	for i, req := range zalo.Requests() {
		if len(req.Body) > zaloMaxBodyBytes {
			t.Fatalf("zalo-bot request %d exceeded 64 KiB cap (%d bytes)", i, len(req.Body))
		}
		var bodyObj map[string]any
		if err := json.Unmarshal([]byte(req.Body), &bodyObj); err != nil || bodyObj["msg"] == nil {
			t.Fatalf("zalo-bot request %d invalid {\"msg\":...} JSON: %s", i, req.Body)
		}
	}
}

func TestTier4_BrowserUIConfigAndLiveServerJourney(t *testing.T) {
	t.Parallel()
	srvVI := startSingleServer(t, singleServerOpts{})
	srvEN := startSingleServer(t, singleServerOpts{Lang: "en"})

	// Check Vietnamese default & English lang HTML, security headers, and no-store cache.
	for name, tc := range map[string]struct {
		srv      *singleServer
		wantLang string
	}{
		"vi": {srvVI, `<html lang="vi">`},
		"en": {srvEN, `<html lang="en">`},
	} {
		code, hdr, htmlRaw, err := tc.srv.client.DoRaw(http.MethodGet, "/", nil, map[string]string{"Authorization": ""})
		if err != nil || code != http.StatusOK {
			t.Fatalf("%s GET /: %d (%v)", name, code, err)
		}
		if hdr.Get("Cache-Control") != "no-store" || hdr.Get("X-Frame-Options") != "DENY" || hdr.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s missing security/cache headers: %v", name, hdr)
		}
		if !strings.Contains(string(htmlRaw), tc.wantLang) {
			t.Fatalf("%s HTML missing %s", name, tc.wantLang)
		}
	}

	// Crawl embedded JS chunks to verify notification UI and Vietnamese strings exist.
	assetRE := regexp.MustCompile(`assets/[A-Za-z0-9_.-]+\.js`)
	_, _, indexRaw, _ := srvEN.client.DoRaw(http.MethodGet, "/", nil, map[string]string{"Authorization": ""})
	seen := map[string]bool{}
	queue := assetRE.FindAllString(string(indexRaw), -1)
	var jsAll strings.Builder
	for len(queue) > 0 && len(seen) < 60 {
		a := queue[0]
		queue = queue[1:]
		if seen[a] {
			continue
		}
		seen[a] = true
		c, _, b, err := srvEN.client.DoRaw(http.MethodGet, "/"+a, nil, map[string]string{"Authorization": ""})
		if err == nil && c == http.StatusOK {
			s := string(b)
			jsAll.WriteString(s)
			for _, sub := range assetRE.FindAllString(s, -1) {
				if !seen[sub] {
					queue = append(queue, sub)
				}
			}
		}
	}
	bundle := jsAll.String()
	for _, marker := range []string{"/api/notifications", "ntfy", "Telegram", "Zalo", "Thông báo"} {
		if !strings.Contains(bundle, marker) {
			t.Fatalf("embedded UI bundle missing %q", marker)
		}
	}

	// Execute full Settings UI API flow: GET -> PUT -> /test -> GET + /api/activity secret-hygiene check.
	ntfy := newMockHTTPChannel(t)
	const uiFlowTok = "ui-flow-secret-tok-77"
	_ = srvEN.client.GetNotifications(t)
	srvEN.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr("18:00"),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("ui-flow"), Token: strPtr(uiFlowTok)},
	})
	if code, raw := srvEN.client.TestNotification(t, "ntfy"); code != http.StatusOK {
		t.Fatalf("UI flow /test = %d: %s", code, string(raw))
	}
	after := srvEN.client.GetNotifications(t)
	if !after.Enabled || after.ScheduleTime != "18:00" || !after.Ntfy.Enabled || !after.Ntfy.TokenSaved {
		t.Fatalf("UI flow GET mismatch: %+v", after)
	}
	evs := srvEN.client.Activity(t)
	for _, ev := range evs {
		assertNoSecretLeak(t, "UI flow /api/activity", ev.Message, uiFlowTok)
	}
}

func TestTier4_GracefulShutdownAndCrashRecoveryJourney(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")

	// Phase 1: Graceful SIGINT shutdown exits cleanly (exit code 0).
	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(false),
		ScheduleTime: strPtr(dueScheduleTime(now)),
	})
	if err := srv1.Stop(); err != nil {
		t.Fatalf("expected clean exit code 0 on SIGINT, got: %v", err)
	}

	// Phase 2: Run live scheduler delivery, then simulate abrupt SIGKILL crash and verify WAL durability.
	hook := newMockHTTPChannel(t)
	srv2 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	jobID := seedJob(t, dbPath, jobSeed{
		Title:     "Crash Durable Closing Job",
		Company:   "WAL Corp",
		Status:    "saved",
		SavedAt:   yesterday,
		ExpiresAt: expireOffsetDate(now, 2),
	})
	srv2.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/wal")},
	})

	hook.WaitFor(t, 1, singleWaitTimeout)
	waitForLastDailyDate(t, dbPath, localTodayDate(now), 10*time.Second)
	waitForClosingReminders(t, dbPath, 1, 10*time.Second)

	// Abrupt SIGKILL.
	_ = srv2.Kill()

	// Reopen server & DB: WAL commits must retain both notify_last_daily_date and sent_closing_reminders,
	// and restarted scheduler must NOT duplicate today's alert.
	hook.Reset()
	srv3 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	time.Sleep(2 * time.Second)
	_ = srv3

	if len(hook.Requests()) != 0 {
		t.Fatalf("expected 0 duplicate alerts after SIGKILL recovery, got %d", len(hook.Requests()))
	}
	if _, dateVal, ok := getLastDailyDate(t, dbPath); !ok || dateVal != localTodayDate(now) {
		t.Fatalf("WAL recovery lost notify_last_daily_date: ok=%v val=%q", ok, dateVal)
	}
	if rows := sentClosingReminders(t, dbPath); len(rows) != 1 || rows[0].JobID != jobID {
		t.Fatalf("WAL recovery lost sent_closing_reminders for %d: %+v", jobID, rows)
	}
}

// Keep unused io import clean if needed.
var _ = io.EOF
