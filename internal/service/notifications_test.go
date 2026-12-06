package service

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

func notifySvc(t *testing.T) (*Service, *store.Store, string) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	dir := t.TempDir()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.key"), key, 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(st)
	s.SetDataDir(dir)
	return s, st, dir
}

type capturedHTTP struct {
	Path   string
	Header http.Header
	Body   string
}

func newCaptureServer(t *testing.T, status int, respBody string) (*httptest.Server, *[]capturedHTTP, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var reqs []capturedHTTP
	var stCode atomic.Int32
	stCode.Store(int32(status))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, capturedHTTP{
			Path:   r.URL.Path,
			Header: r.Header.Clone(),
			Body:   string(raw),
		})
		mu.Unlock()
		w.WriteHeader(int(stCode.Load()))
		if respBody != "" {
			_, _ = w.Write([]byte(respBody))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &reqs, &mu
}

func startPlainSMTP(t *testing.T) (host string, port int, messages *[]string, mu *sync.Mutex) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	addr := ln.Addr().(*net.TCPAddr)
	var msgs []string
	var m sync.Mutex

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				r := bufio.NewReader(conn)
				writeLine := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
				writeLine("220 localhost ESMTP test")
				inData := false
				var dataBuf strings.Builder
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					trimmed := strings.TrimRight(line, "\r\n")
					if inData {
						if trimmed == "." {
							inData = false
							m.Lock()
							msgs = append(msgs, dataBuf.String())
							m.Unlock()
							writeLine("250 OK")
							continue
						}
						dataBuf.WriteString(line)
						continue
					}
					upper := strings.ToUpper(trimmed)
					switch {
					case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
						writeLine("250-localhost")
						writeLine("250 AUTH PLAIN")
					case strings.HasPrefix(upper, "AUTH "):
						writeLine("235 Authentication successful")
					case strings.HasPrefix(upper, "MAIL FROM:"), strings.HasPrefix(upper, "RCPT TO:"):
						writeLine("250 OK")
					case upper == "DATA":
						inData = true
						dataBuf.Reset()
						writeLine("354 End data with <CR><LF>.<CR><LF>")
					case upper == "QUIT":
						writeLine("221 Bye")
						return
					default:
						writeLine("250 OK")
					}
				}
			}(c)
		}
	}()
	return "127.0.0.1", addr.Port, &msgs, &m
}

func freeClosedTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestNotificationDefaultsAndSealedSecrets(t *testing.T) {
	s, st, _ := notifySvc(t)
	ctx := context.Background()

	def, err := s.NotificationSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if def.Enabled || def.ScheduleTime != "09:00" || def.ClosingOnlyAB {
		t.Fatalf("unexpected defaults: %+v", def)
	}
	if def.Ntfy.TokenSaved || def.Email.PasswordSaved || def.Webhook.SecretSaved || def.Zalo.TokenSaved || def.Telegram.BotTokenSaved {
		t.Fatalf("expected all *_saved=false on fresh DB, got %+v", def)
	}

	const (
		ntfyTok = "ntfy-sec-1"
		smtpPwd = "smtp-sec-2"
		hookSec = "hook-sec-3"
		zaloTok = "zalo-sec-4"
		tgTok   = "111:tg-sec-5"
	)

	got, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Enabled:       ptr(true),
		ScheduleTime:  ptr("07:30"),
		ClosingOnlyAB: ptr(true),
		Ntfy:          &NtfyUpdate{Enabled: ptr(true), URL: ptr("http://127.0.0.1:8081"), Topic: ptr("jobs"), Priority: ptr("high"), Token: ptr(ntfyTok)},
		Email:         &EmailUpdate{Enabled: ptr(true), Host: ptr("127.0.0.1"), Port: ptr(2525), TLSMode: ptr("none"), Username: ptr("u"), Password: ptr(smtpPwd), From: ptr("a@b.com"), To: ptr("c@d.com")},
		Webhook:       &WebhookUpdate{Enabled: ptr(true), URL: ptr("http://127.0.0.1:8082/hook"), Secret: ptr(hookSec)},
		Zalo:          &ZaloUpdate{Enabled: ptr(true), EndpointURL: ptr("http://127.0.0.1:8790/alerts/kuma"), Token: ptr(zaloTok)},
		Telegram:      &TelegramUpdate{Enabled: ptr(true), ChatID: ptr("999"), APIBase: ptr("http://127.0.0.1:8083"), BotToken: ptr(tgTok)},
	})
	if err != nil {
		t.Fatalf("save all channels: %v", err)
	}
	if !got.Ntfy.TokenSaved || !got.Email.PasswordSaved || !got.Webhook.SecretSaved || !got.Zalo.TokenSaved || !got.Telegram.BotTokenSaved {
		t.Fatalf("expected all *_saved=true, got %+v", got)
	}

	rawJSON, _ := json.Marshal(got)
	for _, sec := range []string{ntfyTok, smtpPwd, hookSec, zaloTok, tgTok} {
		if strings.Contains(string(rawJSON), sec) {
			t.Fatalf("secret leaked in NotificationSettings: %s", rawJSON)
		}
	}

	// Verify sealed hex ciphertext in DB and per-slot AAD binding.
	slots := []struct {
		key, aad, want string
	}{
		{notifyNtfyTokenKey, notifyNtfyTokenAAD, ntfyTok},
		{notifySMTPPassKey, notifySMTPPassAAD, smtpPwd},
		{notifyWebhookSecretKey, notifyWebhookSecretAAD, hookSec},
		{notifyZaloTokenKey, notifyZaloTokenAAD, zaloTok},
		{notifyTelegramTokenKey, notifyTelegramTokenAAD, tgTok},
	}
	for _, sl := range slots {
		val, ok, err := st.Setting(ctx, sl.key)
		if err != nil || !ok || val == "" {
			t.Fatalf("missing sealed key %s: ok=%v err=%v", sl.key, ok, err)
		}
		if strings.Contains(val, sl.want) {
			t.Fatalf("plaintext secret stored in %s", sl.key)
		}
		if _, err := hex.DecodeString(val); err != nil {
			t.Fatalf("key %s is not valid hex: %v", sl.key, err)
		}
		plain, err := s.sealedSetting(ctx, sl.key, sl.aad)
		if err != nil || plain != sl.want {
			t.Fatalf("unseal %s = %q (%v), want %q", sl.key, plain, err, sl.want)
		}
		if _, err := s.sealedSetting(ctx, sl.key, "wrong-aad"); err == nil {
			t.Fatalf("expected AAD mismatch error for %s", sl.key)
		}
	}

	// nil preserves existing secret; "" clears it.
	beforeNtfyBlob, _, _ := st.Setting(ctx, notifyNtfyTokenKey)
	after, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Ntfy:    &NtfyUpdate{Token: nil},
		Webhook: &WebhookUpdate{Secret: ptr("")},
	})
	if err != nil {
		t.Fatalf("nil/empty update: %v", err)
	}
	if !after.Ntfy.TokenSaved || after.Webhook.SecretSaved {
		t.Fatalf("expected ntfy kept and webhook cleared, got %+v", after)
	}
	afterNtfyBlob, _, _ := st.Setting(ctx, notifyNtfyTokenKey)
	if afterNtfyBlob != beforeNtfyBlob {
		t.Fatalf("nil token rewrote ciphertext")
	}

	// Pre-trim whitespace/newline/control in secrets rejected atomically without touching DB.
	for _, bad := range []string{" tok", "tok ", "tok\t1", "tok\n1", "tok\r\n1", "tok\x001"} {
		_, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
			ScheduleTime: ptr("10:00"),
			Ntfy:         &NtfyUpdate{Token: ptr(bad)},
		})
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("bad secret %q: got %v, want ErrInvalid", bad, err)
		}
	}
	unchanged, _ := s.NotificationSettings(ctx)
	if unchanged.ScheduleTime != "07:30" {
		t.Fatalf("rejected update mutated schedule_time to %q", unchanged.ScheduleTime)
	}
}

