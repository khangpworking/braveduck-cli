package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSendZaloBridgeContractAndTruncation(t *testing.T) {
	token := "zalo_secret_bearer_token"
	var gotPath, gotAuth string
	var gotBodies [][]byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBodies = append(gotBodies, b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	// Standard delivery to /alerts/kuma
	err := SendZalo(context.Background(), ZaloConfig{
		Enabled:     true,
		EndpointURL: srv.URL + "/alerts/kuma",
		Token:       token,
	}, Message{
		Title: "3 job found today",
		Body:  "2 job is nearly closed, please send cv",
	}, SendOptions{AllowLoopback: true})
	if err != nil {
		t.Fatalf("SendZalo: %v", err)
	}
	if gotPath != "/alerts/kuma" {
		t.Fatalf("path = %q, want /alerts/kuma", gotPath)
	}
	if gotAuth != "Bearer "+token {
		t.Fatalf("Authorization = %q", gotAuth)
	}
	var payload map[string]string
	if err := json.Unmarshal(gotBodies[0], &payload); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if !strings.Contains(payload["msg"], "3 job found today") || !strings.Contains(payload["msg"], "2 job is nearly closed") {
		t.Fatalf("unexpected msg: %q", payload["msg"])
	}

	// Oversized multi-byte UTF-8 text is truncated cleanly <= 64 KiB valid JSON.
	huge := strings.Repeat("Việc làm hấp dẫn\n", 5000)
	err = SendZalo(context.Background(), ZaloConfig{
		Enabled:     true,
		EndpointURL: srv.URL + "/alerts/kuma",
		Token:       token,
	}, Message{Title: "Alert", Body: huge}, SendOptions{AllowLoopback: true})
	if err != nil {
		t.Fatalf("SendZalo oversized: %v", err)
	}
	last := gotBodies[len(gotBodies)-1]
	if len(last) > zaloMaxPayloadBytes {
		t.Fatalf("payload size = %d, exceeds %d", len(last), zaloMaxPayloadBytes)
	}
	var truncPayload zaloPayload
	if err := json.Unmarshal(last, &truncPayload); err != nil {
		t.Fatalf("truncated json invalid: %v", err)
	}
	if !utf8.ValidString(truncPayload.Msg) || !strings.HasSuffix(truncPayload.Msg, "...") {
		t.Fatalf("truncated msg invalid UTF-8 or missing ellipsis")
	}
}

func TestSendZaloErrorCodesAndTokenRedaction(t *testing.T) {
	token := "zalo_tok_98765"
	codes := []int{400, 401, 404, 413, 502, 503}

	for _, code := range codes {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"error":"Zalo error with token ` + token + `"}`))
		}))
		err := SendZalo(context.Background(), ZaloConfig{
			Enabled:     true,
			EndpointURL: srv.URL + "/alerts/kuma",
			Token:       token,
		}, Message{Title: "Alert", Body: "Hello"}, SendOptions{AllowLoopback: true})
		srv.Close()
		if err == nil {
			t.Fatalf("HTTP %d: expected error", code)
		}
		if strings.Contains(err.Error(), token) {
			t.Fatalf("HTTP %d leaked token: %v", code, err)
		}
	}

	if err := ValidateZalo(context.Background(), ZaloConfig{
		Enabled:     true,
		EndpointURL: "http://127.0.0.1:8790/alerts/kuma",
		Token:       "",
	}, true); err == nil {
		t.Fatal("expected error for missing zalo token")
	}
}
