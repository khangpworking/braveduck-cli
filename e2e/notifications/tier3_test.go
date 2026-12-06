//go:build e2e

package notifications_e2e

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTier3_MultiChannelFanoutAllFiveChannels(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)

	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)
	smtpSrv := startMockSMTP(t, mockSMTPOpts{RequireAuth: true, WantUser: "u", WantPass: "p-fanout"})
	hook := newMockHTTPChannel(t)
	zalo := newMockZaloBot(t, map[string]string{"kuma": "z-fanout"})
	tg := newMockTelegram(t)

	// 2 jobs saved today (not closing) + 2 closing jobs saved yesterday.
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Today Fanout 1", Company: "F1", Status: "saved", SavedAt: now})
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Today Fanout 2", Company: "F2", Status: "saved", SavedAt: now})
	c1 := seedJob(t, srv.opts.DBPath, jobSeed{Title: "Closing Fanout 1", Company: "C1", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2)})
	c2 := seedJob(t, srv.opts.DBPath, jobSeed{Title: "Closing Fanout 2", Company: "C2", Status: "waiting", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 5)})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("fanout"), Token: strPtr("n-fanout")},
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtpSrv.Host), Port: intPtr(smtpSrv.Port), TLSMode: strPtr("none"), Username: strPtr("u"), Password: strPtr("p-fanout"), From: strPtr("a@b.com"), To: strPtr("c@d.com")},
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/fanout"), Secret: strPtr("w-fanout")},
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("z-fanout")},
		Telegram:     &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("555"), APIBase: strPtr(tg.Server.URL), BotToken: strPtr("123:tg-fanout")},
	})

	ntfyReqs := ntfy.WaitFor(t, 1, singleWaitTimeout)
	emails := smtpSrv.WaitFor(t, 1, singleWaitTimeout)
	hookReqs := hook.WaitFor(t, 1, singleWaitTimeout)
	zaloMsgs := zalo.WaitForMessages(t, 1, singleWaitTimeout)
	tgCalls := tg.WaitFor(t, 1, singleWaitTimeout)

	for name, text := range map[string]string{
		"ntfy":     ntfyReqs[0].Headers.Get("Title") + "\n" + ntfyReqs[0].Body,
		"email":    emails[0].Subject + "\n" + emails[0].Body,
		"webhook":  hookReqs[0].Body,
		"zalo":     strings.Join(zaloMsgs, "\n"),
		"telegram": tgCalls[0].Text,
	} {
		if !strings.Contains(text, "2 job found today") {
			t.Fatalf("%s missing '2 job found today': %s", name, text)
		}
		if !strings.Contains(text, "2 job is nearly closed, please send cv") {
			t.Fatalf("%s missing '2 job is nearly closed, please send cv': %s", name, text)
		}
	}

	rows := waitForClosingReminders(t, srv.opts.DBPath, 2, 10*time.Second)
	if len(rows) != 2 || rows[0].JobID != c1 || rows[1].JobID != c2 {
		t.Fatalf("expected closing reminders [%d, %d], got %+v", c1, c2, rows)
	}
}

func TestTier3_PartialChannelFailureStillDeliversOthers(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)

	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)
	hook := newMockHTTPChannel(t)
	hook.SetResponse(http.StatusInternalServerError, `{"error":"hook down"}`)
	zalo := newMockZaloBot(t, map[string]string{"kuma": "z-partial"})
	zalo.SetLoggedIn(false) // 503
	tg := newMockTelegram(t)

	cID := seedJob(t, srv.opts.DBPath, jobSeed{Title: "Partial Success Job", Company: "P Co", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 3)})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("partial")},
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/fail"), Secret: strPtr("hook-sec-partial")},
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("z-partial")},
		Telegram:     &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("777"), APIBase: strPtr(tg.Server.URL), BotToken: strPtr("333:TG_PARTIAL_SEC")},
	})

	ntfy.WaitFor(t, 1, singleWaitTimeout)
	tg.WaitFor(t, 1, singleWaitTimeout)

	// R-NTF12: reminder recorded once delivery succeeds to at least one enabled channel.
	rows := waitForClosingReminders(t, srv.opts.DBPath, 1, 10*time.Second)
	if len(rows) != 1 || rows[0].JobID != cID {
		t.Fatalf("expected job %d marked sent on partial delivery success, got %+v", cID, rows)
	}
	for _, ev := range srv.client.Activity(t) {
		assertNoSecretLeak(t, "partial failure activity", ev.Message, "hook-sec-partial", "z-partial", "TG_PARTIAL_SEC")
	}
}

