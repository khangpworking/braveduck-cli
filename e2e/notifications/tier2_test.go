//go:build e2e

package notifications_e2e

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// --- F1 Boundary & Negative Tests ---

func TestTier2_F1_RejectWhitespaceAndNewlinesInAllSecrets(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	// Save valid baseline first so we can verify DB remains untouched on rejection.
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8081"), Topic: strPtr("t"), Token: strPtr("valid-ntfy-tok")},
	})
	beforeBlob := assertSealedHexSecret(t, srv.opts.DBPath, "notify_ntfy_token", "valid-ntfy-tok")

	badVals := []string{"tok 123", "tok\t123", "tok\n123", "tok\r\n123"}
	for _, bad := range badVals {
		for name, upd := range map[string]NotificationUpdate{
			"ntfy":     {Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8081"), Topic: strPtr("t"), Token: strPtr(bad)}},
			"email":    {Email: &EmailUpdate{Enabled: boolPtr(true), Host: strPtr("127.0.0.1"), Port: intPtr(2525), TLSMode: strPtr("none"), From: strPtr("a@b.com"), To: strPtr("c@d.com"), Password: strPtr(bad)}},
			"webhook":  {Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8082/h"), Secret: strPtr(bad)}},
			"zalo":     {Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr("http://127.0.0.1:8790/alerts/kuma"), Token: strPtr(bad)}},
			"telegram": {Telegram: &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("123"), BotToken: strPtr(bad)}},
		} {
			code, _, raw := srv.client.PutNotifications(t, upd)
			if code != http.StatusBadRequest {
				t.Fatalf("%s with bad secret %q = %d, want 400 (%s)", name, bad, code, string(raw))
			}
		}
	}

	afterBlob, ok := getSetting(t, srv.opts.DBPath, "notify_ntfy_token")
	if !ok || afterBlob != beforeBlob {
		t.Fatalf("valid DB secret changed after rejected updates")
	}
}

func TestTier2_F1_RejectInvalidScheduleTimes(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	for _, bad := range []string{"24:00", "12:60", "-1:00", "9:05", "noon", ""} {
		code, _, raw := srv.client.PutNotifications(t, NotificationUpdate{
			Enabled:      boolPtr(true),
			ScheduleTime: strPtr(bad),
		})
		if code != http.StatusBadRequest {
			t.Fatalf("schedule_time %q: expected 400, got %d (%s)", bad, code, string(raw))
		}
	}

	for _, valid := range []string{"00:00", "23:59"} {
		got := srv.client.MustPutNotifications(t, NotificationUpdate{
			Enabled:      boolPtr(false),
			ScheduleTime: strPtr(valid),
		})
		if got.ScheduleTime != valid {
			t.Fatalf("valid schedule_time %q became %q", valid, got.ScheduleTime)
		}
	}
}

func TestTier2_F1_RejectMalformedJSONAndOversizedBody(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	code, raw := srv.client.DoJSON(t, http.MethodPut, "/api/notifications", `{"enabled":true,`)
	if code != http.StatusBadRequest {
		t.Fatalf("truncated JSON = %d, want 400 (%s)", code, string(raw))
	}

	oversized := fmt.Sprintf(`{"enabled":false,"schedule_time":"09:00","ntfy":{"topic":"%s"}}`, strings.Repeat("a", (1<<20)+1024))
	code, raw = srv.client.DoJSON(t, http.MethodPut, "/api/notifications", oversized)
	if code != http.StatusBadRequest {
		t.Fatalf(">1 MiB JSON = %d, want 400 (%s)", code, string(raw))
	}
}

func TestTier2_F1_CorruptSealedBlobHandledGracefully(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("corrupt"), Token: strPtr("good-tok")},
	})

	for _, corrupt := range []string{"not-valid-hex!!!", "deadbeef"} {
		setSetting(t, srv.opts.DBPath, "notify_ntfy_token", corrupt)
		code, raw := srv.client.TestNotification(t, "ntfy")
		if code == http.StatusOK {
			t.Fatalf("expected failure with corrupt sealed blob %q, got 200", corrupt)
		}
		if code >= 500 && code != http.StatusBadGateway {
			// Ensure server remains alive and responsive after corrupt blob.
			hcode, _ := srv.client.DoJSON(t, http.MethodGet, "/healthz", nil)
			if hcode != http.StatusOK {
				t.Fatalf("server unhealthy after corrupt blob: %d", hcode)
			}
		}
		assertNoSecretLeak(t, "corrupt blob error", string(raw), "good-tok")
	}
}

func TestTier2_F1_TestChannelInvalidOrUnknownChannelName(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	for _, ch := range []string{"pagerduty", "", "slack"} {
		code, raw := srv.client.TestNotification(t, ch)
		if code != http.StatusBadRequest {
			t.Fatalf("channel %q: expected 400, got %d (%s)", ch, code, string(raw))
		}
	}
}

// --- F2 Boundary & Negative Tests (ntfy) ---

func TestTier2_F2_NtfyInvalidURLAndMissingTopic(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	for _, upd := range []NotificationUpdate{
		{Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("not-a-url"), Topic: strPtr("alerts")}},
		{Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8081"), Topic: strPtr("   ")}},
	} {
		code, _, raw := srv.client.PutNotifications(t, upd)
		if code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid ntfy config, got %d (%s)", code, string(raw))
		}
	}
}

func TestTier2_F2_NtfyHTTP4xx5xx429Errors(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)

	const tok = "ntfy-err-secret-88"
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("err"), Token: strPtr(tok)},
	})

	for _, st := range []int{401, 403, 429, 500, 503} {
		ntfy.SetResponse(st, fmt.Sprintf(`{"error":"status %d"}`, st))
		code, raw := srv.client.TestNotification(t, "ntfy")
		if code != http.StatusBadGateway {
			t.Fatalf("ntfy %d: expected 502 from /test, got %d (%s)", st, code, string(raw))
		}
		assertNoSecretLeak(t, fmt.Sprintf("ntfy %d error", st), string(raw), tok)
	}
}

func TestTier2_F2_NtfyTimeoutDoesNotHangServer(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)
	ntfy.SetDelay(35 * time.Second)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("slow")},
	})

	done := make(chan int, 1)
	go func() {
		// Use a dedicated HTTP client exceeding standard 30s channel timeout so we measure server's own timeout.
		c := &serverClient{BaseURL: srv.client.BaseURL, Token: srv.client.Token, HTTP: &http.Client{Timeout: 45 * time.Second}}
		code, _ := c.TestNotification(t, "ntfy")
		done <- code
	}()

	// Server /healthz must stay responsive (< 1s) while slow ntfy request is in flight.
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	hcode, _ := srv.client.DoJSON(t, http.MethodGet, "/healthz", nil)
	elapsed := time.Since(start)
	if hcode != http.StatusOK {
		t.Fatalf("/healthz blocked during slow ntfy: %d", hcode)
	}
	if elapsed >= time.Second {
		t.Fatalf("/healthz took %s (>= 1s) while slow ntfy was in flight", elapsed)
	}

	select {
	case code := <-done:
		if code != http.StatusBadGateway {
			t.Fatalf("timed-out ntfy expected 502, got %d", code)
		}
	case <-time.After(45 * time.Second):
		t.Fatalf("ntfy test hung past 45s")
	}
}