func TestNotificationValidationAndZaloTelegramClearEdgeCases(t *testing.T) {
	s, _, _ := notifySvc(t)
	ctx := context.Background()

	// Strict HH:MM schedule_time validation.
	for _, bad := range []string{"", "9:05", "24:00", "12:60", "-1:00", "noon"} {
		if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{ScheduleTime: ptr(bad)}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("schedule_time %q: got %v, want ErrInvalid", bad, err)
		}
	}
	for _, okTime := range []string{"00:00", "23:59"} {
		got, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{ScheduleTime: ptr(okTime)})
		if err != nil || got.ScheduleTime != okTime {
			t.Fatalf("schedule_time %q failed: %+v %v", okTime, got, err)
		}
	}

	// Fresh enable with empty token -> ErrInvalid.
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: ptr(true), EndpointURL: ptr("http://127.0.0.1:8790/alerts/kuma"), Token: ptr("")},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("fresh zalo empty token = %v, want ErrInvalid", err)
	}
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Telegram: &TelegramUpdate{Enabled: ptr(true), ChatID: ptr("123"), BotToken: ptr("")},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("fresh telegram empty token = %v, want ErrInvalid", err)
	}

	// Clearing an already-saved Zalo token with "" while enabled succeeds, and TestNotificationChannel then fails non-ErrInvalid (502).
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: ptr(true), EndpointURL: ptr("http://127.0.0.1:8790/alerts/kuma"), Token: ptr("tok-v1")},
	}); err != nil {
		t.Fatal(err)
	}
	cleared, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: ptr(true), EndpointURL: ptr("http://127.0.0.1:8790/alerts/kuma"), Token: ptr("")},
	})
	if err != nil {
		t.Fatalf("clear saved zalo token failed: %v", err)
	}
	if cleared.Zalo.TokenSaved {
		t.Fatalf("expected zalo token_saved=false after clear")
	}
	err = s.TestNotificationChannel(ctx, NotificationTestRequest{Channel: "zalo"})
	if err == nil || errors.Is(err, ErrInvalid) {
		t.Fatalf("expected non-ErrInvalid delivery error for cleared zalo token, got %v", err)
	}

	// Unknown test channel returns ErrInvalid.
	if err := s.TestNotificationChannel(ctx, NotificationTestRequest{Channel: "slack"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown channel = %v, want ErrInvalid", err)
	}
}

func TestNotificationSSRFPolicyOwnerVsNonOwnerAndEmail(t *testing.T) {
	ctx := context.Background()

	// Non-owner hosted service blocks loopback HTTP (enabled or disabled) and private/metadata,
	// while permitting loopback SMTP and still blocking private/metadata SMTP.
	nonOwner, _, _ := notifySvc(t)
	nonOwner.SetHosted(HostedInfo{User: "bob", Owner: false})

	for _, upd := range []NotificationUpdate{
		{Ntfy: &NtfyUpdate{Enabled: ptr(true), URL: ptr("http://127.0.0.1:8080"), Topic: ptr("t")}},
		{Webhook: &WebhookUpdate{Enabled: ptr(false), URL: ptr("http://localhost:8080/hook")}},
		{Zalo: &ZaloUpdate{Enabled: ptr(true), EndpointURL: ptr("http://[::1]:8790/alerts/kuma"), Token: ptr("t")}},
		{Telegram: &TelegramUpdate{Enabled: ptr(true), ChatID: ptr("1"), APIBase: ptr("http://127.0.0.1:8099"), BotToken: ptr("1:t")}},
		{Webhook: &WebhookUpdate{Enabled: ptr(true), URL: ptr("http://169.254.169.254/latest")}},
		{Email: &EmailUpdate{Enabled: ptr(true), Host: ptr("10.0.0.1"), Port: ptr(25), TLSMode: ptr("none"), From: ptr("a@b.com"), To: ptr("c@d.com")}},
	} {
		if _, err := nonOwner.UpdateNotificationSettings(ctx, upd); !errors.Is(err, ErrInvalid) {
			t.Fatalf("non-owner SSRF update %+v = %v, want ErrInvalid", upd, err)
		}
	}

	if _, err := nonOwner.UpdateNotificationSettings(ctx, NotificationUpdate{
		Email: &EmailUpdate{Enabled: ptr(true), Host: ptr("127.0.0.1"), Port: ptr(2525), TLSMode: ptr("none"), From: ptr("a@b.com"), To: ptr("c@d.com")},
	}); err != nil {
		t.Fatalf("non-owner loopback SMTP failed: %v", err)
	}

	// Hosted owner allows loopback HTTP while still blocking metadata/RFC1918/CGNAT.
	owner, _, _ := notifySvc(t)
	owner.SetHosted(HostedInfo{User: "alice", Owner: true})
	if _, err := owner.UpdateNotificationSettings(ctx, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: ptr(true), EndpointURL: ptr("http://127.0.0.1:8790/alerts/kuma"), Token: ptr("tok")},
	}); err != nil {
		t.Fatalf("owner loopback zalo failed: %v", err)
	}
	if _, err := owner.UpdateNotificationSettings(ctx, NotificationUpdate{
		Webhook: &WebhookUpdate{Enabled: ptr(true), URL: ptr("http://100.64.0.1/hook")},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("owner CGNAT = %v, want ErrInvalid", err)
	}
}