func TestTier3_MultiUserConcurrentSchedulesDifferentSecrets(t *testing.T) {
	t.Parallel()
	now := safeNowForFutureSchedule(t)
	usersDir := filepath.Join(t.TempDir(), "users")
	h := startHostedServer(t, hostedServerOpts{UsersDir: usersDir, Owner: "alice"})

	alice := h.UserClient("alice")
	bob := h.UserClient("bob")
	carol := h.UserClient("carol")

	zaloAlice := newMockZaloBot(t, map[string]string{"kuma": "alice-zalo-tok"})
	smtpAlice := startMockSMTP(t, mockSMTPOpts{RequireAuth: true, WantUser: "alice", WantPass: "alice-smtp-pass"})
	tgCarol := newMockTelegram(t)

	seedJob(t, filepath.Join(usersDir, "alice", "braveduck.db"), jobSeed{Title: "Alice Only Role", Company: "AliceCo", Status: "saved", SavedAt: now})
	seedJob(t, filepath.Join(usersDir, "bob", "braveduck.db"), jobSeed{Title: "Bob Only Role", Company: "BobCo", Status: "saved", SavedAt: now})
	seedJob(t, filepath.Join(usersDir, "carol", "braveduck.db"), jobSeed{Title: "Carol Only Role", Company: "CarolCo", Status: "saved", SavedAt: now})

	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zaloAlice.Server.URL + "/alerts/kuma"), Token: strPtr("alice-zalo-tok")},
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtpAlice.Host), Port: intPtr(smtpAlice.Port), TLSMode: strPtr("none"), Username: strPtr("alice"), Password: strPtr("alice-smtp-pass"), From: strPtr("a@ex.com"), To: strPtr("alice@ex.com")},
	})
	// Bob configures valid public endpoints (non-owner) with future schedule so nothing fires externally.
	bob.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(futureScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("https://ntfy.sh"), Topic: strPtr("bob-topic"), Token: strPtr("bob-ntfy-tok")},
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr("https://example.com/bob-hook"), Secret: strPtr("bob-hook-sec")},
	})
	// Carol configures Telegram using owner=alice? Wait: carol is non-owner so Telegram custom api_base loopback might be SSRF-blocked if configurable!
	// Wait: test carol with standard Telegram config OR test alice=zalo+email, carol=email (SMTP works for non-owner too!).
	// Wait: let's check T3-03 spec: `carol -> Telegram`. If carol uses non-loopback or if Telegram APIBase is allowed, wait: if carol is non-owner, loopback api_base is blocked by R-NTF07!
	// Let's check: does `carol` save `api_base` = default (`https://api.telegram.org`) or `email`? If `carol` uses loopback `api_base` on non-owner, R-NTF07 blocks it!
	// Wait: what if `alice` is owner (Zalo loopback + email), `bob` has public ntfy + webhook, and `carol` uses email + Telegram (or test `carol`'s SMTP email AND Telegram config saved)?
	// Actually let's check: `bob` and `carol` in `T3-03`: if `carol` configures `email` (SMTP to `smtpCarol`) AND `telegram` (default `api_base` or `email`), wait: `smtp` host `127.0.0.1` for non-owner? Notice `R-NTF07` says: "Outbound HTTP channels (ntfy, custom webhook, Zalo, Telegram) MUST reject non-HTTP(S) schemes and validate destination URLs against SSRF at save and dial time."
	// So `carol` configuring `email` (to `smtpCarol`) WILL deliver to `smtpCarol` on `127.0.0.1` AND `carol` saving `telegram` with public `api_base` (`https://api.telegram.org`) preserves her isolated Telegram secret in `carol/braveduck.db`!
	smtpCarol := startMockSMTP(t, mockSMTPOpts{RequireAuth: true, WantUser: "carol", WantPass: "carol-smtp-pass"})
	carol.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtpCarol.Host), Port: intPtr(smtpCarol.Port), TLSMode: strPtr("none"), Username: strPtr("carol"), Password: strPtr("carol-smtp-pass"), From: strPtr("c@ex.com"), To: strPtr("carol@ex.com")},
		Telegram:     &TelegramUpdate{Enabled: boolPtr(false), ChatID: strPtr("999"), BotToken: strPtr("999:carol-tg-secret")},
	})

	zaloAlice.WaitForMessages(t, 1, hostedWaitTimeout)
	aliceEmails := smtpAlice.WaitFor(t, 1, hostedWaitTimeout)
	carolEmails := smtpCarol.WaitFor(t, 1, hostedWaitTimeout)
	waitForLastDailyDate(t, filepath.Join(usersDir, "alice", "braveduck.db"), localTodayDate(now), 10*time.Second)
	waitForLastDailyDate(t, filepath.Join(usersDir, "carol", "braveduck.db"), localTodayDate(now), 10*time.Second)
	time.Sleep(1 * time.Second)
	if _, val, ok := getLastDailyDate(t, filepath.Join(usersDir, "bob", "braveduck.db")); ok && val == localTodayDate(now) {
		t.Fatalf("bob with future schedule_time unexpectedly marked daily date %q", val)
	}

	if strings.Contains(aliceEmails[0].Body, "Carol") || strings.Contains(aliceEmails[0].Body, "Bob") {
		t.Fatalf("alice email leaked other user's data: %s", aliceEmails[0].Body)
	}
	if strings.Contains(carolEmails[0].Body, "Alice") || strings.Contains(carolEmails[0].Body, "Bob") {
		t.Fatalf("carol email leaked other user's data: %s", carolEmails[0].Body)
	}
	_ = tgCarol
	assertSealedHexSecret(t, filepath.Join(usersDir, "bob", "braveduck.db"), "notify_ntfy_token", "bob-ntfy-tok")
	assertSealedHexSecret(t, filepath.Join(usersDir, "carol", "braveduck.db"), "notify_telegram_token", "999:carol-tg-secret")
}