func TestTier2_F2_NtfyInvalidPriorityRejected(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	code, _, raw := srv.client.PutNotifications(t, NotificationUpdate{
		Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8081"), Topic: strPtr("p"), Priority: strPtr("super-critical")},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("invalid priority = %d, want 400 (%s)", code, string(raw))
	}
}

func TestTier2_F2_NtfyUnicodeTitleAndVietnameseBody(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	ntfy := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:     "Kỹ sư Go — Đà Nẵng",
		Company:   "Công ty Phần Mềm Việt",
		Status:    "saved",
		SavedAt:   now,
		ExpiresAt: expireOffsetDate(now, 2),
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("vn")},
	})

	reqs := ntfy.WaitFor(t, 1, singleWaitTimeout)
	body := reqs[0].Body
	if !utf8.ValidString(body) || !strings.Contains(body, "Kỹ sư Go — Đà Nẵng") {
		t.Fatalf("Vietnamese UTF-8 corrupted or missing in ntfy body: %q", body)
	}
}

// --- F3 Boundary & Negative Tests (Email / SMTP) ---

func TestTier2_F3_EmailInvalidFromAndToAddresses(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	cases := []struct {
		from, to string
	}{
		{"hr at example", "me@example.com"},
		{"alerts@example.com", "bad@"},
		{"alerts@example.com", "a@b.com\r\nBcc:evil@x.com"},
	}
	for _, tc := range cases {
		code, _, raw := srv.client.PutNotifications(t, NotificationUpdate{
			Email: &EmailUpdate{
				Enabled: boolPtr(true),
				Host:    strPtr("127.0.0.1"),
				Port:    intPtr(2525),
				TLSMode: strPtr("none"),
				From:    strPtr(tc.from),
				To:      strPtr(tc.to),
			},
		})
		if code != http.StatusBadRequest {
			t.Fatalf("from=%q to=%q: expected 400, got %d (%s)", tc.from, tc.to, code, string(raw))
		}
	}
}

func TestTier2_F3_EmailInvalidPortAndTLSMode(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	for _, port := range []int{0, -1, 65536} {
		code, _, raw := srv.client.PutNotifications(t, NotificationUpdate{
			Email: &EmailUpdate{Enabled: boolPtr(true), Host: strPtr("127.0.0.1"), Port: intPtr(port), TLSMode: strPtr("none"), From: strPtr("a@b.com"), To: strPtr("c@d.com")},
		})
		if code != http.StatusBadRequest {
			t.Fatalf("port=%d: expected 400, got %d (%s)", port, code, string(raw))
		}
	}
	code, _, raw := srv.client.PutNotifications(t, NotificationUpdate{
		Email: &EmailUpdate{Enabled: boolPtr(true), Host: strPtr("127.0.0.1"), Port: intPtr(587), TLSMode: strPtr("sslv3"), From: strPtr("a@b.com"), To: strPtr("c@d.com")},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("tls_mode=sslv3: expected 400, got %d (%s)", code, string(raw))
	}
}

func TestTier2_F3_EmailSMTPAuth535And550FailureNoPasswordLeak(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	const pass = "smtp-super-secret-pass-535"

	smtp535 := startMockSMTP(t, mockSMTPOpts{RequireAuth: true, WantUser: "u", WantPass: "other", FailAuthCode: 535})
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Email: &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtp535.Host), Port: intPtr(smtp535.Port), TLSMode: strPtr("none"), Username: strPtr("u"), Password: strPtr(pass), From: strPtr("a@b.com"), To: strPtr("c@d.com")},
	})
	code, raw := srv.client.TestNotification(t, "email")
	if code != http.StatusBadGateway {
		t.Fatalf("SMTP 535: expected 502, got %d (%s)", code, string(raw))
	}
	assertNoSecretLeak(t, "SMTP 535", string(raw), pass)

	smtp550 := startMockSMTP(t, mockSMTPOpts{FailRcptCode: 550})
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Email: &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtp550.Host), Port: intPtr(smtp550.Port), TLSMode: strPtr("none"), Username: strPtr("u"), Password: strPtr(pass), From: strPtr("a@b.com"), To: strPtr("c@d.com")},
	})
	code, raw = srv.client.TestNotification(t, "email")
	if code != http.StatusBadGateway {
		t.Fatalf("SMTP 550: expected 502, got %d (%s)", code, string(raw))
	}
	assertNoSecretLeak(t, "SMTP 550", string(raw), pass)
}

func TestTier2_F3_EmailUnreachableSMTPPort(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	closedPort := freeClosedPort(t)
	const pass = "unreachable-smtp-pass-99"

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Email: &EmailUpdate{Enabled: boolPtr(true), Host: strPtr("127.0.0.1"), Port: intPtr(closedPort), TLSMode: strPtr("none"), Username: strPtr("u"), Password: strPtr(pass), From: strPtr("a@b.com"), To: strPtr("c@d.com")},
	})

	code, raw := srv.client.TestNotification(t, "email")
	if code != http.StatusBadGateway {
		t.Fatalf("unreachable SMTP: expected 502, got %d (%s)", code, string(raw))
	}
	assertNoSecretLeak(t, "unreachable SMTP", string(raw), pass)
}

func TestTier2_F3_EmailCRLFInjectionInBodyOrHeaders(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	smtpSrv := startMockSMTP(t, mockSMTPOpts{})

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:     "Go Dev\r\nBcc: attacker@evil.com\r\nSubject: Hijacked",
		Company:   "Evil Co\r\nX-Injected: yes",
		Status:    "saved",
		SavedAt:   now,
		ExpiresAt: expireOffsetDate(now, 1),
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Email:        &EmailUpdate{Enabled: boolPtr(true), Host: strPtr(smtpSrv.Host), Port: intPtr(smtpSrv.Port), TLSMode: strPtr("none"), From: strPtr("a@b.com"), To: strPtr("c@d.com")},
	})

	emails := smtpSrv.WaitFor(t, 1, singleWaitTimeout)
	if emails[0].Headers.Get("Bcc") != "" || emails[0].Headers.Get("X-Injected") != "" {
		t.Fatalf("CRLF header injection succeeded in SMTP headers: %+v", emails[0].Headers)
	}
	if len(emails[0].RcptTo) != 1 || emails[0].RcptTo[0] != "c@d.com" {
		t.Fatalf("unexpected RCPT TO: %v", emails[0].RcptTo)
	}
}