func TestDailyNotificationsScheduleTimezoneFilteringAndDedup(t *testing.T) {
	s, st, _ := notifySvc(t)
	ctx := context.Background()

	loc := time.FixedZone("ICT", 7*3600)
	curNow := time.Date(2026, 12, 5, 8, 59, 0, 0, loc)
	s.now = func() time.Time { return curNow }

	hookSrv, hookReqs, hookMu := newCaptureServer(t, http.StatusOK, `{"ok":true}`)

	// Seed jobs:
	// - Yesterday 23:30 ICT (should NOT count in foundToday)
	// - Today 00:30 ICT (yesterday in UTC! SHOULD count in foundToday)
	// - Closing days 0 (expires today), 7 (expires in 7 days), 8 (excluded), -1 (excluded)
	// - Waiting stage closing in 3 days (included)
	// - Applied/Closed closing in 2 days (excluded)
	// - Legacy bare ISO deadline in 4 days (included)
	todayMidnight := time.Date(2026, 12, 5, 0, 0, 0, 0, loc)
	yesterday := todayMidnight.Add(-30 * time.Minute)
	todayEarly := todayMidnight.Add(30 * time.Minute)

	addAt := func(j jobs.Job, at time.Time) int64 {
		id, err := st.Add(ctx, j, at)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	_ = addAt(jobs.Job{Title: "Yesterday Late", Company: "Y", Status: jobs.StageSaved, ExpiresAt: "unknown"}, yesterday)
	_ = addAt(jobs.Job{Title: "Today Early", Company: "T", Status: jobs.StageSaved, ExpiresAt: ""}, todayEarly)
	idDay0 := addAt(jobs.Job{Title: "Day0 Job", Company: "D0", Status: jobs.StageSaved, ExpiresAt: "expire:2026-12-05"}, yesterday)
	idDay7 := addAt(jobs.Job{Title: "Day7 Job", Company: "D7", Status: jobs.StageWaiting, ExpiresAt: "expire:2026-12-12"}, yesterday)
	idBare := addAt(jobs.Job{Title: "Bare ISO Job", Company: "B", Status: jobs.StageSaved, ExpiresAt: "2026-12-09"}, yesterday)
	_ = addAt(jobs.Job{Title: "Day8 Job", Company: "D8", Status: jobs.StageSaved, ExpiresAt: "expire:2026-12-13"}, yesterday)
	_ = addAt(jobs.Job{Title: "DayNeg1 Job", Company: "DN", Status: jobs.StageSaved, ExpiresAt: "expire:2026-12-04"}, yesterday)
	_ = addAt(jobs.Job{Title: "Applied Closing", Company: "AP", Status: jobs.StageApplied, ExpiresAt: "expire:2026-12-07"}, yesterday)

	// 1. Enabled=true with 0 enabled channels -> skips WITHOUT setting notify_last_daily_date.
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Enabled:      ptr(true),
		ScheduleTime: ptr("09:00"),
	}); err != nil {
		t.Fatal(err)
	}
	curNow = time.Date(2026, 12, 5, 9, 0, 0, 0, loc)
	if res, err := s.RunDailyNotifications(ctx); err != nil || res.Ran {
		t.Fatalf("0 channels should not run: %+v %v", res, err)
	}
	if v, ok, _ := st.Setting(ctx, notifyLastDailyDateKey); ok && v != "" {
		t.Fatalf("notify_last_daily_date should not be set with 0 channels, got %q", v)
	}

	// 2. Enable webhook, set clock back to 08:59 -> before schedule_time skips.
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Webhook: &WebhookUpdate{Enabled: ptr(true), URL: ptr(hookSrv.URL + "/hook")},
	}); err != nil {
		t.Fatal(err)
	}
	curNow = time.Date(2026, 12, 5, 8, 59, 0, 0, loc)
	if res, err := s.RunDailyNotifications(ctx); err != nil || res.Ran {
		t.Fatalf("before schedule_time should skip: %+v %v", res, err)
	}

	// 3. Advance clock to 09:00 -> fires with 1 found today, 3 closing (0, 4, 7).
	curNow = time.Date(2026, 12, 5, 9, 0, 0, 0, loc)
	res, err := s.RunDailyNotifications(ctx)
	if err != nil || !res.Ran || res.FoundToday != 1 || res.ClosingCount != 3 {
		t.Fatalf("unexpected run result: %+v err=%v", res, err)
	}
	hookMu.Lock()
	if len(*hookReqs) != 1 {
		t.Fatalf("expected 1 webhook call, got %d", len(*hookReqs))
	}
	body := (*hookReqs)[0].Body
	hookMu.Unlock()
	for _, want := range []string{"1 job found today", "3 job is nearly closed, please send cv", "Day0 Job", "Day7 Job", "Bare ISO Job"} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in payload: %s", want, body)
		}
	}
	for _, forbid := range []string{"Day8 Job", "DayNeg1 Job", "Applied Closing", "Yesterday Late"} {
		if strings.Contains(body, forbid) {
			t.Fatalf("unexpected %q in payload: %s", forbid, body)
		}
	}

	// 4. Same-day second run & moving schedule_time forward do NOT re-fire.
	curNow = time.Date(2026, 12, 5, 9, 1, 0, 0, loc)
	if res2, err := s.RunDailyNotifications(ctx); err != nil || res2.Ran {
		t.Fatalf("same-day duplicate run: %+v %v", res2, err)
	}
	_, _ = s.UpdateNotificationSettings(ctx, NotificationUpdate{ScheduleTime: ptr("10:00")})
	curNow = time.Date(2026, 12, 5, 10, 0, 0, 0, loc)
	if res3, err := s.RunDailyNotifications(ctx); err != nil || res3.Ran {
		t.Fatalf("moving schedule_time forward same day re-fired: %+v %v", res3, err)
	}

	// 5. Verify sent_closing_reminders recorded for Day0, Day7, BareISO.
	reminded, err := st.SentClosingReminderIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(reminded) != 3 || !reminded[idDay0] || !reminded[idDay7] || !reminded[idBare] {
		t.Fatalf("unexpected reminded IDs: %+v", reminded)
	}

	// 6. Next day (2026-12-06): Day8 Job (expire:2026-12-13) enters the 7-day window; previously reminded jobs stay skipped.
	curNow = time.Date(2026, 12, 6, 10, 0, 0, 0, loc)
	res4, err := s.RunDailyNotifications(ctx)
	if err != nil || !res4.Ran || res4.FoundToday != 0 || res4.ClosingCount != 1 {
		t.Fatalf("day 2 unexpected: %+v %v", res4, err)
	}
	hookMu.Lock()
	if len(*hookReqs) != 2 || !strings.Contains((*hookReqs)[1].Body, "Day8 Job") || strings.Contains((*hookReqs)[1].Body, "Day0 Job") {
		t.Fatalf("day 2 payload mismatch: %+v", *hookReqs)
	}
	hookMu.Unlock()

	// 7. Day 3 (2026-12-07): 0 new jobs and all closing jobs already reminded -> 0 alerts dispatched, date recorded.
	curNow = time.Date(2026, 12, 7, 10, 0, 0, 0, loc)
	res5, err := s.RunDailyNotifications(ctx)
	if err != nil || !res5.Ran || res5.FoundToday != 0 || res5.ClosingCount != 0 {
		t.Fatalf("day 3 zero-alert unexpected: %+v %v", res5, err)
	}
	hookMu.Lock()
	if len(*hookReqs) != 2 {
		t.Fatalf("day 3 zero-alert should dispatch nothing, got %d reqs", len(*hookReqs))
	}
	hookMu.Unlock()
	if v, ok, _ := st.Setting(ctx, notifyLastDailyDateKey); !ok || v != "2026-12-07" {
		t.Fatalf("day 3 notify_last_daily_date = %q (%v)", v, ok)
	}
}

