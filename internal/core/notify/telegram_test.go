package notify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestSendTelegramSplittingAndMultiByte(t *testing.T) {
	botToken := "123456:ABC-DEF_secret"
	var chunks []string
	var gotPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		var req struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}
		if err := json.Unmarshal(b, &req); err != nil {
			t.Fatalf("unmarshal request: %v", err)
		}
		if req.ChatID != "999888" {
			t.Fatalf("chat_id = %q, want 999888", req.ChatID)
		}
		chunks = append(chunks, req.Text)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	// Build a >4096 char text with lines and Vietnamese + emoji.
	line := "Công việc Golang Backend 🚀 - hạn nộp 3 ngày nữa\n"
	longBody := strings.Repeat(line, 120)

	err := SendTelegram(context.Background(), TelegramConfig{
		Enabled:  true,
		BotToken: botToken,
		ChatID:   "999888",
		APIBase:  srv.URL,
	}, Message{
		Title: "5 job found today",
		Body:  longBody,
	}, SendOptions{AllowLoopback: true})
	if err != nil {
		t.Fatalf("SendTelegram: %v", err)
	}
	if gotPath != "/bot"+botToken+"/sendMessage" {
		t.Fatalf("path = %q", gotPath)
	}
	if len(chunks) < 2 {
		t.Fatalf("expected >=2 chunks for >4096 chars, got %d", len(chunks))
	}
	for i, c := range chunks {
		u16Len := len(utf16.Encode([]rune(c)))
		if u16Len == 0 || u16Len > telegramMaxChars {
			t.Fatalf("chunk %d UTF-16 len = %d, out of [1, %d]", i, u16Len, telegramMaxChars)
		}
	}
}

func TestSendTelegramRedactsTokenOnURLErrorAndAPIFailure(t *testing.T) {
	// Test both realistic and short synthetic tokens (which errreport.scrubURL skips).
	for _, token := range []string{"123456:ABC-DEF_secretToken", "123:abc"} {
		t.Run("network url.Error "+token, func(t *testing.T) {
			client := &http.Client{
				Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					return nil, errors.New("dial tcp: connection refused for " + req.URL.String())
				}),
			}
			err := SendTelegram(context.Background(), TelegramConfig{
				Enabled:  true,
				BotToken: token,
				ChatID:   "42",
				APIBase:  "http://127.0.0.1:8081",
			}, Message{Title: "Alert", Body: "Hello"}, SendOptions{
				AllowLoopback: true,
				HTTPClient:    client,
			})
			if err == nil {
				t.Fatal("expected error")
			}
			if strings.Contains(err.Error(), token) {
				t.Fatalf("err.Error() leaked token %q: %v", token, err)
			}
			if !strings.Contains(err.Error(), redacted) {
				t.Fatalf("expected %q in error: %v", redacted, err)
			}
			var ue *url.Error
			if !errors.As(err, &ue) {
				t.Fatalf("expected *url.Error, got %T", err)
			}
			if strings.Contains(ue.URL, token) || !strings.Contains(ue.URL, redacted) {
				t.Fatalf("ue.URL not redacted: %q", ue.URL)
			}
		})

		t.Run("api ok=false "+token, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: bot ` + token + ` failed"}`))
			}))
			err := SendTelegram(context.Background(), TelegramConfig{
				Enabled:  true,
				BotToken: token,
				ChatID:   "42",
				APIBase:  srv.URL,
			}, Message{Title: "Alert", Body: "Hello"}, SendOptions{AllowLoopback: true})
			srv.Close()
			if err == nil {
				t.Fatal("expected error on ok=false")
			}
			if strings.Contains(err.Error(), token) {
				t.Fatalf("API error leaked token %q: %v", token, err)
			}
		})
	}
}

