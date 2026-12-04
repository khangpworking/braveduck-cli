package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendWebhookPayloadAndHMAC(t *testing.T) {
	secret := "whsec_secret_value"
	var gotSecret, gotSig, gotCT string
	var gotBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSecret = r.Header.Get("X-Webhook-Secret")
		gotSig = r.Header.Get("X-Webhook-Signature")
		gotCT = r.Header.Get("Content-Type")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	msg := Message{
		Title:        "2 job found today",
		Body:         "2 job found today\n1 job is nearly closed, please send cv",
		Event:        "daily_alert",
		Date:         "2026-11-05",
		FoundToday:   2,
		ClosingCount: 1,
		Jobs: []JobSummary{
			{ID: 42, Title: "Go Backend", Company: "Acme", DaysLeft: 3, Score: "A"},
		},
	}

	err := SendWebhook(context.Background(), WebhookConfig{
		Enabled: true,
		URL:     srv.URL,
		Secret:  secret,
	}, msg, SendOptions{AllowLoopback: true})
	if err != nil {
		t.Fatalf("SendWebhook: %v", err)
	}
	if !strings.HasPrefix(gotCT, "application/json") {
		t.Fatalf("Content-Type = %q", gotCT)
	}
	if gotSecret != secret {
		t.Fatalf("X-Webhook-Secret = %q, want %q", gotSecret, secret)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(gotBody)
	wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if gotSig != wantSig {
		t.Fatalf("X-Webhook-Signature = %q, want %q", gotSig, wantSig)
	}

	var decoded map[string]any
	if err := json.Unmarshal(gotBody, &decoded); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	for _, k := range []string{"event", "date", "summary", "found_today", "closing_count", "jobs", "message"} {
		if _, ok := decoded[k]; !ok {
			t.Fatalf("missing key %q in payload: %s", k, string(gotBody))
		}
	}
}

func TestSendWebhookEmptyJobsIsArrayAnd404RedactsSecret(t *testing.T) {
	secret := "whsec_leak_check"
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("missing hook with secret " + secret))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Without secret and nil Jobs -> "jobs":[]
	if err := SendWebhook(context.Background(), WebhookConfig{
		Enabled: true,
		URL:     srv.URL + "/ok",
	}, Message{Title: "1 job found today", Body: "1 job found today"}, SendOptions{AllowLoopback: true}); err != nil {
		t.Fatalf("SendWebhook ok: %v", err)
	}
	if !strings.Contains(string(gotBody), `"jobs":[]`) {
		t.Fatalf("expected non-nil empty jobs array in %s", string(gotBody))
	}

	// 404 must redact secret
	err := SendWebhook(context.Background(), WebhookConfig{
		Enabled: true,
		URL:     srv.URL + "/fail",
		Secret:  secret,
	}, Message{Title: "Alert", Body: "Body"}, SendOptions{AllowLoopback: true})
	if err == nil {
		t.Fatal("expected error on 404")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("error leaked webhook secret: %v", err)
	}
}

func TestValidateWebhookRejectsControlChars(t *testing.T) {
	ctx := context.Background()
	for _, bad := range []string{"a\x00b", "a\x07b", "a\x1bb", "a\x7fb", "a\rb", "a\nb", "a\tb"} {
		err := ValidateWebhook(ctx, WebhookConfig{
			Enabled: true,
			URL:     "http://127.0.0.1:8080/hook",
			Secret:  bad,
		}, true)
		if err == nil {
			t.Fatalf("ValidateWebhook accepted control char secret %q", bad)
		}
	}
}
