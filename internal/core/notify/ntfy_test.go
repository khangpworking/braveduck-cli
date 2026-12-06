package notify

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendNtfySuccessBearerAndBasic(t *testing.T) {
	t.Run("bearer auth and headers", func(t *testing.T) {
		var gotPath, gotTitle, gotPriority, gotAuth, gotBody string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotTitle = r.Header.Get("Title")
			gotPriority = r.Header.Get("Priority")
			gotAuth = r.Header.Get("Authorization")
			b, _ := io.ReadAll(r.Body)
			gotBody = string(b)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		err := SendNtfy(context.Background(), NtfyConfig{
			Enabled:  true,
			URL:      srv.URL + "/prefix/",
			Topic:    "braveduck-alerts",
			Token:    "tk_ntfy_12345",
			Priority: "High",
		}, Message{
			Title: "3 job found today\r\nInjected: bad",
			Body:  "3 job found today",
		}, SendOptions{AllowLoopback: true})
		if err != nil {
			t.Fatalf("SendNtfy: %v", err)
		}
		if gotPath != "/prefix/braveduck-alerts" {
			t.Fatalf("path = %q, want /prefix/braveduck-alerts", gotPath)
		}
		if strings.ContainsAny(gotTitle, "\r\n") {
			t.Fatalf("Title header kept CRLF: %q", gotTitle)
		}
		if gotPriority != "high" {
			t.Fatalf("Priority = %q, want high", gotPriority)
		}
		if gotAuth != "Bearer tk_ntfy_12345" {
			t.Fatalf("Authorization = %q", gotAuth)
		}
		if gotBody != "3 job found today" {
			t.Fatalf("body = %q", gotBody)
		}
	})

	t.Run("basic auth when username provided", func(t *testing.T) {
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		err := SendNtfy(context.Background(), NtfyConfig{
			Enabled:  true,
			URL:      srv.URL,
			Topic:    "jobs",
			Username: "alice",
			Token:    "pass_xyz",
		}, Message{Title: "Alert", Body: "Body"}, SendOptions{AllowLoopback: true})
		if err != nil {
			t.Fatalf("SendNtfy basic: %v", err)
		}
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:pass_xyz"))
		if gotAuth != want {
			t.Fatalf("Authorization = %q, want %q", gotAuth, want)
		}
	})
}

func TestSendNtfyErrorsRedactToken(t *testing.T) {
	token := "tk_super_secret_ntfy"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("upstream failed for token " + token))
	}))
	defer srv.Close()

	err := SendNtfy(context.Background(), NtfyConfig{
		Enabled: true,
		URL:     srv.URL,
		Topic:   "jobs",
		Token:   token,
	}, Message{Title: "Alert", Body: "Body"}, SendOptions{AllowLoopback: true})
	if err == nil {
		t.Fatal("expected error on HTTP 500")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("error leaked ntfy token: %v", err)
	}
}

func TestSendNtfyBasicAuthRedactsRawBase64(t *testing.T) {
	user := "alice"
	pass := "ntfy_super_secret_pw"
	rawB64 := base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("invalid auth=" + rawB64 + " pass=" + pass + " header=Basic " + rawB64))
	}))
	defer srv.Close()

	err := SendNtfy(context.Background(), NtfyConfig{
		Enabled:  true,
		URL:      srv.URL,
		Topic:    "jobs",
		Username: user,
		Token:    pass,
	}, Message{Title: "Alert", Body: "Body"}, SendOptions{AllowLoopback: true})
	if err == nil {
		t.Fatal("expected error on HTTP 401")
	}
	msg := err.Error()
	if strings.Contains(msg, rawB64) {
		t.Fatalf("error leaked Base64 Basic credential %q: %v", rawB64, err)
	}
	if strings.Contains(msg, pass) {
		t.Fatalf("error leaked Basic password: %v", err)
	}
	if !strings.Contains(msg, redacted) {
		t.Fatalf("expected %q marker in error: %v", redacted, err)
	}
}

func TestValidateNtfyRejectsInvalid(t *testing.T) {
	ctx := context.Background()
	cases := []NtfyConfig{
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: ""},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "bad/topic"},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "bad?q=1"},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "."},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: ".."},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "jobs", Priority: "urgent"},
		{Enabled: true, URL: "ftp://127.0.0.1:8080", Topic: "jobs"},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "jobs", Token: "bad\ntoken"},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "jobs", Token: "bad token"},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "jobs", Token: "bad\x07token"},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "jobs", Token: "bad\x1btoken"},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "jobs", Token: "bad\x7ftoken"},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "jobs", Username: "alice", Token: "bad\x1bpass"},
		{Enabled: true, URL: "http://127.0.0.1:8080", Topic: "jobs", Username: "al\x07ice", Token: "pass"},
	}
	for _, cfg := range cases {
		if err := ValidateNtfy(ctx, cfg, true); err == nil {
			t.Fatalf("ValidateNtfy(%+v) = nil, want error", cfg)
		}
	}
}
