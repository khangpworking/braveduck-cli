package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf16"
)

const (
	// DefaultTelegramAPIBase is the production Telegram Bot API endpoint.
	DefaultTelegramAPIBase = "https://api.telegram.org"
	telegramMaxChars       = 4096
)

// TelegramConfig holds settings for delivering alerts via Telegram Bot API.
type TelegramConfig struct {
	Enabled  bool   `json:"enabled"`
	BotToken string `json:"bot_token,omitempty"`
	ChatID   string `json:"chat_id"`
	APIBase  string `json:"api_base,omitempty"`
}

func resolvedTelegramBase(apiBase string) string {
	b := strings.TrimSpace(apiBase)
	if b == "" {
		return DefaultTelegramAPIBase
	}
	return strings.TrimRight(b, "/")
}

// ValidateTelegram validates Telegram bot token, chat_id, and API base URL.
func ValidateTelegram(ctx context.Context, cfg TelegramConfig, allowLoopback bool) error {
	if strings.TrimSpace(cfg.BotToken) == "" || hasAnyWhitespace(cfg.BotToken) {
		return errors.New("telegram bot_token is required without whitespace")
	}
	if strings.TrimSpace(cfg.ChatID) == "" || hasAnyWhitespace(cfg.ChatID) {
		return errors.New("telegram chat_id is required without whitespace")
	}
	if hasControlOrCRLF(cfg.APIBase) || strings.TrimSpace(cfg.APIBase) != cfg.APIBase {
		return ErrDisallowedURL
	}
	return ValidatePublicOrLocalURL(ctx, resolvedTelegramBase(cfg.APIBase), allowLoopback)
}

// splitTelegramText splits text into chunks where each chunk stays within limit
// UTF-16 code units (and runes), preferring newline then space boundaries past limit/2.
func splitTelegramText(text string, limit int) []string {
	if text == "" || limit <= 0 {
		return nil
	}
	var chunks []string
	start := 0
	for start < len(text) {
		units := 0
		lastNL := -1
		lastNLUnits := 0
		lastSpace := -1
		lastSpaceUnits := 0
		cut := len(text)

		for i, r := range text[start:] {
			idx := start + i
			w := utf16.RuneLen(r)
			if w < 1 {
				w = 1
			}
			if units+w > limit {
				cut = idx
				break
			}
			units += w
			if r == '\n' {
				lastNL = idx
				lastNLUnits = units
			} else if r == ' ' {
				lastSpace = idx
				lastSpaceUnits = units
			}
		}

		if cut == len(text) {
			if chunk := text[start:]; chunk != "" {
				chunks = append(chunks, chunk)
			}
			break
		}

		nextStart := cut
		if lastNL > start && lastNLUnits > limit/2 {
			cut = lastNL
			nextStart = lastNL + 1
		} else if lastSpace > start && lastSpaceUnits > limit/2 {
			cut = lastSpace
			nextStart = lastSpace + 1
		}

		if cut == start {
			// Single rune exceeded limit; advance one rune to guarantee progress.
			for i := range text[start:] {
				if i > 0 {
					cut = start + i
					nextStart = cut
					break
				}
			}
			if cut == start {
				cut = len(text)
				nextStart = len(text)
			}
		}

		if chunk := text[start:cut]; chunk != "" {
			chunks = append(chunks, chunk)
		}
		start = nextStart
	}
	return chunks
}

// SendTelegram delivers msg to cfg.ChatID via Telegram's sendMessage endpoint,
// splitting long texts and redacting BotToken from all returned errors.
func SendTelegram(ctx context.Context, cfg TelegramConfig, msg Message, opts SendOptions) error {
	if err := ValidateTelegram(ctx, cfg, opts.AllowLoopback); err != nil {
		return redactError(err, cfg.BotToken)
	}
	text := combinedText(msg)
	if text == "" {
		return errors.New("telegram: message text is empty")
	}

	chunks := splitTelegramText(text, telegramMaxChars)
	endpoint := resolvedTelegramBase(cfg.APIBase) + "/bot" + url.PathEscape(cfg.BotToken) + "/sendMessage"
	client := newHTTPClient(opts)

	for _, chunk := range chunks {
		body, err := json.Marshal(struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}{
			ChatID: cfg.ChatID,
			Text:   chunk,
		})
		if err != nil {
			return redactError(err, cfg.BotToken)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return redactError(err, cfg.BotToken)
		}
		req.Header.Set("Content-Type", "application/json; charset=utf-8")

		resp, err := client.Do(req)
		if err != nil {
			return redactError(err, cfg.BotToken)
		}

		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxJSONResponseBytes))
		resp.Body.Close()
		if readErr != nil {
			return redactError(readErr, cfg.BotToken)
		}

		var tgResp struct {
			OK          bool   `json:"ok"`
			ErrorCode   int    `json:"error_code"`
			Description string `json:"description"`
		}
		decErr := json.Unmarshal(raw, &tgResp)

		if resp.StatusCode < 200 || resp.StatusCode >= 300 || decErr != nil || !tgResp.OK {
			detail := redactText(strings.TrimSpace(tgResp.Description), cfg.BotToken)
			if detail == "" {
				detail = readErrorSnippet(bytes.NewReader(raw), cfg.BotToken)
			}
			if detail != "" {
				return fmt.Errorf("telegram: HTTP %d: %s", resp.StatusCode, detail)
			}
			return fmt.Errorf("telegram: HTTP %d", resp.StatusCode)
		}
	}
	return nil
}