func TestDailyNotificationsClosingOnlyABAndFailureSemantics(t *testing.T) {
	s, st, _ := notifySvc(t)
	ctx := context.Background()

	loc := time.FixedZone("ICT", 7*3600)
	curNow := time.Date(2026, 12, 5, 9, 0, 0, 0, loc)
	s.now = func() time.Time { return curNow }
	yesterday := curNow.AddDate(0, 0, -1)

	idA, _ := st.Add(ctx, jobs.Job{Title: "Rated A", Company: "A", Status: jobs.StageSaved, ExpiresAt: "expire:2026-12-07", Score: 4.8, HasScore: true, ScoreLetter: "A", ScoreStatus: jobs.ScoreScored}, yesterday)
	idC, _ := st.Add(ctx, jobs.Job{Title: "Rated C", Company: "C", Status: jobs.StageSaved, ExpiresAt: "expire:2026-12-07", Score: 3.5, HasScore: true, ScoreLetter: "C", ScoreStatus: jobs.ScoreScored}, yesterday)

	failSrv, _, _ := newCaptureServer(t, http.StatusInternalServerError, `{"error":"down"}`)
	okSrv, okReqs, okMu := newCaptureServer(t, http.StatusOK, `{"ok":true}`)

	// Case 1: Total failure (webhook failing) -> neither sent_closing_reminders nor notify_last_daily_date recorded, activity error logged.
	const tgSec = "555:TOTAL_FAIL_SECRET"
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Enabled:       ptr(true),
		ScheduleTime:  ptr("09:00"),
		ClosingOnlyAB: ptr(true),
		Telegram:      &TelegramUpdate{Enabled: ptr(true), ChatID: ptr("1"), APIBase: ptr(failSrv.URL), BotToken: ptr(tgSec)},
	}); err != nil {
		t.Fatal(err)
	}
	resFail, err := s.RunDailyNotifications(ctx)
	if err != nil || !resFail.Ran || resFail.ClosingCount != 1 {
		t.Fatalf("total failure run = %+v %v", resFail, err)
	}
	if rem, _ := st.SentClosingReminderIDs(ctx); len(rem) != 0 {
		t.Fatalf("total failure marked closing reminders: %+v", rem)
	}
	if v, ok, _ := st.Setting(ctx, notifyLastDailyDateKey); ok && v != "" {
		t.Fatalf("total failure set notify_last_daily_date=%q", v)
	}
	evs, _ := s.Activity(ctx, 10)
	if len(evs) == 0 || evs[0].Type != "error" || strings.Contains(evs[0].Message, tgSec) || strings.Contains(evs[0].Message, "TOTAL_FAIL_SECRET") {
		t.Fatalf("unexpected activity event on total failure: %+v", evs)
	}

	// Case 2: Partial failure (telegram failing + ntfy and email succeeding).
	smtpHost, smtpPort, emails, emailMu := startPlainSMTP(t)
	closedPort := freeClosedTCPPort(t)
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Ntfy:     &NtfyUpdate{Enabled: ptr(true), URL: ptr(okSrv.URL), Topic: ptr("alerts"), Token: ptr("ntfy-secret-99")},
		Email:    &EmailUpdate{Enabled: ptr(true), Host: ptr(smtpHost), Port: ptr(smtpPort), TLSMode: ptr("none"), From: ptr("a@b.com"), To: ptr("bob@b.com")},
		Telegram: &TelegramUpdate{Enabled: ptr(true), ChatID: ptr("1"), APIBase: ptr(fmt.Sprintf("http://127.0.0.1:%d", closedPort)), BotToken: ptr(tgSec)},
	}); err != nil {
		t.Fatal(err)
	}

	resPartial, err := s.RunDailyNotifications(ctx)
	if err != nil || !resPartial.Ran {
		t.Fatalf("partial failure run = %+v %v", resPartial, err)
	}
	okMu.Lock()
	if len(*okReqs) != 1 || !strings.Contains((*okReqs)[0].Body, "Rated A") || strings.Contains((*okReqs)[0].Body, "Rated C") {
		t.Fatalf("unexpected ntfy payload: %+v", *okReqs)
	}
	okMu.Unlock()
	emailMu.Lock()
	if len(*emails) != 1 || !strings.Contains((*emails)[0], "1 job is nearly closed, please send cv") {
		t.Fatalf("unexpected email payload: %+v", *emails)
	}
	emailMu.Unlock()

	if rem, _ := st.SentClosingReminderIDs(ctx); !rem[idA] || rem[idC] {
		t.Fatalf("partial success reminders mismatch: %+v", rem)
	}
	if v, ok, _ := st.Setting(ctx, notifyLastDailyDateKey); !ok || v != "2026-12-05" {
		t.Fatalf("partial success did not set notify_last_daily_date: %q (%v)", v, ok)
	}
	evs2, _ := s.Activity(ctx, 10)
	if evs2[0].Type != "info" || strings.Contains(evs2[0].Message, tgSec) || strings.Contains(evs2[0].Message, "ntfy-secret-99") {
		t.Fatalf("unexpected activity event on partial success: %+v", evs2[0])
	}
}

