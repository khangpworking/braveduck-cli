package api

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/service"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

func newNotifyAPIServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.key"), key, 0o600); err != nil {
		t.Fatal(err)
	}
	svc := service.New(st)
	svc.SetDataDir(dir)
	ts := httptest.NewServer(Handler(st, svc, testToken))
	t.Cleanup(func() { ts.Close(); _ = st.Close() })
	return ts
}

func TestNotificationsAPIAuthAndHostGuard(t *testing.T) {
	ts := newNotifyAPIServer(t)

	for _, ep := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/notifications", ""},
		{http.MethodPut, "/api/notifications", `{}`},
		{http.MethodPost, "/api/notifications/test", `{"channel":"ntfy"}`},
	} {
		// Unauthenticated -> 401
		req, _ := http.NewRequest(ep.method, ts.URL+ep.path, strings.NewReader(ep.body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d, want 401", ep.method, ep.path, resp.StatusCode)
		}

		// Non-loopback Host -> 403
		req2, _ := http.NewRequest(ep.method, ts.URL+ep.path, strings.NewReader(ep.body))
		req2.Host = "evil.example.com"
		req2.Header.Set("Authorization", "Bearer "+testToken)
		resp2, err := http.DefaultClient.Do(req2)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp2.Body.Close()
		if resp2.StatusCode != http.StatusForbidden {
			t.Fatalf("%s %s bad host = %d, want 403", ep.method, ep.path, resp2.StatusCode)
		}
	}
}

func TestNotificationsAPIRoundTripValidationAndTestEndpoint(t *testing.T) {
	ts := newNotifyAPIServer(t)
	readBody := func(r *http.Response) string {
		b, _ := io.ReadAll(r.Body)
		return string(b)
	}

	// Malformed JSON and >1 MiB body -> 400.
	if resp := do(t, http.MethodPut, ts.URL+"/api/notifications", `{"enabled":true,`); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed JSON = %d, want 400", resp.StatusCode)
	}
	big := fmt.Sprintf(`{"ntfy":{"topic":"%s"}}`, strings.Repeat("a", (1<<20)+1024))
	if resp := do(t, http.MethodPut, ts.URL+"/api/notifications", big); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("oversized JSON = %d, want 400", resp.StatusCode)
	}

	// Invalid schedule_time -> 400.
	if resp := do(t, http.MethodPut, ts.URL+"/api/notifications", `{"schedule_time":"24:00"}`); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad schedule_time = %d, want 400", resp.StatusCode)
	}

	// Mock healthy ntfy endpoint + failing Telegram endpoint (closed port) to check 200 and 502 redaction.
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(okSrv.Close)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	const ntfySec = "ntfy-api-secret-42"
	const tgSec = "777:TG_API_REDACT_99"
	payload := fmt.Sprintf(
		`{"enabled":true,"schedule_time":"08:15","ntfy":{"enabled":true,"url":%q,"topic":"bd","token":%q},"telegram":{"enabled":true,"chat_id":"123","api_base":"http://127.0.0.1:%d","bot_token":%q}}`,
		okSrv.URL, ntfySec, closedPort, tgSec,
	)
	putResp := do(t, http.MethodPut, ts.URL+"/api/notifications", payload)
	putRaw := readBody(putResp)
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT = %d %s", putResp.StatusCode, putRaw)
	}
	if strings.Contains(putRaw, ntfySec) || strings.Contains(putRaw, tgSec) {
		t.Fatalf("PUT leaked secrets: %s", putRaw)
	}

	var cfg service.NotificationSettings
	getResp := do(t, http.MethodGet, ts.URL+"/api/notifications", "")
	getRaw := readBody(getResp)
	if getResp.StatusCode != http.StatusOK || json.Unmarshal([]byte(getRaw), &cfg) != nil {
		t.Fatalf("GET = %d %s", getResp.StatusCode, getRaw)
	}
	if !cfg.Enabled || cfg.ScheduleTime != "08:15" || !cfg.Ntfy.TokenSaved || !cfg.Telegram.BotTokenSaved {
		t.Fatalf("unexpected GET payload: %+v", cfg)
	}
	if strings.Contains(getRaw, ntfySec) || strings.Contains(getRaw, tgSec) {
		t.Fatalf("GET leaked secrets: %s", getRaw)
	}

	// Unknown channel -> 400.
	if resp := do(t, http.MethodPost, ts.URL+"/api/notifications/test", `{"channel":"pagerduty"}`); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown test channel = %d, want 400", resp.StatusCode)
	}

	// Healthy channel -> 200 {"ok":true}.
	okTest := do(t, http.MethodPost, ts.URL+"/api/notifications/test", `{"channel":"ntfy"}`)
	okTestRaw := readBody(okTest)
	if okTest.StatusCode != http.StatusOK {
		t.Fatalf("ntfy test = %d %s", okTest.StatusCode, okTestRaw)
	}
	var reply NotificationTestReply
	if err := json.Unmarshal([]byte(okTestRaw), &reply); err != nil || !reply.OK {
		t.Fatalf("unexpected test reply: %s (%v)", okTestRaw, err)
	}

	// Delivery failure -> 502 with redacted Telegram bot token.
	failTest := do(t, http.MethodPost, ts.URL+"/api/notifications/test", `{"channel":"telegram"}`)
	failRaw := readBody(failTest)
	if failTest.StatusCode != http.StatusBadGateway {
		t.Fatalf("telegram test failure = %d, want 502 (%s)", failTest.StatusCode, failRaw)
	}
	if strings.Contains(failRaw, tgSec) || strings.Contains(failRaw, "TG_API_REDACT_99") {
		t.Fatalf("502 response leaked Telegram token: %s", failRaw)
	}
	if !strings.Contains(failRaw, "[redacted]") {
		t.Fatalf("502 response missing [redacted] marker: %s", failRaw)
	}
}