// --- F4 Boundary & Negative Tests (Webhook) ---

func TestTier2_F4_WebhookInvalidSchemeAndEmptyURL(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	for _, bad := range []string{"", "   ", "ftp://example.com/hook", "javascript:alert(1)"} {
		code, _, raw := srv.client.PutNotifications(t, NotificationUpdate{
			Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(bad)},
		})
		if code != http.StatusBadRequest {
			t.Fatalf("webhook url=%q: expected 400, got %d (%s)", bad, code, string(raw))
		}
	}
}

func TestTier2_F4_WebhookNon2xxResponses(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)
	const sec = "whsec-non2xx-secret"

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/hook"), Secret: strPtr(sec)},
	})

	for _, st := range []int{400, 404, 429, 500, 502, 503} {
		hook.SetResponse(st, `{"err":"fail"}`)
		code, raw := srv.client.TestNotification(t, "webhook")
		if code != http.StatusBadGateway {
			t.Fatalf("webhook %d: expected 502, got %d (%s)", st, code, string(raw))
		}
		assertNoSecretLeak(t, fmt.Sprintf("webhook %d", st), string(raw), sec)
	}
}

func TestTier2_F4_WebhookTimeoutAndBrokenConn(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)
	hook.SetHijackEOF(true)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/eof")},
	})

	code, raw := srv.client.TestNotification(t, "webhook")
	if code != http.StatusBadGateway {
		t.Fatalf("broken EOF webhook: expected 502, got %d (%s)", code, string(raw))
	}
	hcode, _ := srv.client.DoJSON(t, http.MethodGet, "/healthz", nil)
	if hcode != http.StatusOK {
		t.Fatalf("server unhealthy after EOF webhook: %d", hcode)
	}
}

func TestTier2_F4_WebhookLargePayloadHandling(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	for i := 0; i < 30; i++ {
		seedJob(t, srv.opts.DBPath, jobSeed{
			Title:     fmt.Sprintf("Large Webhook Role #%d", i+1),
			Company:   fmt.Sprintf("Large Co #%d", i+1),
			Status:    "saved",
			SavedAt:   now,
			ExpiresAt: expireOffsetDate(now, i%7),
		})
	}

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/large")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(reqs[0].Body, "30 job is nearly closed, please send cv") {
		t.Fatalf("large webhook payload missing expected count: %s", reqs[0].Body)
	}
}

func TestTier2_F4_WebhookSecretNeverInPayloadBody(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)
	const sec = "whsec-must-stay-in-header-only"

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/h"), Secret: strPtr(sec)},
	})

	code, raw := srv.client.TestNotification(t, "webhook")
	if code != http.StatusOK {
		t.Fatalf("test webhook = %d: %s", code, string(raw))
	}
	reqs := hook.WaitFor(t, 1, 5*time.Second)
	assertNoSecretLeak(t, "webhook JSON body", reqs[0].Body, sec)
}

// --- F5 Boundary & Negative Tests (Zalo / zalo-bot) ---

func TestTier2_F5_ZaloHTTP400BadJSON401BadToken404NoRoute(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "real-zalo-token"})

	// 401 bad token
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("wrong-token-77")},
	})
	code, raw := srv.client.TestNotification(t, "zalo")
	if code != http.StatusBadGateway {
		t.Fatalf("zalo 401: expected 502, got %d (%s)", code, string(raw))
	}
	assertNoSecretLeak(t, "zalo 401", string(raw), "wrong-token-77")

	// 404 unknown route
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/missing"), Token: strPtr("real-zalo-token")},
	})
	code, raw = srv.client.TestNotification(t, "zalo")
	if code != http.StatusBadGateway {
		t.Fatalf("zalo 404: expected 502, got %d (%s)", code, string(raw))
	}
	assertNoSecretLeak(t, "zalo 404", string(raw), "real-zalo-token")

	// 400 bad JSON simulated upstream
	zalo.SetOverride(http.StatusBadRequest, "body is not JSON")
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("real-zalo-token")},
	})
	code, raw = srv.client.TestNotification(t, "zalo")
	if code != http.StatusBadGateway {
		t.Fatalf("zalo 400: expected 502, got %d (%s)", code, string(raw))
	}
	assertNoSecretLeak(t, "zalo 400", string(raw), "real-zalo-token")
}

func TestTier2_F5_ZaloHTTP413BodyTooLarge502SendFailed503NotLoggedIn(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "zalo-tok-5xx"})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("zalo-tok-5xx")},
	})

	for _, tc := range []struct {
		code int
		msg  string
	}{
		{413, "body too large"},
		{502, "Zalo send failed"},
		{503, `Zalo account "main" is not logged in`},
	} {
		zalo.SetOverride(tc.code, tc.msg)
		gotCode, raw := srv.client.TestNotification(t, "zalo")
		if gotCode != http.StatusBadGateway {
			t.Fatalf("zalo %d: expected 502, got %d (%s)", tc.code, gotCode, string(raw))
		}
		assertNoSecretLeak(t, fmt.Sprintf("zalo %d", tc.code), string(raw), "zalo-tok-5xx")
	}
}

func TestTier2_F5_ZaloOversizedMessageTruncatedOrChunkedUnder64KiB(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	zalo := newMockZaloBot(t, map[string]string{"kuma": "zalo-huge-tok"})

	for i := 0; i < 200; i++ {
		seedJob(t, srv.opts.DBPath, jobSeed{
			Title:     fmt.Sprintf("Very Long Job Title #%03d - %s", i+1, strings.Repeat("SeniorEngineerRole", 20)),
			Company:   fmt.Sprintf("Mega Enterprise Group #%03d", i+1),
			Status:    "saved",
			SavedAt:   now,
			ExpiresAt: expireOffsetDate(now, i%7),
		})
	}

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Zalo:         &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(zalo.Server.URL + "/alerts/kuma"), Token: strPtr("zalo-huge-tok")},
	})

	msgs := zalo.WaitForMessages(t, 1, singleWaitTimeout)
	joined := strings.Join(msgs, "\n")
	if !strings.Contains(joined, "job is nearly closed, please send cv") {
		t.Fatalf("zalo oversized delivery lost required alert phrase: %s", joined)
	}
	for i, req := range zalo.Requests() {
		if len(req.Body) > zaloMaxBodyBytes {
			t.Fatalf("zalo chunk %d exceeded 64 KiB (%d bytes)", i, len(req.Body))
		}
	}
}