func TestRunSchedulerNotificationsAndPause(t *testing.T) {
	s, st, _ := notifySvc(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	now := time.Now()
	_, _ = st.Add(ctx, jobs.Job{Title: "Scheduler Hook Job", Company: "S", Status: jobs.StageSaved}, now)
	hookSrv, hookReqs, hookMu := newCaptureServer(t, http.StatusOK, `{"ok":true}`)

	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Enabled:      ptr(true),
		ScheduleTime: ptr("00:00"),
		Webhook:      &WebhookUpdate{Enabled: ptr(true), URL: ptr(hookSrv.URL + "/sched")},
	}); err != nil {
		t.Fatal(err)
	}

	var paused atomic.Bool
	paused.Store(true)
	s.SetSchedulerPaused(paused.Load)

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.RunScheduler(ctx, 15*time.Millisecond)
	}()

	time.Sleep(60 * time.Millisecond)
	hookMu.Lock()
	if len(*hookReqs) != 0 {
		t.Fatalf("paused scheduler still fired %d alert(s)", len(*hookReqs))
	}
	hookMu.Unlock()

	paused.Store(false)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		hookMu.Lock()
		n := len(*hookReqs)
		hookMu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	<-done

	hookMu.Lock()
	defer hookMu.Unlock()
	if len(*hookReqs) != 1 || !strings.Contains((*hookReqs)[0].Body, "1 job found today") {
		t.Fatalf("scheduler delivery mismatch: %+v", *hookReqs)
	}
}