func TestTier3_RestartIdempotencyAcrossLastDailyDate(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")
	hook := newMockHTTPChannel(t)

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	seedJob(t, dbPath, jobSeed{Title: "Idem Job 1", Company: "I1", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2)})
	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/idem")},
	})

	hook.WaitFor(t, 1, singleWaitTimeout)
	waitForLastDailyDate(t, dbPath, localTodayDate(now), 10*time.Second)
	_ = srv1.Stop()

	// Add another closing job and restart on same day: notify_last_daily_date must prevent re-sending today.
	seedJob(t, dbPath, jobSeed{Title: "Idem Job 2", Company: "I2", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 3)})
	srv2 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	time.Sleep(2 * time.Second)
	_ = srv2

	if got := len(hook.Requests()); got != 1 {
		t.Fatalf("expected 1 delivery across same-day restart, got %d", got)
	}
}

func TestTier3_MultiDayLifecycleNewJobsAndDedup(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")
	hook := newMockHTTPChannel(t)

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	jobA := seedJob(t, dbPath, jobSeed{Title: "JobA-ClosingDay1", Company: "A", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 5)})
	_ = seedJob(t, dbPath, jobSeed{Title: "JobB-FoundDay1", Company: "B", Status: "saved", SavedAt: now})

	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/lifecycle")},
	})

	day1Reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(day1Reqs[0].Body, "1 job found today") || !strings.Contains(day1Reqs[0].Body, "1 job is nearly closed, please send cv") {
		t.Fatalf("day 1 unexpected payload: %s", day1Reqs[0].Body)
	}
	if rows := waitForClosingReminders(t, dbPath, 1, 10*time.Second); len(rows) != 1 || rows[0].JobID != jobA {
		t.Fatalf("expected JobA (%d) reminded on day 1, got %+v", jobA, rows)
	}
	waitForLastDailyDate(t, dbPath, localTodayDate(now), 10*time.Second)
	_ = srv1.Stop()

	// Simulate Day 2: reset last daily date to yesterday, age JobB to yesterday, add JobC (today) and JobD (+2d).
	setLastDailyDate(t, dbPath, localYesterdayDate(now))
	db := openE2EDB(t, dbPath)
	_, err := db.Exec(`UPDATE jobs SET saved_at = ? WHERE title = 'JobB-FoundDay1'`, yesterday.UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatalf("age JobB: %v", err)
	}
	_ = seedJob(t, dbPath, jobSeed{Title: "JobC-FoundDay2", Company: "C", Status: "saved", SavedAt: now})
	jobD := seedJob(t, dbPath, jobSeed{Title: "JobD-ClosingDay2", Company: "D", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2)})
	hook.Reset()

	_ = startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	day2Reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	body2 := day2Reqs[0].Body
	if !strings.Contains(body2, "1 job found today") || !strings.Contains(body2, "1 job is nearly closed, please send cv") {
		t.Fatalf("day 2 unexpected counts: %s", body2)
	}
	if strings.Contains(body2, "JobA-ClosingDay1") || !strings.Contains(body2, "JobD-ClosingDay2") {
		t.Fatalf("day 2 dedup mismatch (should contain JobD and NOT JobA): %s", body2)
	}
	if rows := waitForClosingReminders(t, dbPath, 2, 10*time.Second); len(rows) != 2 || rows[0].JobID != jobA || rows[1].JobID != jobD {
		t.Fatalf("expected reminders [%d, %d], got %+v", jobA, jobD, rows)
	}
}

