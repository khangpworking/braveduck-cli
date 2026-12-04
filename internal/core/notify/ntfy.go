package notify

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// NtfyConfig holds settings for delivering alerts to an ntfy topic.
type NtfyConfig struct {
	Enabled  bool   `json:"enabled"`
	URL      string `json:"url"`
	Topic    string `json:"topic"`
	Token    string `json:"token,omitempty"`
	Username string `json:"username,omitempty"`
	Priority string `json:"priority,omitempty"`
}

func validNtfyPriority(p string) bool {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "", "min", "low", "default", "high", "max", "1", "2", "3", "4", "5":
		return true
	default:
		return false
	}
}

// ValidateNtfy validates ntfy configuration fields and destination URL.
func ValidateNtfy(ctx context.Context, cfg NtfyConfig, allowLoopback bool) error {
	if hasControlOrCRLF(cfg.Token) {
		return errors.New("ntfy token contains invalid control characters")
	}
	if cfg.Username == "" && hasAnyWhitespace(cfg.Token) {
		return errors.New("ntfy bearer token cannot contain whitespace")
	}
	if hasControlOrCRLF(cfg.Username) || strings.Contains(cfg.Username, ":") {
		return errors.New("ntfy username contains invalid characters")
	}
	topic := strings.TrimSpace(cfg.Topic)
	if topic == "" || topic != cfg.Topic || hasAnyWhitespace(topic) ||
		topic == "." || strings.ContainsAny(topic, "/?#\\") || strings.Contains(topic, "..") {
		return errors.New("ntfy topic must be a single non-empty path segment")
	}
	if !validNtfyPriority(cfg.Priority) {
		return fmt.Errorf("invalid ntfy priority %q", cfg.Priority)
	}
	return ValidatePublicOrLocalURL(ctx, cfg.URL, allowLoopback)
}

func ntfySecrets(cfg NtfyConfig) []string {
	if cfg.Token == "" {
		return nil
	}
	secrets := []string{cfg.Token}
	if cfg.Username != "" {
		secrets = append(secrets, base64.StdEncoding.EncodeToString([]byte(cfg.Username+":"+cfg.Token)))
	}
	return secrets
}

// SendNtfy delivers msg to the configured ntfy server and topic.
func SendNtfy(ctx context.Context, cfg NtfyConfig, msg Message, opts SendOptions) error {
	secrets := ntfySecrets(cfg)
	if err := ValidateNtfy(ctx, cfg, opts.AllowLoopback); err != nil {
		return redactError(err, secrets...)
	}
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return redactError(err, secrets...)
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/" + url.PathEscape(cfg.Topic)
	u.RawPath = ""

	bodyText := strings.TrimSpace(msg.Body)
	if bodyText == "" {
		bodyText = strings.TrimSpace(msg.Title)
	}
	if bodyText == "" {
		return errors.New("ntfy: message text is empty")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(bodyText))
	if err != nil {
		return redactError(err, secrets...)
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	if title := sanitizeHeaderValue(msg.Title); title != "" {
		req.Header.Set("Title", title)
	}
	if prio := strings.ToLower(strings.TrimSpace(cfg.Priority)); prio != "" {
		req.Header.Set("Priority", prio)
	}
	if cfg.Username != "" && cfg.Token != "" {
		req.SetBasicAuth(cfg.Username, cfg.Token)
	} else if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}

	resp, err := newHTTPClient(opts).Do(req)
	if err != nil {
		return redactError(err, secrets...)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		snippet := readErrorSnippet(resp.Body, secrets...)
		if snippet != "" {
			return fmt.Errorf("ntfy: HTTP %d: %s", resp.StatusCode, snippet)
		}
		return fmt.Errorf("ntfy: HTTP %d", resp.StatusCode)
	}
	return nil
}