func TestTier2_F5_ZaloEmptyOrMissingEndpointRejected(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	for _, bad := range []string{"", "   ", "not-a-url"} {
		code, _, raw := srv.client.PutNotifications(t, NotificationUpdate{
			Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(bad), Token: strPtr("tok")},
		})
		if code != http.StatusBadRequest {
			t.Fatalf("zalo endpoint %q: expected 400, got %d (%s)", bad, code, string(raw))
		}
	}
}

func TestTier2_F5_ZaloConnectionRefusedHandledCleanly(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	closedPort := freeClosedPort(t)
	const tok = "zalo-connrefused-tok"

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Zalo: &ZaloUpdate{
			Enabled:     boolPtr(true),
			EndpointURL: strPtr(fmt.Sprintf("http://127.0.0.1:%d/alerts/kuma", closedPort)),
			Token:       strPtr(tok),
		},
	})

	code, raw := srv.client.TestNotification(t, "zalo")
	if code != http.StatusBadGateway {
		t.Fatalf("zalo connection refused: expected 502, got %d (%s)", code, string(raw))
	}
	assertNoSecretLeak(t, "zalo conn refused", string(raw), tok)
}

// --- F6 Boundary & Negative Tests (Telegram & Token Redaction) ---

func TestTier2_F6_TelegramBotTokenRedactedOnTransportError(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	closedPort := freeClosedPort(t)
	const fullTok = "123456:ABC-SECRET-TOKEN-999"

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Telegram: &TelegramUpdate{
			Enabled:  boolPtr(true),
			ChatID:   strPtr("12345"),
			APIBase:  strPtr(fmt.Sprintf("http://127.0.0.1:%d", closedPort)),
			BotToken: strPtr(fullTok),
		},
	})

	code, raw := srv.client.TestNotification(t, "telegram")
	if code != http.StatusBadGateway {
		t.Fatalf("telegram transport error = %d, want 502 (%s)", code, string(raw))
	}
	assertNoSecretLeak(t, "telegram HTTP response", string(raw), fullTok, "ABC-SECRET-TOKEN-999")
	assertNoSecretLeak(t, "telegram server logs", srv.Logs(), fullTok, "ABC-SECRET-TOKEN-999")
	for _, ev := range srv.client.Activity(t) {
		assertNoSecretLeak(t, "telegram activity event", ev.Message, fullTok, "ABC-SECRET-TOKEN-999")
	}
}

func TestTier2_F6_TelegramBotTokenRedactedOnHTTPError(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	tg := newMockTelegram(t)
	tg.SetResponse(http.StatusInternalServerError, "", true)
	const fullTok = "654321:TG_HTTP_ERR_SECRET_XYZ"

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Telegram: &TelegramUpdate{
			Enabled:  boolPtr(true),
			ChatID:   strPtr("12345"),
			APIBase:  strPtr(tg.Server.URL),
			BotToken: strPtr(fullTok),
		},
	})

	code, raw := srv.client.TestNotification(t, "telegram")
	if code != http.StatusBadGateway {
		t.Fatalf("telegram HTTP 500 = %d, want 502 (%s)", code, string(raw))
	}
	assertNoSecretLeak(t, "telegram 500 HTTP response", string(raw), fullTok, "TG_HTTP_ERR_SECRET_XYZ")
	assertNoSecretLeak(t, "telegram 500 server logs", srv.Logs(), fullTok, "TG_HTTP_ERR_SECRET_XYZ")
}

func TestTier2_F6_TelegramHTTP429RetryAfter(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})
	tg := newMockTelegram(t)
	tg.SetResponse(http.StatusTooManyRequests, `{"ok":false,"description":"Too Many Requests","parameters":{"retry_after":5}}`, false)
	const tok = "777999:TG_429_SECRET"

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Telegram: &TelegramUpdate{
			Enabled:  boolPtr(true),
			ChatID:   strPtr("555"),
			APIBase:  strPtr(tg.Server.URL),
			BotToken: strPtr(tok),
		},
	})

	code, raw := srv.client.TestNotification(t, "telegram")
	if code != http.StatusBadGateway {
		t.Fatalf("telegram 429 = %d, want 502 (%s)", code, string(raw))
	}
	assertNoSecretLeak(t, "telegram 429", string(raw), tok, "TG_429_SECRET")
}

func TestTier2_F6_TelegramEmptyChatIDOrTokenRejected(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	for _, upd := range []NotificationUpdate{
		{Telegram: &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr(""), BotToken: strPtr("11:tok")}},
		{Telegram: &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("12345"), BotToken: strPtr("")}},
	} {
		code, _, raw := srv.client.PutNotifications(t, upd)
		if code != http.StatusBadRequest {
			t.Fatalf("expected 400 for incomplete telegram config, got %d (%s)", code, string(raw))
		}
	}
}

func TestTier2_F6_TelegramUTF8BoundarySplit4096(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	tg := newMockTelegram(t)

	// Multi-byte Vietnamese runes spanning past 4096 characters.
	for i := 0; i < 65; i++ {
		seedJob(t, srv.opts.DBPath, jobSeed{
			Title:     fmt.Sprintf("Kỹ sư Phần mềm Cấp cao #%02d — %s", i+1, strings.Repeat("ĐàNẵng", 12)),
			Company:   fmt.Sprintf("Công ty Công nghệ #%02d", i+1),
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
			ChatID:   strPtr("909090"),
			APIBase:  strPtr(tg.Server.URL),
			BotToken: strPtr("1212:TG_UTF8_SPLIT"),
		},
	})

	tg.WaitFor(t, 2, singleWaitTimeout)
	waitForLastDailyDate(t, srv.opts.DBPath, localTodayDate(now), 10*time.Second)
	calls := tg.Calls()
	if len(calls) < 2 {
		t.Fatalf("expected >= 2 telegram chunks, got %d", len(calls))
	}
	for i, c := range calls {
		if !utf8.ValidString(c.Text) {
			t.Fatalf("telegram UTF-8 chunk %d is invalid UTF-8", i)
		}
		if len([]rune(c.Text)) > 4096 {
			t.Fatalf("telegram UTF-8 chunk %d exceeded 4096 runes: %d", i, len([]rune(c.Text)))
		}
	}
}

// --- F7 Boundary & Negative Tests (SSRF Policy) ---