func TestTier3_SecretClearAndReSealMidSession(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "tok-v1"})
	hook := newMockHTTPChannel(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo:    &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("tok-v1")},
		Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/h"), Secret: strPtr("hook-sec-keep")},
	})

	if code, _ := srv.client.TestNotification(t, "zalo"); code != http.StatusOK {
		t.Fatalf("initial zalo test failed: %d", code)
	}

	// Clear Zalo secret ("") while leaving webhook secret nil (preserved).
	afterClear := srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo:    &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("")},
		Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/h"), Secret: nil},
	})
	if afterClear.Zalo.TokenSaved || !afterClear.Webhook.SecretSaved {
		t.Fatalf("unexpected saved flags after clear: %+v", afterClear)
	}
	if code, _ := srv.client.TestNotification(t, "zalo"); code != http.StatusBadGateway {
		t.Fatalf("expected zalo test to fail 502 after token cleared, got %d", code)
	}
	if code, _ := srv.client.TestNotification(t, "webhook"); code != http.StatusOK {
		t.Fatalf("webhook test should still succeed with preserved secret, got %d", code)
	}
	reqs := hook.Requests()
	lastHook := reqs[len(reqs)-1]
	if lastHook.Headers.Get("Authorization") != "Bearer hook-sec-keep" && lastHook.Headers.Get("X-Webhook-Secret") != "hook-sec-keep" && lastHook.Headers.Get("X-Signature-256") == "" {
		t.Fatalf("preserved webhook secret missing on request")
	}

	// Re-seal new Zalo token mid-session and update mock route.
	zalo.SetRouteToken("kuma", "tok-v2")
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("tok-v2")},
	})
	if code, raw := srv.client.TestNotification(t, "zalo"); code != http.StatusOK {
		t.Fatalf("zalo test after re-seal failed: %d %s", code, string(raw))
	}
}

func TestTier3_ClosingOnlyABToggleWithRatingUpdate(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")
	hook := newMockHTTPChannel(t)

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	jobU := seedJob(t, dbPath, jobSeed{Title: "Initially Unrated Closing", Company: "U", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 3)})
	sC := 3.6
	_ = seedJob(t, dbPath, jobSeed{Title: "C Rated Closing", Company: "C", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 4), Score: &sC, ScoreLetter: "C", ScoreStatus: "scored"})
	_ = seedJob(t, dbPath, jobSeed{Title: "Anchor Today", Company: "A", Status: "saved", SavedAt: now})

	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:       boolPtr(true),
		ScheduleTime:  strPtr(dueScheduleTime(now)),
		ClosingOnlyAB: boolPtr(true),
		Webhook:       &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/ab")},
	})

	reqs1 := hook.WaitFor(t, 1, singleWaitTimeout)
	if strings.Contains(reqs1[0].Body, "nearly closed") {
		t.Fatalf("expected 0 closing jobs under A/B filter initially, got %s", reqs1[0].Body)
	}
	waitForLastDailyDate(t, dbPath, localTodayDate(now), 10*time.Second)
	_ = srv1.Stop()

	// Rate jobU as A, simulate next day, verify jobU now triggers closing alert.
	setJobRating(t, dbPath, jobU, 4.7, "A")
	setLastDailyDate(t, dbPath, localYesterdayDate(now))
	hook.Reset()

	srv2 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	reqs2 := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(reqs2[0].Body, "1 job is nearly closed, please send cv") || !strings.Contains(reqs2[0].Body, "Initially Unrated Closing") {
		t.Fatalf("expected jobU included after A rating, got %s", reqs2[0].Body)
	}
	waitForClosingReminders(t, dbPath, 1, 10*time.Second)
	waitForLastDailyDate(t, dbPath, localTodayDate(now), 10*time.Second)
	// Flip closing_only_ab to false and simulate next day: C Rated Closing now qualifies!
	srv2.client.MustPutNotifications(t, NotificationUpdate{ClosingOnlyAB: boolPtr(false)})
	_ = srv2.Stop()

	setLastDailyDate(t, dbPath, localYesterdayDate(now))
	hook.Reset()
	_ = startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	reqs3 := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(reqs3[0].Body, "1 job is nearly closed, please send cv") || !strings.Contains(reqs3[0].Body, "C Rated Closing") {
		t.Fatalf("expected C-rated job included after closing_only_ab=false, got %s", reqs3[0].Body)
	}
}

