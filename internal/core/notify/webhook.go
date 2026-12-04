package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// WebhookConfig holds settings for delivering JSON alerts to a custom webhook.
type WebhookConfig struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	Secret  string `json:"secret,omitempty"`
}

type webhookPayload struct {
	Event        string       `json:"event"`
	Date         string       `json:"date"`
	Summary      string       `json:"summary"`
	FoundToday   int          `json:"found_today"`
	ClosingCount int          `json:"closing_count"`
	Jobs         []JobSummary `json:"jobs"`
	Message      string       `json:"message"`
}

// ValidateWebhook validates webhook destination URL and secret characters.
func ValidateWebhook(ctx context.Context, cfg WebhookConfig, allowLoopback bool) error {
	if hasControlOrCRLF(cfg.Secret) {
		return errors.New("webhook secret contains invalid control characters")
	}
	return ValidatePublicOrLocalURL(ctx, cfg.URL, allowLoopback)
}

// SendWebhook posts a JSON alert payload to cfg.URL with optional secret headers.
func SendWebhook(ctx context.Context, cfg WebhookConfig, msg Message, opts SendOptions) error {
	if err := ValidateWebhook(ctx, cfg, opts.AllowLoopback); err != nil {
		return redactError(err, cfg.Secret)
	}
	jobs := msg.Jobs
	if jobs == nil {
		jobs = []JobSummary{}
	}
	event := strings.TrimSpace(msg.Event)
	if event == "" {
		event = "daily_alert"
	}
	date := strings.TrimSpace(msg.Date)
	if date == "" {
		date = time.Now().Format("2006-01-02")
	}
	summary := strings.TrimSpace(msg.Title)
	if summary == "" {
		summary = strings.TrimSpace(msg.Body)
	}
	bodyText := strings.TrimSpace(msg.Body)
	if bodyText == "" {
		bodyText = summary
	}

	raw, err := json.Marshal(webhookPayload{
		Event:        event,
		Date:         date,
		Summary:      summary,
		FoundToday:   msg.FoundToday,
		ClosingCount: msg.ClosingCount,
		Jobs:         jobs,
		Message:      bodyText,
	})
	if err != nil {
		return redactError(err, cfg.Secret)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(raw))
	if err != nil {
		return redactError(err, cfg.Secret)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if cfg.Secret != "" {
		mac := hmac.New(sha256.New, []byte(cfg.Secret))
		mac.Write(raw)
		req.Header.Set("X-Webhook-Secret", cfg.Secret)
		req.Header.Set("X-Webhook-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}

	resp, err := newHTTPClient(opts).Do(req)
	if err != nil {
		return redactError(err, cfg.Secret)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := readErrorSnippet(resp.Body, cfg.Secret)
		if snippet != "" {
			return fmt.Errorf("webhook: HTTP %d: %s", resp.StatusCode, snippet)
		}
		return fmt.Errorf("webhook: HTTP %d", resp.StatusCode)
	}
	return nil
}