func TestConcurrentNotificationUpdatesAndReads(t *testing.T) {
	s, _, _ := notifySvc(t)
	ctx := context.Background()

	var wg sync.WaitGroup
	errs := make(chan error, 24)
	for i := 0; i < 8; i++ {
		i := i
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
				Enabled:      ptr(true),
				ScheduleTime: ptr(fmt.Sprintf("0%d:15", i%10)),
				Ntfy:         &NtfyUpdate{Enabled: ptr(true), URL: ptr("http://127.0.0.1:8081"), Topic: ptr(fmt.Sprintf("t-%d", i)), Token: ptr(fmt.Sprintf("tok-%d", i))},
			})
			if err != nil {
				errs <- err
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := s.NotificationSettings(ctx); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent notification access error: %v", err)
	}
}

func TestUpdateNotificationSkipsDisabledTelegramAPIBaseValidation(t *testing.T) {
	s, st, _ := notifySvc(t)
	ctx := context.Background()

	// Seed a disabled Telegram config whose stored api_base does not resolve (simulating offline DNS for api.telegram.org).
	rawCfg, err := json.Marshal(storedNotifyConfig{
		ScheduleTime: defaultNotifyScheduleTime,
		Ntfy:         storedNtfyConfig{Priority: "default"},
		Email:        storedEmailConfig{Port: 587, TLSMode: "starttls"},
		Telegram:     storedTelegramCfg{Enabled: false, APIBase: "https://unreachable.invalid"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, notifyConfigKey, string(rawCfg)); err != nil {
		t.Fatal(err)
	}

	// Unrelated update (in.Telegram == nil) must not resolve disabled Telegram.APIBase.
	got, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Enabled:      ptr(true),
		ScheduleTime: ptr("10:00"),
	})
	if err != nil {
		t.Fatalf("unrelated PUT with disabled unreachable Telegram.APIBase failed: %v", err)
	}
	if !got.Enabled || got.ScheduleTime != "10:00" {
		t.Fatalf("unexpected settings: %+v", got)
	}

	// Updating Telegram fields without touching APIBase (in.Telegram.APIBase == nil) while disabled must also succeed.
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Telegram: &TelegramUpdate{Enabled: ptr(false), ChatID: ptr("123")},
	}); err != nil {
		t.Fatalf("PUT with nil Telegram.APIBase while disabled failed: %v", err)
	}

	// Explicitly setting an unresolvable APIBase while disabled must still validate and fail.
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Telegram: &TelegramUpdate{Enabled: ptr(false), APIBase: ptr("https://unreachable.invalid")},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("explicit unresolvable api_base while disabled = %v, want ErrInvalid", err)
	}

	// Enabling Telegram against the unresolvable APIBase must still validate and fail.
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Telegram: &TelegramUpdate{Enabled: ptr(true), ChatID: ptr("123"), BotToken: ptr("1:tok")},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("enabling telegram with unresolvable api_base = %v, want ErrInvalid", err)
	}

	// Non-owner explicitly setting loopback APIBase while disabled must still be blocked by SSRF.
	nonOwner, _, _ := notifySvc(t)
	nonOwner.SetHosted(HostedInfo{User: "bob", Owner: false})
	if _, err := nonOwner.UpdateNotificationSettings(ctx, NotificationUpdate{
		Telegram: &TelegramUpdate{Enabled: ptr(false), APIBase: ptr("http://127.0.0.1:8099")},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("non-owner explicit loopback api_base while disabled = %v, want ErrInvalid", err)
	}
}