func TestTier2_F7_HostedNonOwnerBlocksMetadata169254(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{Owner: "alice"})
	bob := h.UserClient("bob")

	for _, upd := range []NotificationUpdate{
		{Ntfy: &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("http://169.254.169.254/latest/meta-data/"), Topic: strPtr("t")}},
		{Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr("http://169.254.169.254/latest/meta-data/")}},
		{Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr("http://169.254.169.254/alerts/kuma"), Token: strPtr("t")}},
	} {
		code, _, raw := bob.PutNotifications(t, upd)
		if code != http.StatusBadRequest {
			t.Fatalf("metadata SSRF: expected 400, got %d (%s)", code, string(raw))
		}
	}
}

func TestTier2_F7_HostedNonOwnerBlocksIPv6LoopbackAndCGNAT(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{Owner: "alice"})
	bob := h.UserClient("bob")

	for _, target := range []string{
		"http://[::1]:8790/alerts/kuma",
		"http://[::ffff:127.0.0.1]/hook",
		"http://100.64.0.1/hook",
	} {
		code, _, raw := bob.PutNotifications(t, NotificationUpdate{
			Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(target)},
		})
		if code != http.StatusBadRequest {
			t.Fatalf("SSRF %s: expected 400, got %d (%s)", target, code, string(raw))
		}
	}
}

// Note: Dial-time 302 redirect-to-loopback and DNS-rebinding SSRF require a public-IP origin
// and are verified in Tier 5 white-box tests with an injected transport/resolver.
func TestTier2_F7_HostedNonOwnerBlocksEncodedLoopbackAndAllHTTPChannels(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{Owner: "alice"})
	bob := h.UserClient("bob")

	cases := []struct {
		name string
		upd  NotificationUpdate
	}{
		{"zalo 127.0.0.1", NotificationUpdate{Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr("http://127.0.0.1:8790/alerts/kuma"), Token: strPtr("t")}}},
		{"zalo octal 0177.0.0.1", NotificationUpdate{Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr("http://0177.0.0.1:8080/alerts/kuma"), Token: strPtr("t")}}},
		{"telegram api_base 127.0.0.1", NotificationUpdate{Telegram: &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("123"), APIBase: strPtr("http://127.0.0.1:8099"), BotToken: strPtr("11:tok")}}},
		{"telegram api_base ::1", NotificationUpdate{Telegram: &TelegramUpdate{Enabled: boolPtr(true), ChatID: strPtr("123"), APIBase: strPtr("http://[::1]:8099"), BotToken: strPtr("11:tok")}}},
		{"webhook octal 0177.0.0.1", NotificationUpdate{Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr("http://0177.0.0.1:8080/hook")}}},
		{"webhook decimal 2130706433", NotificationUpdate{Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr("http://2130706433/hook")}}},
	}

	for _, tc := range cases {
		code, _, raw := bob.PutNotifications(t, tc.upd)
		if code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400 SSRF block, got %d (%s)", tc.name, code, string(raw))
		}
	}
}

func TestTier2_F7_HostedNonOwnerBlocksFileAndNonHTTPSchemes(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{Owner: "alice"})
	bob := h.UserClient("bob")

	for _, target := range []string{
		"file:///etc/passwd",
		"gopher://127.0.0.1:6379/",
	} {
		code, _, raw := bob.PutNotifications(t, NotificationUpdate{
			Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(target)},
		})
		if code != http.StatusBadRequest {
			t.Fatalf("non-HTTP scheme %s: expected 400, got %d (%s)", target, code, string(raw))
		}
	}
}

func TestTier2_F7_HostedNonOwnerCannotDisableOwnerSSRFViaCaseOrTrailingDot(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{Owner: "alice"})
	bob := h.UserClient("bob")

	for _, target := range []string{
		"http://LOCALHOST./alerts/kuma",
		"http://0.0.0.0:8090/healthz",
	} {
		code, _, raw := bob.PutNotifications(t, NotificationUpdate{
			Zalo: &ZaloUpdate{Enabled: boolPtr(true), EndpointURL: strPtr(target), Token: strPtr("t")},
		})
		if code != http.StatusBadRequest {
			t.Fatalf("obfuscated loopback %s: expected 400, got %d (%s)", target, code, string(raw))
		}
	}
}

// --- F8 Boundary & Negative Tests (Daily Schedule) ---

func TestTier2_F8_HostedDisabledUserSchedulerPaused(t *testing.T) {
	t.Parallel()
	now := time.Now()
	usersDir := filepath.Join(t.TempDir(), "users")
	usersFile := filepath.Join(t.TempDir(), "users_database.yml")
	writeAutheliaUsersFile(t, usersFile, map[string]bool{"alice": false})

	h := startHostedServer(t, hostedServerOpts{UsersDir: usersDir, UsersFile: usersFile, Owner: "alice"})
	alice := h.UserClient("alice")
	hook := newMockHTTPChannel(t)

	seedJob(t, filepath.Join(usersDir, "alice", "braveduck.db"), jobSeed{Title: "Paused Job", Company: "P", Status: "saved", SavedAt: now})
	// Disable alice before configuring due schedule.
	writeAutheliaUsersFile(t, usersFile, map[string]bool{"alice": true})
	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/paused")},
	})

	time.Sleep(70 * time.Second)
	if len(hook.Requests()) != 0 {
		t.Fatalf("disabled user scheduler fired %d times, want 0", len(hook.Requests()))
	}
}

func TestTier2_F8_HostedReEnabledUserSchedulerResumes(t *testing.T) {
	t.Parallel()
	now := time.Now()
	usersDir := filepath.Join(t.TempDir(), "users")
	usersFile := filepath.Join(t.TempDir(), "users_database.yml")
	writeAutheliaUsersFile(t, usersFile, map[string]bool{"alice": false})

	h := startHostedServer(t, hostedServerOpts{UsersDir: usersDir, UsersFile: usersFile, Owner: "alice"})
	alice := h.UserClient("alice")
	hook := newMockHTTPChannel(t)

	seedJob(t, filepath.Join(usersDir, "alice", "braveduck.db"), jobSeed{Title: "Resume Job", Company: "R", Status: "saved", SavedAt: now})
	writeAutheliaUsersFile(t, usersFile, map[string]bool{"alice": true})
	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/resume")},
	})

	time.Sleep(5 * time.Second)
	if len(hook.Requests()) != 0 {
		t.Fatalf("fired while disabled")
	}

	// Ensure mtime/size changes cleanly on Authelia file reload.
	time.Sleep(1100 * time.Millisecond)
	writeAutheliaUsersFile(t, usersFile, map[string]bool{"alice": false})
	hook.WaitFor(t, 1, hostedWaitTimeout)
}

