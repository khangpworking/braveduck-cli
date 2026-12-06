package notify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSendAllDispatchesEnabledChannelsIndependently(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer okSrv.Close()

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"Zalo account is not logged in"}`))
	}))
	defer failSrv.Close()

	results := SendAll(context.Background(), AllConfig{
		Ntfy: NtfyConfig{
			Enabled: true,
			URL:     okSrv.URL,
			Topic:   "jobs",
		},
		Email: EmailConfig{
			Enabled: false,
		},
		Webhook: WebhookConfig{
			Enabled: true,
			URL:     okSrv.URL,
		},
		Zalo: ZaloConfig{
			Enabled:     true,
			EndpointURL: failSrv.URL + "/alerts/kuma",
			Token:       "zalo_tok_secret",
		},
		Telegram: TelegramConfig{
			Enabled:  true,
			BotToken: "123:tg_secret",
			ChatID:   "77",
			APIBase:  okSrv.URL,
		},
	}, Message{
		Title:        "3 job found today",
		Body:         "3 job found today",
		FoundToday:   3,
		ClosingCount: 0,
	}, SendOptions{AllowLoopback: true})

	if len(results) != 4 {
		t.Fatalf("len(results) = %d, want 4", len(results))
	}
	want := map[string]bool{
		"ntfy":     true,
		"webhook":  true,
		"zalo":     false,
		"telegram": true,
	}
	for _, r := range results {
		expected, ok := want[r.Channel]
		if !ok {
			t.Fatalf("unexpected channel result: %+v", r)
		}
		if r.OK != expected {
			t.Fatalf("channel %s OK=%v (err=%q), want %v", r.Channel, r.OK, r.Error, expected)
		}
		if !r.OK && !strings.Contains(r.Error, "503") {
			t.Fatalf("expected 503 error for zalo, got %q", r.Error)
		}
	}
}

func TestRedactTextLowercasePercentEscapes(t *testing.T) {
	secret := "987654:ABC+def/ghi=123_xyz-0"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`proxy error for /bot987654:ABC+def%2fghi=123_xyz-0/sendMessage and /bot987654:abc+def%2fghi=123_xyz-0/sendMessage and query=987654%3aabc%2bdef%2fghi%3d123_xyz-0`))
	}))
	defer srv.Close()

	err := SendTelegram(context.Background(), TelegramConfig{
		Enabled:  true,
		BotToken: secret,
		ChatID:   "42",
		APIBase:  srv.URL,
	}, Message{Title: "Alert", Body: "Body"}, SendOptions{AllowLoopback: true})
	if err == nil {
		t.Fatal("expected error on 502")
	}
	msg := err.Error()
	for _, leaked := range []string{
		secret,
		"987654:ABC+def%2fghi=123_xyz-0",
		"987654:abc+def%2fghi=123_xyz-0",
		"987654%3aabc%2bdef%2fghi%3d123_xyz-0",
	} {
		if strings.Contains(msg, leaked) {
			t.Fatalf("error leaked secret variant %q: %v", leaked, err)
		}
	}
	if !strings.Contains(msg, redacted) {
		t.Fatalf("expected %q marker in error: %v", redacted, err)
	}
}

func TestRedactTextJSEncodeURIComponent(t *testing.T) {
	secret := "zalo_sec_!@#123_XYZ/+="
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`echoed=zalo_sec_!%40%23123_XYZ%2F%2B%3D and lower=zalo_sec_!%40%23123_xyz%2f%2b%3d`))
	}))
	defer srv.Close()

	err := SendZalo(context.Background(), ZaloConfig{
		Enabled:     true,
		EndpointURL: srv.URL + "/alerts/kuma",
		Token:       secret,
	}, Message{Title: "Alert", Body: "Body"}, SendOptions{AllowLoopback: true})
	if err == nil {
		t.Fatal("expected error on 502")
	}
	msg := err.Error()
	for _, leaked := range []string{
		secret,
		"zalo_sec_!%40%23123_XYZ%2F%2B%3D",
		"zalo_sec_!%40%23123_xyz%2f%2b%3d",
	} {
		if strings.Contains(msg, leaked) {
			t.Fatalf("error leaked JS encodeURIComponent variant %q: %v", leaked, err)
		}
	}
	if !strings.Contains(msg, redacted) {
		t.Fatalf("expected %q marker in error: %v", redacted, err)
	}
}

func TestSendAllConcurrentNoStarvation(t *testing.T) {
	slowNtfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(600 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer slowNtfy.Close()

	var tgHits atomic.Int32
	fastTG := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tgHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer fastTG.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	results := SendAll(ctx, AllConfig{
		Ntfy: NtfyConfig{
			Enabled: true,
			URL:     slowNtfy.URL,
			Topic:   "jobs",
		},
		Telegram: TelegramConfig{
			Enabled:  true,
			BotToken: "123:tg_secret",
			ChatID:   "42",
			APIBase:  fastTG.URL,
		},
	}, Message{Title: "Alert", Body: "Body"}, SendOptions{AllowLoopback: true})

	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2: %+v", len(results), results)
	}
	if results[0].Channel != "ntfy" || results[0].OK {
		t.Fatalf("expected results[0] = ntfy failure, got %+v", results[0])
	}
	if results[1].Channel != "telegram" || !results[1].OK {
		t.Fatalf("expected results[1] = telegram success, got %+v (tgHits=%d)", results[1], tgHits.Load())
	}
	if tgHits.Load() != 1 {
		t.Fatalf("tgHits = %d, want 1", tgHits.Load())
	}
}

func TestSendAllDeterministicOrderWithStaggeredDelays(t *testing.T) {
	smtpSrv := newMockSMTPServer(t, "none", "", "")
	ntfySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(40 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer ntfySrv.Close()

	webhookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(25 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer webhookSrv.Close()

	zaloSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(10 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer zaloSrv.Close()

	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer tgSrv.Close()

	results := SendAll(context.Background(), AllConfig{
		Ntfy:     NtfyConfig{Enabled: true, URL: ntfySrv.URL, Topic: "jobs"},
		Email:    EmailConfig{Enabled: true, Host: "127.0.0.1", Port: smtpSrv.port(), From: "a@b.com", To: "c@d.com", TLSMode: "none"},
		Webhook:  WebhookConfig{Enabled: true, URL: webhookSrv.URL},
		Zalo:     ZaloConfig{Enabled: true, EndpointURL: zaloSrv.URL + "/alerts/kuma", Token: "zalo_tok"},
		Telegram: TelegramConfig{Enabled: true, BotToken: "123:tg", ChatID: "77", APIBase: tgSrv.URL},
	}, Message{Title: "2 job found today", Body: "2 job found today"}, SendOptions{AllowLoopback: true})

	wantOrder := []string{"ntfy", "email", "webhook", "zalo", "telegram"}
	if len(results) != len(wantOrder) {
		t.Fatalf("len(results) = %d, want %d", len(results), len(wantOrder))
	}
	for i, want := range wantOrder {
		if results[i].Channel != want || !results[i].OK {
			t.Fatalf("results[%d] = %+v, want Channel=%q OK=true", i, results[i], want)
		}
	}
}

func TestAllValidatorsRejectControlChars(t *testing.T) {
	ctx := context.Background()
	controls := []string{"\x00", "\x07", "\t", "\n", "\r", "\x1b", "\x7f", "\u0085"}
	for _, c := range controls {
		val := "abc" + c + "def"
		if err := ValidateNtfy(ctx, NtfyConfig{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "jobs", Token: val}, true); err == nil {
			t.Fatalf("ValidateNtfy accepted control %q in bearer Token", c)
		}
		if err := ValidateNtfy(ctx, NtfyConfig{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "jobs", Username: "alice", Token: val}, true); err == nil {
			t.Fatalf("ValidateNtfy accepted control %q in basic Password", c)
		}
		if err := ValidateWebhook(ctx, WebhookConfig{Enabled: true, URL: "http://127.0.0.1:8080/hook", Secret: val}, true); err == nil {
			t.Fatalf("ValidateWebhook accepted control %q in Secret", c)
		}
		if err := ValidateEmail(ctx, EmailConfig{Enabled: true, Host: "127.0.0.1", Port: 25, From: "a@b.com", To: "c@d.com", Password: val, TLSMode: "none"}, true); err == nil {
			t.Fatalf("ValidateEmail accepted control %q in Password", c)
		}
		if err := ValidateZalo(ctx, ZaloConfig{Enabled: true, EndpointURL: "http://127.0.0.1:8790/alerts/kuma", Token: val}, true); err == nil {
			t.Fatalf("ValidateZalo accepted control %q in Token", c)
		}
		if err := ValidateTelegram(ctx, TelegramConfig{Enabled: true, BotToken: "123:" + val, ChatID: "42"}, true); err == nil {
			t.Fatalf("ValidateTelegram accepted control %q in BotToken", c)
		}
		if err := ValidateTelegram(ctx, TelegramConfig{Enabled: true, BotToken: "123:abc", ChatID: val}, true); err == nil {
			t.Fatalf("ValidateTelegram accepted control %q in ChatID", c)
		}
	}
}
