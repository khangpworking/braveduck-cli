package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const zaloMaxPayloadBytes = 64 * 1024

// ZaloConfig holds settings for the zalo-bot HTTP alert bridge (POST /alerts/<route>).
type ZaloConfig struct {
	Enabled     bool   `json:"enabled"`
	EndpointURL string `json:"endpoint_url"`
	Token       string `json:"token,omitempty"`
}

type zaloPayload struct {
	Msg string `json:"msg"`
}

// ValidateZalo validates the zalo-bot endpoint URL and bearer token.
func ValidateZalo(ctx context.Context, cfg ZaloConfig, allowLoopback bool) error {
	if strings.TrimSpace(cfg.Token) == "" || hasAnyWhitespace(cfg.Token) {
		return errors.New("zalo bearer token is required without whitespace")
	}
	return ValidatePublicOrLocalURL(ctx, cfg.EndpointURL, allowLoopback)
}

func marshalZaloPayload(text string, maxBytes int) ([]byte, error) {
	b, err := json.Marshal(zaloPayload{Msg: text})
	if err != nil {
		return nil, err
	}
	if len(b) <= maxBytes {
		return b, nil
	}
	const ellipsis = "..."
	runes := []rune(text)
	lo, hi := 0, len(runes)
	var best []byte
	for lo <= hi {
		mid := lo + (hi-lo)/2
		candidate := string(runes[:mid])
		if mid < len(runes) {
			candidate += ellipsis
		}
		cb, err := json.Marshal(zaloPayload{Msg: candidate})
		if err != nil {
			return nil, err
		}
		if len(cb) <= maxBytes {
			best = cb
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if len(best) == 0 {
		return json.Marshal(zaloPayload{Msg: ellipsis})
	}
	return best, nil
}

// SendZalo delivers msg to the configured zalo-bot HTTP bridge endpoint.
func SendZalo(ctx context.Context, cfg ZaloConfig, msg Message, opts SendOptions) error {
	if err := ValidateZalo(ctx, cfg, opts.AllowLoopback); err != nil {
		return redactError(err, cfg.Token)
	}
	text := combinedText(msg)
	if text == "" {
		return errors.New("zalo: message text is empty")
	}
	body, err := marshalZaloPayload(text, zaloMaxPayloadBytes)
	if err != nil {
		return redactError(err, cfg.Token)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.EndpointURL, bytes.NewReader(body))
	if err != nil {
		return redactError(err, cfg.Token)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Authorization", "Bearer "+cfg.Token)

	resp, err := newHTTPClient(opts).Do(req)
	if err != nil {
		return redactError(err, cfg.Token)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxJSONResponseBytes))
	var apiResp struct {
		OK    *bool  `json:"ok"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &apiResp)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := redactText(strings.TrimSpace(apiResp.Error), cfg.Token)
		if detail == "" {
			detail = readErrorSnippet(bytes.NewReader(raw), cfg.Token)
		}
		if detail != "" {
			return fmt.Errorf("zalo: HTTP %d: %s", resp.StatusCode, detail)
		}
		return fmt.Errorf("zalo: HTTP %d", resp.StatusCode)
	}
	if apiResp.OK != nil && !*apiResp.OK {
		detail := redactText(strings.TrimSpace(apiResp.Error), cfg.Token)
		if detail == "" {
			detail = "bridge returned ok=false"
		}
		return fmt.Errorf("zalo: %s", detail)
	}
	return nil
}
