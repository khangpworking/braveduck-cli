// Package notify implements pure-Go outbound notification senders (ntfy,
// email, custom webhook, Zalo, Telegram) with dual-mode SSRF protection and
// credential redaction.
package notify

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	defaultHTTPTimeout   = 15 * time.Second
	maxErrorBodyBytes    = 4096
	maxJSONResponseBytes = 1 << 20
	maxErrorSnippet      = 240
	redacted             = "[redacted]"
)

// JobSummary carries compact closing-job details included in alert payloads.
type JobSummary struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	Company   string `json:"company,omitempty"`
	URL       string `json:"url,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
	DaysLeft  int    `json:"days_left"`
	Score     string `json:"score,omitempty"`
}

// Message is the channel-agnostic alert payload delivered by outbound senders.
type Message struct {
	Title        string       `json:"title"`
	Body         string       `json:"body"`
	Event        string       `json:"event,omitempty"`
	Date         string       `json:"date,omitempty"`
	FoundToday   int          `json:"found_today"`
	ClosingCount int          `json:"closing_count"`
	Jobs         []JobSummary `json:"jobs,omitempty"`
}

// ChannelResult records the delivery outcome for one enabled channel.
type ChannelResult struct {
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}

// AllConfig groups all five channel configurations for batch dispatch.
type AllConfig struct {
	Ntfy     NtfyConfig
	Email    EmailConfig
	Webhook  WebhookConfig
	Zalo     ZaloConfig
	Telegram TelegramConfig
}

// SendOptions configures SSRF mode and optional test hooks for delivery.
type SendOptions struct {
	// AllowLoopback permits 127.0.0.1 / ::1 / localhost targets (for local
	// single-user boards and hosted --owner mode) while keeping private LAN,
	// CGNAT, and link-local/metadata ranges blocked.
	AllowLoopback bool
	// HTTPClient overrides the default SSRF-guarded client in tests.
	// CheckRedirect SSRF validation is still enforced on a shallow copy.
	HTTPClient *http.Client
	// DialContext overrides TCP dialing for SMTP tests.
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	// TLSRootCAs overrides trusted roots for SMTP STARTTLS/TLS tests.
	TLSRootCAs *x509.CertPool
}

// SendAll dispatches msg to every enabled channel in cfg concurrently and
// returns one ChannelResult per enabled channel in deterministic order.
func SendAll(ctx context.Context, cfg AllConfig, msg Message, opts SendOptions) []ChannelResult {
	type task struct {
		name string
		send func() error
	}
	var tasks []task
	if cfg.Ntfy.Enabled {
		tasks = append(tasks, task{name: "ntfy", send: func() error { return SendNtfy(ctx, cfg.Ntfy, msg, opts) }})
	}
	if cfg.Email.Enabled {
		tasks = append(tasks, task{name: "email", send: func() error { return SendEmail(ctx, cfg.Email, msg, opts) }})
	}
	if cfg.Webhook.Enabled {
		tasks = append(tasks, task{name: "webhook", send: func() error { return SendWebhook(ctx, cfg.Webhook, msg, opts) }})
	}
	if cfg.Zalo.Enabled {
		tasks = append(tasks, task{name: "zalo", send: func() error { return SendZalo(ctx, cfg.Zalo, msg, opts) }})
	}
	if cfg.Telegram.Enabled {
		tasks = append(tasks, task{name: "telegram", send: func() error { return SendTelegram(ctx, cfg.Telegram, msg, opts) }})
	}
	if len(tasks) == 0 {
		return nil
	}

	results := make([]ChannelResult, len(tasks))
	var wg sync.WaitGroup
	for i, t := range tasks {
		wg.Add(1)
		go func(idx int, tk task) {
			defer wg.Done()
			if err := tk.send(); err != nil {
				results[idx] = ChannelResult{Channel: tk.name, OK: false, Error: err.Error()}
				return
			}
			results[idx] = ChannelResult{Channel: tk.name, OK: true}
		}(i, t)
	}
	wg.Wait()
	return results
}

var reAuthToken = regexp.MustCompile(`(?i)\b(bearer|basic)\s+\S+`)

var jsURIEscaper = strings.NewReplacer(
	"+", "%20",
	"%21", "!",
	"%27", "'",
	"%28", "(",
	"%29", ")",
	"%2A", "*",
)

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func lowerPercentEscapes(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	b := []byte(s)
	for i := 0; i+2 < len(b); i++ {
		if b[i] == '%' && isHexDigit(b[i+1]) && isHexDigit(b[i+2]) {
			if b[i+1] >= 'A' && b[i+1] <= 'F' {
				b[i+1] += 'a' - 'A'
			}
			if b[i+2] >= 'A' && b[i+2] <= 'F' {
				b[i+2] += 'a' - 'A'
			}
			i += 2
		}
	}
	return string(b)
}

func redactText(s string, secrets ...string) string {
	if s == "" {
		return s
	}
	var patterns []string
	seen := map[string]bool{}
	for _, sec := range secrets {
		if sec == "" {
			continue
		}
		pathEsc := url.PathEscape(sec)
		queryEsc := url.QueryEscape(sec)
		jsEsc := jsURIEscaper.Replace(queryEsc)
		for _, v := range []string{
			sec,
			pathEsc,
			lowerPercentEscapes(pathEsc),
			strings.ToLower(pathEsc),
			queryEsc,
			lowerPercentEscapes(queryEsc),
			strings.ToLower(queryEsc),
			jsEsc,
			lowerPercentEscapes(jsEsc),
			strings.ToLower(jsEsc),
		} {
			if v != "" && !seen[v] {
				seen[v] = true
				patterns = append(patterns, v)
			}
		}
	}
	// Replace longest variants first so escaped tokens are not partially replaced.
	sort.Slice(patterns, func(i, j int) bool {
		return len(patterns[i]) > len(patterns[j])
	})
	for _, p := range patterns {
		s = strings.ReplaceAll(s, p, redacted)
	}
	s = reAuthToken.ReplaceAllString(s, "$1 "+redacted)
	return s
}

func redactError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		inner := redactError(ue.Err, secrets...)
		if inner == nil {
			inner = errors.New("request failed")
		}
		return &url.Error{
			Op:  ue.Op,
			URL: redactText(ue.URL, secrets...),
			Err: inner,
		}
	}
	if errors.Is(err, ErrDisallowedURL) {
		msg := redactText(err.Error(), secrets...)
		if msg == ErrDisallowedURL.Error() {
			return ErrDisallowedURL
		}
		return disallowedURLError{reason: msg}
	}
	return errors.New(redactText(err.Error(), secrets...))
}

func readErrorSnippet(r io.Reader, secrets ...string) string {
	if r == nil {
		return ""
	}
	raw, _ := io.ReadAll(io.LimitReader(r, maxErrorBodyBytes))
	s := strings.TrimSpace(string(raw))
	s = strings.Map(func(c rune) rune {
		if c == '\r' || c == '\n' || c == '\t' {
			return ' '
		}
		if unicode.IsControl(c) {
			return -1
		}
		return c
	}, s)
	s = redactText(s, secrets...)
	if len(s) > maxErrorSnippet {
		runes := []rune(s)
		if len(runes) > maxErrorSnippet {
			s = string(runes[:maxErrorSnippet]) + "..."
		}
	}
	return strings.TrimSpace(s)
}

func sanitizeHeaderValue(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\x00' || unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

func hasControlOrCRLF(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func hasAnyWhitespace(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func combinedText(msg Message) string {
	title := strings.TrimSpace(msg.Title)
	body := strings.TrimSpace(msg.Body)
	switch {
	case title == "":
		return body
	case body == "" || body == title:
		return title
	default:
		return title + "\n" + body
	}
}
