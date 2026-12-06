package hosted

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/service"
)

func startHostedPlainSMTP(t *testing.T) (host string, port int, msgs *[]string, mu *sync.Mutex) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var out []string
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
				write := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
				write("220 localhost ESMTP hosted-test")
				inData := false
				var buf strings.Builder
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
							out = append(out, buf.String())
							m.Unlock()
							write("250 OK")
							continue
						}
						buf.WriteString(line)
						continue
					}
					upper := strings.ToUpper(trimmed)
					switch {
					case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
						write("250 OK")
					case strings.HasPrefix(upper, "MAIL FROM:"), strings.HasPrefix(upper, "RCPT TO:"):
						write("250 OK")
					case upper == "DATA":
						inData = true
						buf.Reset()
						write("354 End data with <CR><LF>.<CR><LF>")
					case upper == "QUIT":
						write("221 Bye")
						return
					default:
						write("250 OK")
					}
				}
			}(c)
		}
	}()
	return "127.0.0.1", ln.Addr().(*net.TCPAddr).Port, &out, &m
}

func TestHostedNotificationsPerUserIsolationAndSSRF(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TYPESAFE_API_KEY", "")

	dir := t.TempDir()
	s, err := New(context.Background(), Options{
		Dir:        dir,
		UserHeader: "Remote-User",
		Secret:     secret,
		MaxUsers:   4,
		Owner:      "alice",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	aliceTok := tokenOf(t, s, "alice")
	bobTok := tokenOf(t, s, "bob")

	var mu sync.Mutex
	var hits []string
	loopbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		hits = append(hits, string(raw))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(loopbackSrv.Close)

	const sharedSecret = "identical-user-secret-42"

	// Owner (alice) can configure loopback HTTP (e.g. local zalo-bot) and save sealed secret.
	code, body := do(t, s, "alice", secret, http.MethodPut, "/api/notifications", aliceTok,
		fmt.Sprintf(`{"enabled":true,"schedule_time":"08:00","zalo":{"enabled":true,"endpoint_url":"%s/alerts/kuma","token":%q}}`, loopbackSrv.URL, sharedSecret))
	if code != http.StatusOK || strings.Contains(body, sharedSecret) {
		t.Fatalf("alice PUT = %d %s", code, body)
	}

	// Non-owner (bob) is blocked from loopback HTTP (400 SSRF), even with the exact same URL.
	code, body = do(t, s, "bob", secret, http.MethodPut, "/api/notifications", bobTok,
		fmt.Sprintf(`{"enabled":true,"zalo":{"enabled":true,"endpoint_url":"%s/alerts/kuma","token":%q}}`, loopbackSrv.URL, sharedSecret))
	if code != http.StatusBadRequest {
		t.Fatalf("bob loopback HTTP = %d, want 400 (%s)", code, body)
	}

	// Bob's GET /api/notifications shows none of alice's settings.
	code, bobGet := do(t, s, "bob", secret, http.MethodGet, "/api/notifications", bobTok, "")
	if code != http.StatusOK {
		t.Fatalf("bob GET = %d %s", code, bobGet)
	}
	var bobCfg service.NotificationSettings
	if err := json.Unmarshal([]byte(bobGet), &bobCfg); err != nil {
		t.Fatal(err)
	}
	if bobCfg.Enabled || bobCfg.Zalo.Enabled || bobCfg.Zalo.TokenSaved || bobCfg.Zalo.EndpointURL != "" {
		t.Fatalf("bob saw alice's config: %+v", bobCfg)
	}

	// Bob saves his own Telegram secret (disabled) using the same plaintext secret; ciphertexts must differ via per-user session.key.
	code, body = do(t, s, "bob", secret, http.MethodPut, "/api/notifications", bobTok,
		fmt.Sprintf(`{"telegram":{"enabled":false,"chat_id":"222","bot_token":%q}}`, sharedSecret))
	if code != http.StatusOK {
		t.Fatalf("bob telegram PUT = %d %s", code, body)
	}

	aliceTenant, _ := s.user("alice")
	bobTenant, _ := s.user("bob")
	aliceBlob, _, _ := aliceTenant.st.Setting(context.Background(), "notify_zalo_token")
	bobBlob, _, _ := bobTenant.st.Setting(context.Background(), "notify_telegram_token")
	if aliceBlob == "" || bobBlob == "" || aliceBlob == bobBlob {
		t.Fatalf("expected distinct non-empty sealed blobs per user, got alice=%q bob=%q", aliceBlob, bobBlob)
	}

	// Owner test-send reaches loopback zalo-bot.
	code, body = do(t, s, "alice", secret, http.MethodPost, "/api/notifications/test", aliceTok, `{"channel":"zalo"}`)
	if code != http.StatusOK {
		t.Fatalf("alice test zalo = %d %s", code, body)
	}
	mu.Lock()
	if len(hits) != 1 {
		t.Fatalf("expected 1 loopback hit from alice, got %d", len(hits))
	}
	mu.Unlock()
}

func TestHostedNotificationsSchedulerPausedUserAndIsolation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TYPESAFE_API_KEY", "")

	dir := t.TempDir()
	usersFile := filepath.Join(t.TempDir(), "users.yml")
	writeUsers := func(aliceDisabled, bobDisabled bool) {
		content := fmt.Sprintf("users:\n  alice:\n    disabled: %v\n  bob:\n    disabled: %v\n", aliceDisabled, bobDisabled)
		if err := os.WriteFile(usersFile, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeUsers(true, false) // alice paused initially, bob active

	// Pre-create user dirs so startup opens them automatically.
	for _, u := range []string{"alice", "bob"} {
		if err := os.Mkdir(filepath.Join(dir, u), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	s, err := New(context.Background(), Options{
		Dir:        dir,
		UserHeader: "Remote-User",
		Secret:     secret,
		MaxUsers:   4,
		Owner:      "alice",
		UsersFile:  usersFile,
		Tick:       25 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	aliceTenant, err := s.user("alice")
	if err != nil {
		t.Fatal(err)
	}
	bobTenant, err := s.user("bob")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	yesterday := now.AddDate(0, 0, -1)
	dueExpire := "expire:" + now.AddDate(0, 0, 2).Format("2006-01-02")

	aliceJobID, err := aliceTenant.st.Add(context.Background(), jobs.Job{Title: "Alice Closing", Company: "ACo", Status: jobs.StageSaved, ExpiresAt: dueExpire}, yesterday)
	if err != nil {
		t.Fatal(err)
	}
	bobJobID, err := bobTenant.st.Add(context.Background(), jobs.Job{Title: "Bob Closing", Company: "BCo", Status: jobs.StageSaved, ExpiresAt: dueExpire}, yesterday)
	if err != nil {
		t.Fatal(err)
	}

	var aliceMu sync.Mutex
	var aliceHits []string
	aliceHook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		aliceMu.Lock()
		aliceHits = append(aliceHits, string(raw))
		aliceMu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(aliceHook.Close)

	smtpHost, smtpPort, bobEmails, bobMu := startHostedPlainSMTP(t)

	aliceTok := tokenOf(t, s, "alice")
	bobTok := tokenOf(t, s, "bob")

	if code, body := do(t, s, "alice", secret, http.MethodPut, "/api/notifications", aliceTok,
		fmt.Sprintf(`{"enabled":true,"schedule_time":"00:00","webhook":{"enabled":true,"url":%q}}`, aliceHook.URL+"/a")); code != http.StatusOK {
		t.Fatalf("alice PUT = %d %s", code, body)
	}
	if code, body := do(t, s, "bob", secret, http.MethodPut, "/api/notifications", bobTok,
		fmt.Sprintf(`{"enabled":true,"schedule_time":"00:00","email":{"enabled":true,"host":%q,"port":%d,"tls_mode":"none","from":"a@b.com","to":"bob@b.com"}}`, smtpHost, smtpPort)); code != http.StatusOK {
		t.Fatalf("bob PUT = %d %s", code, body)
	}

	// Wait for bob's active scheduler to deliver while alice stays paused.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		bobMu.Lock()
		n := len(*bobEmails)
		bobMu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	bobMu.Lock()
	if len(*bobEmails) != 1 || !strings.Contains((*bobEmails)[0], "Bob Closing") || strings.Contains((*bobEmails)[0], "Alice Closing") {
		t.Fatalf("bob email mismatch: %+v", *bobEmails)
	}
	bobMu.Unlock()

	aliceMu.Lock()
	if len(aliceHits) != 0 {
		t.Fatalf("paused alice received %d alert(s)", len(aliceHits))
	}
	aliceMu.Unlock()

	// Verify bob's closing reminder is recorded (may commit shortly after SMTP DATA) and does not leak into alice's DB.
	remDeadline := time.Now().Add(5 * time.Second)
	for {
		aliceRem, aliceErr := aliceTenant.st.SentClosingReminderIDs(context.Background())
		if aliceErr == nil && len(aliceRem) != 0 {
			t.Fatalf("paused alice received closing reminder leak: alice=%+v", aliceRem)
		}
		bobRem, bobErr := bobTenant.st.SentClosingReminderIDs(context.Background())
		if aliceErr == nil && bobErr == nil && bobRem[bobJobID] {
			break
		}
		if time.Now().After(remDeadline) {
			t.Fatalf("isolated reminder mismatch: alice=%+v (err=%v) bob=%+v (err=%v)", aliceRem, aliceErr, bobRem, bobErr)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Unpause alice -> her scheduler catches up on the next tick.
	time.Sleep(10 * time.Millisecond)
	writeUsers(false, false)
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		aliceMu.Lock()
		n := len(aliceHits)
		aliceMu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	aliceMu.Lock()
	if len(aliceHits) != 1 || !strings.Contains(aliceHits[0], "Alice Closing") || strings.Contains(aliceHits[0], "Bob Closing") {
		t.Fatalf("alice catch-up mismatch: %+v", aliceHits)
	}
	aliceMu.Unlock()

	aliceRemDeadline := time.Now().Add(5 * time.Second)
	for {
		aliceRem, err := aliceTenant.st.SentClosingReminderIDs(context.Background())
		if err == nil && aliceRem[aliceJobID] {
			break
		}
		if time.Now().After(aliceRemDeadline) {
			t.Fatalf("alice reminder not recorded for job %d: %+v (err=%v)", aliceJobID, aliceRem, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