func TestTier2_F8_NoEnabledChannelsSkipsWithoutMarkingSent(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{Title: "No Channel Yet", Company: "N", Status: "saved", SavedAt: now})
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
	})

	time.Sleep(65 * time.Second)
	if _, val, ok := getLastDailyDate(t, srv.opts.DBPath); ok && val == localTodayDate(now) {
		t.Fatalf("expected notify_last_daily_date NOT set when 0 channels enabled, got %q", val)
	}

	// Enabling webhook later same day should now fire on next tick.
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/later")},
	})
	hook.WaitFor(t, 1, singleWaitTimeout)
}

func TestTier2_F8_ChangingScheduleTimeForwardSameDayDoesNotRefire(t *testing.T) {
	t.Parallel()
	now := safeNowForFutureSchedule(t)
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Single Fire Job", Company: "S", Status: "saved", SavedAt: now})
	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/fwd")},
	})
	hook.WaitFor(t, 1, singleWaitTimeout)
	waitForLastDailyDate(t, srv.opts.DBPath, localTodayDate(now), 10*time.Second)

	// Move schedule_time forward by 1 minute on the same day.
	nextMin := safeNowForFutureSchedule(t).In(time.Local).Add(1 * time.Minute).Format("15:04")
	srv.client.MustPutNotifications(t, NotificationUpdate{
		ScheduleTime: strPtr(nextMin),
	})
	time.Sleep(70 * time.Second)
	if got := len(hook.Requests()); got != 1 {
		t.Fatalf("expected still 1 delivery after moving schedule_time forward same day, got %d", got)
	}
}

func TestTier2_F8_TimezoneLocalDayBoundary(t *testing.T) {
	t.Parallel()
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		loc = time.FixedZone("ICT", 7*3600)
	}
	nowLocal := time.Now().In(loc)
	for nowLocal.Hour() == 23 && nowLocal.Minute() >= 59 {
		time.Sleep(500 * time.Millisecond)
		nowLocal = time.Now().In(loc)
	}
	todayMidnight := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	// Yesterday 23:30 local (= 16:30 UTC) vs Today 00:30 local (= 17:30 UTC previous UTC day!).
	yesterdayLate := todayMidnight.Add(-30 * time.Minute)
	todayEarly := todayMidnight.Add(30 * time.Minute)

	srv := startSingleServer(t, singleServerOpts{
		ExtraEnv: []string{"TZ=Asia/Ho_Chi_Minh"},
	})
	hook := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Yesterday 2330 Local", Company: "Y", Status: "saved", SavedAt: yesterdayLate})
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Today 0030 Local", Company: "T", Status: "saved", SavedAt: todayEarly})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(nowLocal)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/tz")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(reqs[0].Body, "1 job found today") {
		t.Fatalf("TZ local-day boundary expected '1 job found today', got %s", reqs[0].Body)
	}
}

// --- F9 Boundary & Negative Tests (Alerts & Dedup) ---

func TestTier2_F9_DeadlineBoundaries0And7Included_8AndNeg1Excluded(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Day0Job", Company: "D0", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 0)})
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Day7Job", Company: "D7", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 7)})
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Day8Job", Company: "D8", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 8)})
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "DayNeg1Job", Company: "DN", Status: "saved", SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, -1)})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/bounds")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	body := reqs[0].Body
	if !strings.Contains(body, "2 job is nearly closed, please send cv") {
		t.Fatalf("expected exactly 2 boundary jobs (0d, 7d), got %s", body)
	}
	if !strings.Contains(body, "Day0Job") || !strings.Contains(body, "Day7Job") || strings.Contains(body, "Day8Job") || strings.Contains(body, "DayNeg1Job") {
		t.Fatalf("deadline boundary filtering mismatch: %s", body)
	}
}

func TestTier2_F9_NonDeadlineExpiryKindsExcluded(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	// One job saved today so daily digest still sends, plus 4 non-deadline saved jobs.
	seedJob(t, srv.opts.DBPath, jobSeed{Title: "TodayAnchor", Company: "Anchor", Status: "saved", SavedAt: now})
	for _, exp := range []string{"", "unknown", "applied:" + localTodayDate(now), "expire:not-a-date"} {
		seedJob(t, srv.opts.DBPath, jobSeed{Title: "NonDeadline-" + exp, Company: "ND", Status: "saved", SavedAt: yesterday, ExpiresAt: exp})
	}

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/nondeadline")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if strings.Contains(reqs[0].Body, "nearly closed") {
		t.Fatalf("non-deadline jobs triggered closing alert: %s", reqs[0].Body)
	}
}

func TestTier2_F9_AppliedInterviewOfferClosedStagesExcluded(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{Title: "TodayAnchor", Company: "Anchor", Status: "saved", SavedAt: now})
	for _, st := range []string{"applied", "interview", "offer", "closed"} {
		seedJob(t, srv.opts.DBPath, jobSeed{Title: "Stage-" + st, Company: "S", Status: st, SavedAt: yesterday, ExpiresAt: expireOffsetDate(now, 2)})
	}

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/stages")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if strings.Contains(reqs[0].Body, "nearly closed") {
		t.Fatalf("non-open stages triggered closing alert: %s", reqs[0].Body)
	}
}

func TestTier2_F9_ZeroFoundTodayAndZeroClosingBehavior(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/empty")},
	})

	time.Sleep(65 * time.Second)
	if len(hook.Requests()) != 0 {
		t.Fatalf("expected 0 alerts when 0 found today and 0 closing, got %+v", hook.Requests())
	}
}

func TestTier2_F9_JobMovedAppliedThenBackToSavedPreservesReminderDedup(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")
	hook := newMockHTTPChannel(t)

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	jobID := seedJob(t, dbPath, jobSeed{
		Title:     "Toggle Applied Job",
		Company:   "Restore Co",
		Status:    "saved",
		SavedAt:   yesterday,
		ExpiresAt: expireOffsetDate(now, 3),
	})

	srv1.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/toggle")},
	})
	hook.WaitFor(t, 1, singleWaitTimeout)
	waitForClosingReminders(t, dbPath, 1, 10*time.Second)
	waitForLastDailyDate(t, dbPath, localTodayDate(now), 10*time.Second)

	// Move saved -> applied -> saved (restores deadline_before_applied).
	srv1.client.PatchJobStatus(t, jobID, "applied")
	srv1.client.PatchJobStatus(t, jobID, "saved")
	_ = srv1.Stop()

	// Next day tick must still respect sent_closing_reminders.
	setLastDailyDate(t, dbPath, localYesterdayDate(now))
	seedJob(t, dbPath, jobSeed{Title: "Day2Anchor", Company: "A", Status: "saved", SavedAt: now})
	hook.Reset()

	_ = startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if strings.Contains(reqs[0].Body, "Toggle Applied Job") || strings.Contains(reqs[0].Body, "nearly closed") {
		t.Fatalf("job %d re-reminded after applied->saved roundtrip: %s", jobID, reqs[0].Body)
	}
}