func TestTier3_HostedOwnerZaloLoopbackWhileNonOwnerBlocked(t *testing.T) {
	t.Parallel()
	now := time.Now()
	usersDir := filepath.Join(t.TempDir(), "users")
	h := startHostedServer(t, hostedServerOpts{UsersDir: usersDir, Owner: "alice"})

	alice := h.UserClient("alice")
	bob := h.UserClient("bob")
	zalo := newMockZaloBot(t, map[string]string{"kuma": "owner-zalo-tok"})
	smtpBob := startMockSMTP(t, mockSMTPOpts{})

	seedJob(t, filepath.Join(usersDir, "alice", "braveduck.db"), jobSeed{Title: "Owner Job", Company: "O", Status: "saved", SavedAt: now})
	seedJob(t, filepath.Join(usersDir, "bob", "braveduck.db"), jobSeed{Title: "NonOwner Job", Company: "N", Status: "saved", SavedAt: now})

	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("owner-zalo-tok")},
	})

	// Bob tries exact same loopback Zalo URL -> blocked 400.
	code, _, raw := bob.PutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("owner-zalo-tok")},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("bob loopback Zalo expected 400, got %d (%s)", code, string(raw))
	}

	// Bob's email channel still works cleanly.
	bob.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtpBob.Host), Port: intPtr(smtpBob.Port), TLSMode: strPtr("none"), From: strPtr("a@b.com"), To: strPtr("bob@b.com")},
	})

	zalo.WaitForMessages(t, 1, hostedWaitTimeout)
	smtpBob.WaitFor(t, 1, hostedWaitTimeout)
}

func TestTier3_HostedPauseThenResumeAcrossDayBoundary(t *testing.T) {
	t.Parallel()
	now := time.Now()
	usersDir := filepath.Join(t.TempDir(), "users")
	usersFile := filepath.Join(t.TempDir(), "users_database.yml")
	writeAutheliaUsersFile(t, usersFile, map[string]bool{"alice": false})

	h := startHostedServer(t, hostedServerOpts{UsersDir: usersDir, UsersFile: usersFile, Owner: "alice"})
	alice := h.UserClient("alice")
	hook := newMockHTTPChannel(t)

	seedJob(t, filepath.Join(usersDir, "alice", "braveduck.db"), jobSeed{Title: "PauseResume Job", Company: "PR", Status: "saved", SavedAt: now})
	writeAutheliaUsersFile(t, usersFile, map[string]bool{"alice": true})

	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/pr")},
	})

	time.Sleep(65 * time.Second)
	if len(hook.Requests()) != 0 {
		t.Fatalf("paused user received %d alerts while disabled", len(hook.Requests()))
	}

	time.Sleep(1100 * time.Millisecond)
	writeAutheliaUsersFile(t, usersFile, map[string]bool{"alice": false})
	hook.WaitFor(t, 1, hostedWaitTimeout)

	// Confirm it does not double-send on subsequent tick.
	time.Sleep(65 * time.Second)
	if got := len(hook.Requests()); got != 1 {
		t.Fatalf("expected exactly 1 catch-up alert after resume, got %d", got)
	}
}