func TestClearZaloAndTelegramSecretsAllowsSubsequentUpdates(t *testing.T) {
	s, _, _ := notifySvc(t)
	ctx := context.Background()
	tgSrv, _, _ := newCaptureServer(t, http.StatusOK, `{"ok":true}`)

	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Zalo:     &ZaloUpdate{Enabled: ptr(true), EndpointURL: ptr("http://127.0.0.1:8790/alerts/kuma"), Token: ptr("zalo-v1")},
		Telegram: &TelegramUpdate{Enabled: ptr(true), ChatID: ptr("123"), APIBase: ptr(tgSrv.URL), BotToken: ptr("1:tg-v1")},
	}); err != nil {
		t.Fatal(err)
	}

	cleared, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Zalo:     &ZaloUpdate{Enabled: ptr(true), Token: ptr("")},
		Telegram: &TelegramUpdate{Enabled: ptr(true), BotToken: ptr("")},
	})
	if err != nil {
		t.Fatalf("clear zalo/telegram secrets failed: %v", err)
	}
	if cleared.Zalo.TokenSaved || cleared.Telegram.BotTokenSaved {
		t.Fatalf("expected saved flags false after clear: %+v", cleared)
	}
	if cleared.Zalo.Enabled || cleared.Telegram.Enabled {
		t.Fatalf("expected channels disabled after clearing required secrets: %+v", cleared)
	}

	for _, ch := range []string{"zalo", "telegram"} {
		err := s.TestNotificationChannel(ctx, NotificationTestRequest{Channel: ch})
		if err == nil || errors.Is(err, ErrInvalid) {
			t.Fatalf("TestNotificationChannel(%q) after clear = %v, want non-ErrInvalid delivery error", ch, err)
		}
	}

	// Subsequent unrelated PUT and partial channel PUT keeping nil secrets must succeed.
	afterUnrelated, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		ScheduleTime: ptr("10:15"),
	})
	if err != nil {
		t.Fatalf("unrelated PUT after clearing secrets failed: %v", err)
	}
	if afterUnrelated.ScheduleTime != "10:15" {
		t.Fatalf("schedule_time = %q, want 10:15", afterUnrelated.ScheduleTime)
	}

	afterPartial, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Zalo: &ZaloUpdate{EndpointURL: ptr("http://127.0.0.1:8791/alerts/kuma")},
	})
	if err != nil {
		t.Fatalf("partial zalo PUT keeping nil token after clear failed: %v", err)
	}
	if afterPartial.Zalo.EndpointURL != "http://127.0.0.1:8791/alerts/kuma" {
		t.Fatalf("endpoint_url = %q", afterPartial.Zalo.EndpointURL)
	}

	// Re-enabling without providing a new secret must still fail ErrInvalid.
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: ptr(true)},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("re-enable zalo without token = %v, want ErrInvalid", err)
	}
	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Telegram: &TelegramUpdate{Enabled: ptr(true)},
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("re-enable telegram without bot_token = %v, want ErrInvalid", err)
	}
}

func TestRunDailyNotificationsAtomicSnapshotUnderConcurrentUpdates(t *testing.T) {
	s, st, _ := notifySvc(t)
	ctx := context.Background()

	if _, err := st.Add(ctx, jobs.Job{Title: "Atomic Snapshot Job", Company: "Co", Status: jobs.StageSaved}, time.Now()); err != nil {
		t.Fatal(err)
	}

	var (
		mu         sync.Mutex
		hits       int
		mismatches []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("X-Webhook-Secret")
		mu.Lock()
		hits++
		switch r.URL.Path {
		case "/a":
			if got != "secret-A" {
				mismatches = append(mismatches, fmt.Sprintf("/a got %q", got))
			}
		case "/b":
			if got != "secret-B" {
				mismatches = append(mismatches, fmt.Sprintf("/b got %q", got))
			}
		default:
			mismatches = append(mismatches, fmt.Sprintf("unexpected path %q", r.URL.Path))
		}
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
		Enabled:      ptr(true),
		ScheduleTime: ptr("00:00"),
		Webhook:      &WebhookUpdate{Enabled: ptr(true), URL: ptr(srv.URL + "/a"), Secret: ptr("secret-A")},
	}); err != nil {
		t.Fatal(err)
	}

	const iters = 80
	var wg sync.WaitGroup
	errs := make(chan error, iters*2)

	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < iters; i++ {
			path, sec := "/a", "secret-A"
			if i%2 == 1 {
				path, sec = "/b", "secret-B"
			}
			if _, err := s.UpdateNotificationSettings(ctx, NotificationUpdate{
				Webhook: &WebhookUpdate{Enabled: ptr(true), URL: ptr(srv.URL + path), Secret: ptr(sec)},
			}); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < iters; i++ {
			if err := st.SetSetting(ctx, notifyLastDailyDateKey, ""); err != nil {
				errs <- err
				return
			}
			if _, err := s.RunDailyNotifications(ctx); err != nil {
				errs <- err
				return
			}
		}
	}()

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent update/run error: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if hits == 0 {
		t.Fatalf("expected at least 1 webhook delivery")
	}
	if len(mismatches) > 0 {
		t.Fatalf("observed %d torn-read URL/secret mismatch(es) across %d hits: %v", len(mismatches), hits, mismatches)
	}
}