func TestTier2_F9_DeleteRemindedJobCascadesReminderRow(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	jobID := seedJob(t, srv.opts.DBPath, jobSeed{
		Title:     "Cascade Delete Job",
		Company:   "Cascade Co",
		Status:    "saved",
		SavedAt:   yesterday,
		ExpiresAt: expireOffsetDate(now, 2),
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/cascade")},
	})
	hook.WaitFor(t, 1, singleWaitTimeout)

	if rows := waitForClosingReminders(t, srv.opts.DBPath, 1, 10*time.Second); len(rows) != 1 || rows[0].JobID != jobID {
		t.Fatalf("expected 1 reminder row before delete, got %+v", rows)
	}

	srv.client.DeleteJob(t, jobID)
	if rows := sentClosingReminders(t, srv.opts.DBPath); len(rows) != 0 {
		t.Fatalf("expected sent_closing_reminders cascade-deleted, got %+v", rows)
	}
}

func TestTier2_F9_AllChannelsFailDoesNotMarkReminderSent(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)
	hook.SetResponse(http.StatusInternalServerError, `{"error":"down"}`)

	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:     "Retry After Outage Job",
		Company:   "Outage Co",
		Status:    "saved",
		SavedAt:   yesterday,
		ExpiresAt: expireOffsetDate(now, 2),
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/fail")},
	})

	hook.WaitFor(t, 1, singleWaitTimeout)
	time.Sleep(500 * time.Millisecond)

	if rows := sentClosingReminders(t, srv.opts.DBPath); len(rows) != 0 {
		t.Fatalf("expected 0 sent_closing_reminders after failed delivery, got %+v", rows)
	}
	if _, val, ok := getLastDailyDate(t, srv.opts.DBPath); ok && val == localTodayDate(now) {
		t.Fatalf("expected last_daily_date not locked out after total channel failure")
	}

	// Recover mock and verify next tick succeeds and records reminder.
	hook.SetResponse(http.StatusOK, `{"ok":true}`)
	hook.WaitFor(t, 2, singleWaitTimeout)
	if rows := waitForClosingReminders(t, srv.opts.DBPath, 1, 10*time.Second); len(rows) != 1 {
		t.Fatalf("expected 1 reminder recorded after recovery, got %+v", rows)
	}
}

// --- F10 Boundary & Negative Tests (Hosted Isolation) ---

func TestTier2_F10_HostedBadProxySecretGets403(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{})
	alice := h.UserClient("alice")

	for _, sec := range []string{"", "wrong-secret-012345678901234567890123"} {
		code, _, raw, err := alice.DoRaw(http.MethodGet, "/api/notifications", nil, map[string]string{
			"X-Braveduck-Proxy-Secret": sec,
		})
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if code != http.StatusForbidden {
			t.Fatalf("proxy secret %q: expected 403, got %d (%s)", sec, code, string(raw))
		}
	}
}

func TestTier2_F10_HostedInvalidUsernameRejected403(t *testing.T) {
	t.Parallel()
	usersDir := filepath.Join(t.TempDir(), "users")
	h := startHostedServer(t, hostedServerOpts{UsersDir: usersDir})
	c := &serverClient{BaseURL: h.BaseURL, ProxySecret: h.ProxySecret, UserHeader: h.UserHeader, HTTP: h.httpClient}

	for _, badUser := range []string{"../evil", ".hidden"} {
		code, _, raw, err := c.DoRaw(http.MethodGet, "/api/notifications", nil, map[string]string{
			"Remote-User": badUser,
		})
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if code != http.StatusForbidden {
			t.Fatalf("bad user %q: expected 403, got %d (%s)", badUser, code, string(raw))
		}
	}
}

func TestTier2_F10_HostedCrossUserAPITokenRejected401(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{})
	alice := h.UserClient("alice")
	bob := h.UserClient("bob")

	code, _, raw, err := bob.DoRaw(http.MethodGet, "/api/notifications", nil, map[string]string{
		"Authorization": "Bearer " + alice.Token,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if code != http.StatusUnauthorized {
		t.Fatalf("bob using alice token = %d, want 401 (%s)", code, string(raw))
	}
}

func TestTier2_F10_HostedMaxUsers503DoesNotAffectExistingNotifs(t *testing.T) {
	t.Parallel()
	h := startHostedServer(t, hostedServerOpts{MaxUsers: 2, Owner: "alice"})
	alice := h.UserClient("alice")
	bob := h.UserClient("bob")

	hook := newMockHTTPChannel(t)
	alice.MustPutNotifications(t, NotificationUpdate{
		Webhook: &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/a")},
	})
	_ = bob.GetNotifications(t)

	// 3rd user carol should get 503.
	code, _, raw, err := alice.DoRaw(http.MethodGet, "/", nil, map[string]string{
		"Remote-User":   "carol",
		"Authorization": "",
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if code != http.StatusServiceUnavailable {
		t.Fatalf("3rd user on max-users=2 got %d, want 503 (%s)", code, string(raw))
	}

	tcode, traw := alice.TestNotification(t, "webhook")
	if tcode != http.StatusOK {
		t.Fatalf("existing user alice failed after carol 503: %d %s", tcode, string(traw))
	}
}

func TestTier2_F10_HostedUnreadableUsersFilePausesNobody(t *testing.T) {
	t.Parallel()
	now := time.Now()
	usersDir := filepath.Join(t.TempDir(), "users")
	missingUsersFile := filepath.Join(t.TempDir(), "does-not-exist.yml")

	h := startHostedServer(t, hostedServerOpts{UsersDir: usersDir, UsersFile: missingUsersFile, Owner: "alice"})
	alice := h.UserClient("alice")
	hook := newMockHTTPChannel(t)

	seedJob(t, filepath.Join(usersDir, "alice", "braveduck.db"), jobSeed{Title: "Unpaused Job", Company: "U", Status: "saved", SavedAt: now})
	alice.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/unpaused")},
	})

	hook.WaitFor(t, 1, hostedWaitTimeout)
}

// --- F11 Boundary & Negative Tests (Auth & UI) ---

func TestTier2_F11_MissingAndBadAuthHeaderShapes(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	for _, hdr := range []string{"Basic dXNlcjpwYXNz", "Bearer", "Bearer ", "Bearer wrong"} {
		code, _, raw, err := srv.client.DoRaw(http.MethodGet, "/api/notifications", nil, map[string]string{"Authorization": hdr})
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if code != http.StatusUnauthorized {
			t.Fatalf("auth %q = %d, want 401 (%s)", hdr, code, string(raw))
		}
	}
}

func TestTier2_F11_MethodNotAllowedOrNotFoundOnUnknownNotificationPath(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	for _, tc := range []struct {
		method, path string
	}{
		{http.MethodDelete, "/api/notifications"},
		{http.MethodGet, "/api/notifications/unknown"},
	} {
		code, _, raw, err := srv.client.DoRaw(tc.method, tc.path, nil, nil)
		if err != nil {
			t.Fatalf("%s %s err: %v", tc.method, tc.path, err)
		}
		if code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s = %d, want 404 or 405 (%s)", tc.method, tc.path, code, string(raw))
		}
	}
}