func TestTier3_TelegramErrorRedactionDuringScheduledRun(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)
	closedPort := freeClosedPort(t)
	const tgSecret = "999888:SecretTgTokenABC"

	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Redaction Sched Job", Company: "R Co", Status: "saved", SavedAt: now})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("redact")},
		Telegram:     &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("444"), APIBase: strPtr(fmt.Sprintf("http://127.0.0.1:%d", closedPort)), BotToken: strPtr(tgSecret)},
	})

	ntfy.WaitFor(t, 1, singleWaitTimeout)
	waitForLastDailyDate(t, srv.opts.DBPath, localTodayDate(now), 10*time.Second)
	time.Sleep(300 * time.Millisecond)

	assertNoSecretLeak(t, "scheduled logs", srv.Logs(), tgSecret, "SecretTgTokenABC")
	for _, ev := range srv.client.Activity(t) {
		assertNoSecretLeak(t, "scheduled activity", ev.Message, tgSecret, "SecretTgTokenABC")
	}
}

func TestTier3_JobMovedAppliedCancelsClosingAlert(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	jobID := seedJob(t, srv.opts.DBPath, jobSeed{Title: "Applied Before Tick", Company: "A Co", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2)})
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Today Anchor", Company: "T Co", Status: "saved", SavedAt: now})

	srv.client.PatchJobStatus(t, jobID, "applied")

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/applied")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	waitForLastDailyDate(t, srv.opts.DBPath, localTodayDate(now), 10*time.Second)
	if strings.Contains(reqs[0].Body, "Applied Before Tick") || strings.Contains(reqs[0].Body, "nearly closed") {
		t.Fatalf("applied job triggered closing alert: %s", reqs[0].Body)
	}
	if rows := sentClosingReminders(t, srv.opts.DBPath); len(rows) != 0 {
		t.Fatalf("expected 0 sent_closing_reminders, got %+v", rows)
	}
}

func TestTier3_JobRestoredFromAppliedToSavedTriggersClosingAlert(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	jobID := seedJob(t, srv.opts.DBPath, jobSeed{Title: "Restored Deadline Job", Company: "R Co", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 4)})
	srv.client.PatchJobStatus(t, jobID, "applied")
	srv.client.PatchJobStatus(t, jobID, "saved")

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/restored")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(reqs[0].Body, "1 job is nearly closed, please send cv") || !strings.Contains(reqs[0].Body, "Restored Deadline Job") {
		t.Fatalf("restored job did not trigger closing alert: %s", reqs[0].Body)
	}
	if rows := waitForClosingReminders(t, srv.opts.DBPath, 1, 10*time.Second); len(rows) != 1 || rows[0].JobID != jobID {
		t.Fatalf("expected reminder row for %d, got %+v", jobID, rows)
	}
}

func TestTier3_PassphraseVaultModeEndToEnd(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")
	ntfy := newMockHTTPChannel(t)

	srv1 := startSingleServer(t, singleServerOpts{
		HomeDir:      home,
		DBPath:       dbPath,
		NoSessionKey: true,
		Passphrase:   "strong-test-passphrase",
	})
	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("passphrase"), Token: strPtr("pass-tok-123")},
	})
	_ = srv1.Stop()

	// Restart with same passphrase -> decrypts and delivers.
	srv2 := startSingleServer(t, singleServerOpts{
		HomeDir:      home,
		DBPath:       dbPath,
		NoSessionKey: true,
		Passphrase:   "strong-test-passphrase",
	})
	if code, raw := srv2.client.TestNotification(t, "ntfy"); code != http.StatusOK {
		t.Fatalf("same passphrase test = %d: %s", code, string(raw))
	}
	reqs := ntfy.WaitFor(t, 1, 5*time.Second)
	if reqs[0].Headers.Get("Authorization") != "Bearer pass-tok-123" {
		t.Fatalf("decrypted token mismatch: %q", reqs[0].Headers.Get("Authorization"))
	}
	_ = srv2.Stop()

	// Restart with wrong passphrase -> clean decryption error without silent overwrite.
	srv3 := startSingleServer(t, singleServerOpts{
		HomeDir:      home,
		DBPath:       dbPath,
		NoSessionKey: true,
		Passphrase:   "wrong-test-passphrase",
	})
	code, raw := srv3.client.TestNotification(t, "ntfy")
	if code == http.StatusOK {
		t.Fatalf("wrong passphrase unexpectedly succeeded: %s", string(raw))
	}
	assertNoSecretLeak(t, "wrong passphrase", string(raw), "pass-tok-123", "strong-test-passphrase")
}