func TestSendTelegramLarge200OKResponse(t *testing.T) {
	line := "Việc làm kỹ sư phần mềm tại TP.HCM — hạn nộp còn 3 ngày.\n"
	body := strings.Repeat(line, 56) // ~3,190 runes (<4096 UTF-16 units), >4096 UTF-8 bytes
	if u16Len := len(utf16.Encode([]rune(body))); u16Len >= telegramMaxChars {
		t.Fatalf("test setup error: UTF-16 len = %d >= %d", u16Len, telegramMaxChars)
	}
	if len(body) <= maxErrorBodyBytes {
		t.Fatalf("test setup error: byte len = %d <= %d", len(body), maxErrorBodyBytes)
	}

	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		b, _ := io.ReadAll(r.Body)
		var req struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}
		if err := json.Unmarshal(b, &req); err != nil {
			t.Fatalf("unmarshal request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		respPayload, err := json.Marshal(map[string]any{
			"ok": true,
			"result": map[string]any{
				"message_id": 123,
				"from":       map[string]any{"id": 1, "is_bot": true, "first_name": "Duck"},
				"chat":       map[string]any{"id": 42, "type": "private"},
				"date":       1700000000,
				"text":       req.Text,
			},
		})
		if err != nil {
			t.Fatalf("marshal response: %v", err)
		}
		if len(respPayload) <= maxErrorBodyBytes {
			t.Fatalf("expected >%d-byte 200 OK JSON response, got %d", maxErrorBodyBytes, len(respPayload))
		}
		_, _ = w.Write(respPayload)
	}))
	defer srv.Close()

	err := SendTelegram(context.Background(), TelegramConfig{
		Enabled:  true,
		BotToken: "123456:ABC-DEF1234",
		ChatID:   "42",
		APIBase:  srv.URL,
	}, Message{Body: body}, SendOptions{AllowLoopback: true})
	if err != nil {
		t.Fatalf("SendTelegram failed on valid >4KB 200 OK response: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 single-chunk sendMessage call, got %d", calls)
	}
}

func TestValidateTelegram(t *testing.T) {
	origLookup := lookupIP
	t.Cleanup(func() { lookupIP = origLookup })
	lookupIP = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		if strings.EqualFold(host, "api.telegram.org") {
			return []netip.Addr{netip.MustParseAddr("149.154.167.220")}, nil
		}
		return origLookup(ctx, network, host)
	}

	ctx := context.Background()
	if err := ValidateTelegram(ctx, TelegramConfig{Enabled: true, BotToken: "123:abc", ChatID: ""}, true); err == nil {
		t.Fatal("expected error for missing chat_id")
	}
	if err := ValidateTelegram(ctx, TelegramConfig{Enabled: true, BotToken: "bad token", ChatID: "123"}, true); err == nil {
		t.Fatal("expected error for whitespace in token")
	}
	if err := ValidateTelegram(ctx, TelegramConfig{Enabled: true, BotToken: "123:abc", ChatID: "42", APIBase: "http://127.0.0.1:9000"}, false); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("non-owner loopback api_base = %v, want ErrDisallowedURL", err)
	}
	if err := ValidateTelegram(ctx, TelegramConfig{Enabled: true, BotToken: "123:abc", ChatID: "42", APIBase: ""}, false); err != nil {
		t.Fatalf("empty api_base defaulting to DefaultTelegramAPIBase failed: %v", err)
	}
	if err := ValidateTelegram(ctx, TelegramConfig{Enabled: true, BotToken: "123:abc", ChatID: "42", APIBase: "http://127.0.0.1:8080/"}, true); err != nil {
		t.Fatalf("valid loopback api_base with trailing slash failed: %v", err)
	}
	for _, badBase := range []string{
		"\t",
		" ",
		"http://127.0.0.1:8080\t",
		"\n",
		"http://127.0.0.1:8080\n",
		"\r",
		"http://127.0.0.1:8080\r",
		"\u0085",
		"http://127.0.0.1:8080\u0085",
		" http://127.0.0.1:8080 ",
	} {
		for _, allow := range []bool{false, true} {
			err := ValidateTelegram(ctx, TelegramConfig{Enabled: true, BotToken: "123:abc", ChatID: "42", APIBase: badBase}, allow)
			if !errors.Is(err, ErrDisallowedURL) {
				t.Fatalf("ValidateTelegram(APIBase=%q, allowLoopback=%v) = %v, want ErrDisallowedURL", badBase, allow, err)
			}
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