func TestTier2_F11_DifferentRunTokenInvalidatedAfterRestart(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dbPath := filepath.Join(home, ".braveduck", "braveduck.db")

	srv1 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	oldToken := srv1.client.Token
	_ = srv1.Stop()

	srv2 := startSingleServer(t, singleServerOpts{HomeDir: home, DBPath: dbPath})
	code, _, raw, err := srv2.client.DoRaw(http.MethodGet, "/api/notifications", nil, map[string]string{
		"Authorization": "Bearer " + oldToken,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if code != http.StatusUnauthorized {
		t.Fatalf("old run token after restart = %d, want 401 (%s)", code, string(raw))
	}
}

func TestTier2_F11_EmbeddedAppUsesNoStoreCacheHeader(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	for _, path := range []string{"/", "/index.html"} {
		code, hdr, _, err := srv.client.DoRaw(http.MethodGet, path, nil, map[string]string{"Authorization": ""})
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		if code != http.StatusOK || hdr.Get("Cache-Control") != "no-store" {
			t.Fatalf("GET %s code=%d Cache-Control=%q", path, code, hdr.Get("Cache-Control"))
		}
	}
}

func TestTier2_F11_BoardLanguageEnvVietnameseVsEnglish(t *testing.T) {
	t.Parallel()
	srvVI := startSingleServer(t, singleServerOpts{})
	srvEN := startSingleServer(t, singleServerOpts{Lang: "en"})

	_, _, viHTML, err := srvVI.client.DoRaw(http.MethodGet, "/", nil, map[string]string{"Authorization": ""})
	if err != nil {
		t.Fatalf("GET / vi: %v", err)
	}
	_, _, enHTML, err := srvEN.client.DoRaw(http.MethodGet, "/", nil, map[string]string{"Authorization": ""})
	if err != nil {
		t.Fatalf("GET / en: %v", err)
	}
	if !strings.Contains(string(viHTML), `<html lang="vi">`) {
		t.Fatalf("expected <html lang=\"vi\"> for default, got %s", string(viHTML[:minInt(200, len(viHTML))]))
	}
	if !strings.Contains(string(enHTML), `<html lang="en">`) {
		t.Fatalf("expected <html lang=\"en\"> for BRAVEDUCK_LANG=en, got %s", string(enHTML[:minInt(200, len(enHTML))]))
	}
}

// --- Additional Tier 2 Tests (T2-58 .. T2-60) ---

func TestTier2_F1_ConcurrentNotificationUpdatesAreRaceSafe(t *testing.T) {
	t.Parallel()
	srv := startSingleServer(t, singleServerOpts{})

	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 10; i++ {
		i := i
		wg.Add(2)
		go func() {
			defer wg.Done()
			code, _, raw := srv.client.PutNotifications(t, NotificationUpdate{
				Enabled:      boolPtr(true),
				ScheduleTime: strPtr(fmt.Sprintf("0%d:15", i%10)),
				Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr("http://127.0.0.1:8081"), Topic: strPtr(fmt.Sprintf("topic-%d", i))},
			})
			if code != http.StatusOK {
				errs <- fmt.Errorf("PUT %d = %d: %s", i, code, string(raw))
			}
		}()
		go func() {
			defer wg.Done()
			code, _, raw, err := srv.client.DoRaw(http.MethodGet, "/api/notifications", nil, nil)
			if err != nil || code != http.StatusOK {
				errs <- fmt.Errorf("GET %d = %d (%v): %s", i, code, err, string(raw))
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent update/read failure: %v", err)
	}
}

func TestTier2_F9_LegacyBareISODeadlineFormatSupported(t *testing.T) {
	t.Parallel()
	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	srv := startSingleServer(t, singleServerOpts{})
	hook := newMockHTTPChannel(t)

	bareDate := strings.TrimPrefix(expireOffsetDate(now, 3), "expire:")
	seedJob(t, srv.opts.DBPath, jobSeed{
		Title:     "Legacy Bare ISO Job",
		Company:   "Legacy Co",
		Status:    "saved",
		SavedAt:   yesterday,
		ExpiresAt: bareDate,
	})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Webhook:      &WebhookUpdate{Enabled: boolPtr(true), URL: strPtr(hook.Server.URL + "/legacy")},
	})

	reqs := hook.WaitFor(t, 1, singleWaitTimeout)
	if !strings.Contains(reqs[0].Body, "1 job is nearly closed, please send cv") || !strings.Contains(reqs[0].Body, "Legacy Bare ISO Job") {
		t.Fatalf("legacy bare ISO deadline ignored: %s", reqs[0].Body)
	}
}

func TestTier2_F3_EmailDisabledChannelSkippedDuringDailyRun(t *testing.T) {
	t.Parallel()
	now := time.Now()
	srv := startSingleServer(t, singleServerOpts{})
	smtpSrv := startMockSMTP(t, mockSMTPOpts{})
	ntfy := newMockHTTPChannel(t)

	seedJob(t, srv.opts.DBPath, jobSeed{Title: "Ntfy Only Job", Company: "N Co", Status: "saved", SavedAt: now})

	srv.client.MustPutNotifications(t, NotificationUpdate{
		Enabled:      boolPtr(true),
		ScheduleTime: strPtr(dueScheduleTime(now)),
		Ntfy:         &NtfyUpdate{Enabled: boolPtr(true), URL: strPtr(ntfy.Server.URL), Topic: strPtr("only-ntfy")},
		Email:        &EmailUpdate{Enabled: boolPtr(false), Host: strPtr(smtpSrv.Host), Port: intPtr(smtpSrv.Port), TLSMode: strPtr("none"), From: strPtr("a@b.com"), To: strPtr("c@d.com")},
	})

	ntfy.WaitFor(t, 1, singleWaitTimeout)
	waitForLastDailyDate(t, srv.opts.DBPath, localTodayDate(now), 10*time.Second)
	time.Sleep(300 * time.Millisecond)
	if got := len(smtpSrv.Emails()); got != 0 {
		t.Fatalf("disabled email channel still sent %d email(s)", got)
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
