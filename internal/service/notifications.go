package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/khangpworking/braveduck-cli/internal/core/notify"
)

const (
	defaultNotifyScheduleTime = "09:00"

	notifyConfigKey        = "notify_config"
	notifyLastDailyDateKey = "notify_last_daily_date"

	notifyNtfyTokenKey     = "notify_ntfy_token"
	notifySMTPPassKey      = "notify_smtp_pass"
	notifyWebhookSecretKey = "notify_webhook_secret"
	notifyZaloTokenKey     = "notify_zalo_token"
	notifyTelegramTokenKey = "notify_telegram_token"

	notifyNtfyTokenAAD     = "notify:ntfy:token"
	notifySMTPPassAAD      = "notify:smtp:pass"
	notifyWebhookSecretAAD = "notify:webhook:secret"
	notifyZaloTokenAAD     = "notify:zalo:token"
	notifyTelegramTokenAAD = "notify:telegram:token"
)

// NotificationSettings is the read-only notification configuration returned to
// clients. Channel secrets are never returned; only *_saved booleans are.
type NotificationSettings struct {
	Enabled       bool         `json:"enabled"`
	ScheduleTime  string       `json:"schedule_time"`
	ClosingOnlyAB bool         `json:"closing_only_ab"`
	Ntfy          NtfyRead     `json:"ntfy"`
	Email         EmailRead    `json:"email"`
	Webhook       WebhookRead  `json:"webhook"`
	Zalo          ZaloRead     `json:"zalo"`
	Telegram      TelegramRead `json:"telegram"`
}

// NtfyRead describes the saved ntfy configuration without exposing its token.
type NtfyRead struct {
	Enabled    bool   `json:"enabled"`
	URL        string `json:"url"`
	Topic      string `json:"topic"`
	Priority   string `json:"priority"`
	TokenSaved bool   `json:"token_saved"`
}

// EmailRead describes the saved SMTP configuration without exposing its password.
type EmailRead struct {
	Enabled       bool   `json:"enabled"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	TLSMode       string `json:"tls_mode"`
	Username      string `json:"username"`
	From          string `json:"from"`
	To            string `json:"to"`
	PasswordSaved bool   `json:"password_saved"`
}

// WebhookRead describes the saved custom webhook configuration without exposing its secret.
type WebhookRead struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"url"`
	SecretSaved bool   `json:"secret_saved"`
}

// ZaloRead describes the saved zalo-bot bridge configuration without exposing its token.
type ZaloRead struct {
	Enabled     bool   `json:"enabled"`
	EndpointURL string `json:"endpoint_url"`
	TokenSaved  bool   `json:"token_saved"`
}

// TelegramRead describes the saved Telegram bot configuration without exposing its bot token.
type TelegramRead struct {
	Enabled       bool   `json:"enabled"`
	ChatID        string `json:"chat_id"`
	APIBase       string `json:"api_base"`
	BotTokenSaved bool   `json:"bot_token_saved"`
}

// NotificationUpdate partially updates notification settings and sealed secrets.
// Nil fields are preserved; empty secret strings clear the stored secret.
type NotificationUpdate struct {
	Enabled       *bool           `json:"enabled,omitempty"`
	ScheduleTime  *string         `json:"schedule_time,omitempty"`
	ClosingOnlyAB *bool           `json:"closing_only_ab,omitempty"`
	Ntfy          *NtfyUpdate     `json:"ntfy,omitempty"`
	Email         *EmailUpdate    `json:"email,omitempty"`
	Webhook       *WebhookUpdate  `json:"webhook,omitempty"`
	Zalo          *ZaloUpdate     `json:"zalo,omitempty"`
	Telegram      *TelegramUpdate `json:"telegram,omitempty"`
}

// NtfyUpdate updates ntfy settings; Token is write-only.
type NtfyUpdate struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	URL      *string `json:"url,omitempty"`
	Topic    *string `json:"topic,omitempty"`
	Priority *string `json:"priority,omitempty"`
	Token    *string `json:"token,omitempty"`
}

// EmailUpdate updates SMTP email settings; Password is write-only.
type EmailUpdate struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	Host     *string `json:"host,omitempty"`
	Port     *int    `json:"port,omitempty"`
	TLSMode  *string `json:"tls_mode,omitempty"`
	Username *string `json:"username,omitempty"`
	Password *string `json:"password,omitempty"`
	From     *string `json:"from,omitempty"`
	To       *string `json:"to,omitempty"`
}

// WebhookUpdate updates custom webhook settings; Secret is write-only.
type WebhookUpdate struct {
	Enabled *bool   `json:"enabled,omitempty"`
	URL     *string `json:"url,omitempty"`
	Secret  *string `json:"secret,omitempty"`
}

// ZaloUpdate updates zalo-bot alert bridge settings; Token is write-only.
type ZaloUpdate struct {
	Enabled     *bool   `json:"enabled,omitempty"`
	EndpointURL *string `json:"endpoint_url,omitempty"`
	Token       *string `json:"token,omitempty"`
}

// TelegramUpdate updates Telegram Bot API settings; BotToken is write-only.
type TelegramUpdate struct {
	Enabled  *bool   `json:"enabled,omitempty"`
	ChatID   *string `json:"chat_id,omitempty"`
	APIBase  *string `json:"api_base,omitempty"`
	BotToken *string `json:"bot_token,omitempty"`
}

// NotificationTestRequest names a single channel to test-send.
type NotificationTestRequest struct {
	Channel string `json:"channel"`
}

type storedNotifyConfig struct {
	Enabled       bool              `json:"enabled"`
	ScheduleTime  string            `json:"schedule_time"`
	ClosingOnlyAB bool              `json:"closing_only_ab"`
	Ntfy          storedNtfyConfig  `json:"ntfy"`
	Email         storedEmailConfig `json:"email"`
	Webhook       storedWebhookCfg  `json:"webhook"`
	Zalo          storedZaloConfig  `json:"zalo"`
	Telegram      storedTelegramCfg `json:"telegram"`
}

type storedNtfyConfig struct {
	Enabled  bool   `json:"enabled"`
	URL      string `json:"url"`
	Topic    string `json:"topic"`
	Priority string `json:"priority"`
}

type storedEmailConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLSMode  string `json:"tls_mode"`
	Username string `json:"username"`
	From     string `json:"from"`
	To       string `json:"to"`
}

type storedWebhookCfg struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

type storedZaloConfig struct {
	Enabled     bool   `json:"enabled"`
	EndpointURL string `json:"endpoint_url"`
}

type storedTelegramCfg struct {
	Enabled bool   `json:"enabled"`
	ChatID  string `json:"chat_id"`
	APIBase string `json:"api_base"`
}

func defaultStoredNotifyConfig() storedNotifyConfig {
	return storedNotifyConfig{
		ScheduleTime: defaultNotifyScheduleTime,
		Ntfy:         storedNtfyConfig{Priority: "default"},
		Email:        storedEmailConfig{Port: 587, TLSMode: "starttls"},
		Telegram:     storedTelegramCfg{APIBase: notify.DefaultTelegramAPIBase},
	}
}

func (s *Service) httpAllowLoopback() bool {
	return s.OnOwnComputer()
}

// NotificationSettings returns the current notification configuration with
// write-only secret booleans and no plaintext credentials.
func (s *Service) NotificationSettings(ctx context.Context) (NotificationSettings, error) {
	s.notifyCfgMu.Lock()
	defer s.notifyCfgMu.Unlock()
	return s.readNotificationSettingsLocked(ctx)
}

func (s *Service) readNotificationSettingsLocked(ctx context.Context) (NotificationSettings, error) {
	cfg, err := s.loadNotifyConfigLocked(ctx)
	if err != nil {
		return NotificationSettings{}, err
	}
	ntfySaved, err := s.hasSavedSetting(ctx, notifyNtfyTokenKey)
	if err != nil {
		return NotificationSettings{}, err
	}
	smtpSaved, err := s.hasSavedSetting(ctx, notifySMTPPassKey)
	if err != nil {
		return NotificationSettings{}, err
	}
	hookSaved, err := s.hasSavedSetting(ctx, notifyWebhookSecretKey)
	if err != nil {
		return NotificationSettings{}, err
	}
	zaloSaved, err := s.hasSavedSetting(ctx, notifyZaloTokenKey)
	if err != nil {
		return NotificationSettings{}, err
	}
	tgSaved, err := s.hasSavedSetting(ctx, notifyTelegramTokenKey)
	if err != nil {
		return NotificationSettings{}, err
	}
	return NotificationSettings{
		Enabled:       cfg.Enabled,
		ScheduleTime:  cfg.ScheduleTime,
		ClosingOnlyAB: cfg.ClosingOnlyAB,
		Ntfy: NtfyRead{
			Enabled:    cfg.Ntfy.Enabled,
			URL:        cfg.Ntfy.URL,
			Topic:      cfg.Ntfy.Topic,
			Priority:   cfg.Ntfy.Priority,
			TokenSaved: ntfySaved,
		},
		Email: EmailRead{
			Enabled:       cfg.Email.Enabled,
			Host:          cfg.Email.Host,
			Port:          cfg.Email.Port,
			TLSMode:       cfg.Email.TLSMode,
			Username:      cfg.Email.Username,
			From:          cfg.Email.From,
			To:            cfg.Email.To,
			PasswordSaved: smtpSaved,
		},
		Webhook: WebhookRead{
			Enabled:     cfg.Webhook.Enabled,
			URL:         cfg.Webhook.URL,
			SecretSaved: hookSaved,
		},
		Zalo: ZaloRead{
			Enabled:     cfg.Zalo.Enabled,
			EndpointURL: cfg.Zalo.EndpointURL,
			TokenSaved:  zaloSaved,
		},
		Telegram: TelegramRead{
			Enabled:       cfg.Telegram.Enabled,
			ChatID:        cfg.Telegram.ChatID,
			APIBase:       cfg.Telegram.APIBase,
			BotTokenSaved: tgSaved,
		},
	}, nil
}

// UpdateNotificationSettings validates all fields and SSRF rules atomically
// before persisting non-secret config and AES-256-GCM sealed channel secrets.
func (s *Service) UpdateNotificationSettings(ctx context.Context, in NotificationUpdate) (NotificationSettings, error) {
	s.notifyCfgMu.Lock()
	defer s.notifyCfgMu.Unlock()

	if err := validateSecretPtrs(in); err != nil {
		return NotificationSettings{}, err
	}
	if in.ScheduleTime != nil {
		if err := validateScheduleTime(*in.ScheduleTime); err != nil {
			return NotificationSettings{}, err
		}
	}

	cur, err := s.loadNotifyConfigLocked(ctx)
	if err != nil {
		return NotificationSettings{}, err
	}
	next := applyNotifyPatch(cur, in)

	var (
		ntfyPtr *string
		smtpPtr *string
		hookPtr *string
		zaloPtr *string
		tgPtr   *string
	)
	if in.Ntfy != nil {
		ntfyPtr = in.Ntfy.Token
	}
	if in.Email != nil {
		smtpPtr = in.Email.Password
	}
	if in.Webhook != nil {
		hookPtr = in.Webhook.Secret
	}
	if in.Zalo != nil {
		zaloPtr = in.Zalo.Token
	}
	if in.Telegram != nil {
		tgPtr = in.Telegram.BotToken
	}

	ntfyTok, _, err := s.resolveCandidateSecret(ctx, notifyNtfyTokenKey, notifyNtfyTokenAAD, ntfyPtr, next.Ntfy.Enabled)
	if err != nil {
		return NotificationSettings{}, err
	}
	smtpPass, _, err := s.resolveCandidateSecret(ctx, notifySMTPPassKey, notifySMTPPassAAD, smtpPtr, next.Email.Enabled)
	if err != nil {
		return NotificationSettings{}, err
	}
	hookSec, _, err := s.resolveCandidateSecret(ctx, notifyWebhookSecretKey, notifyWebhookSecretAAD, hookPtr, next.Webhook.Enabled)
	if err != nil {
		return NotificationSettings{}, err
	}
	zaloTok, hadZaloSaved, err := s.resolveCandidateSecret(ctx, notifyZaloTokenKey, notifyZaloTokenAAD, zaloPtr, next.Zalo.Enabled)
	if err != nil {
		return NotificationSettings{}, err
	}
	tgTok, hadTgSaved, err := s.resolveCandidateSecret(ctx, notifyTelegramTokenKey, notifyTelegramTokenAAD, tgPtr, next.Telegram.Enabled)
	if err != nil {
		return NotificationSettings{}, err
	}

	httpAllowLoopback := s.httpAllowLoopback()
	// R-NTF07 scopes loopback blocking to outbound HTTP channels; SMTP allows
	// loopback while private LAN, CGNAT, and metadata ranges remain blocked.
	const emailAllowLoopback = true

	if next.Ntfy.Enabled {
		cfg := notify.NtfyConfig{
			Enabled:  true,
			URL:      next.Ntfy.URL,
			Topic:    next.Ntfy.Topic,
			Token:    ntfyTok,
			Priority: next.Ntfy.Priority,
		}
		if err := notify.ValidateNtfy(ctx, cfg, httpAllowLoopback); err != nil {
			return NotificationSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	} else if next.Ntfy.URL != "" {
		if err := notify.ValidatePublicOrLocalURL(ctx, next.Ntfy.URL, httpAllowLoopback); err != nil {
			return NotificationSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}

	if next.Email.Enabled {
		cfg := notify.EmailConfig{
			Enabled:  true,
			Host:     next.Email.Host,
			Port:     next.Email.Port,
			Username: next.Email.Username,
			Password: smtpPass,
			From:     next.Email.From,
			To:       next.Email.To,
			TLSMode:  next.Email.TLSMode,
		}
		if err := notify.ValidateEmail(ctx, cfg, emailAllowLoopback); err != nil {
			return NotificationSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	} else if next.Email.Host != "" {
		if err := notify.ValidateSMTPTarget(ctx, next.Email.Host, next.Email.Port, emailAllowLoopback); err != nil {
			return NotificationSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}

	if next.Webhook.Enabled {
		cfg := notify.WebhookConfig{
			Enabled: true,
			URL:     next.Webhook.URL,
			Secret:  hookSec,
		}
		if err := notify.ValidateWebhook(ctx, cfg, httpAllowLoopback); err != nil {
			return NotificationSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	} else if next.Webhook.URL != "" {
		if err := notify.ValidatePublicOrLocalURL(ctx, next.Webhook.URL, httpAllowLoopback); err != nil {
			return NotificationSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}

	clearingZalo := hadZaloSaved && zaloPtr != nil && *zaloPtr == ""
	if clearingZalo {
		next.Zalo.Enabled = false
	}
	if next.Zalo.Enabled {
		cfg := notify.ZaloConfig{
			Enabled:     true,
			EndpointURL: next.Zalo.EndpointURL,
			Token:       zaloTok,
		}
		if err := notify.ValidateZalo(ctx, cfg, httpAllowLoopback); err != nil {
			return NotificationSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	} else if next.Zalo.EndpointURL != "" {
		if err := notify.ValidatePublicOrLocalURL(ctx, next.Zalo.EndpointURL, httpAllowLoopback); err != nil {
			return NotificationSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}

	clearingTg := hadTgSaved && tgPtr != nil && *tgPtr == ""
	if clearingTg {
		next.Telegram.Enabled = false
	}
	if next.Telegram.Enabled {
		cfg := notify.TelegramConfig{
			Enabled:  true,
			BotToken: tgTok,
			ChatID:   next.Telegram.ChatID,
			APIBase:  next.Telegram.APIBase,
		}
		if err := notify.ValidateTelegram(ctx, cfg, httpAllowLoopback); err != nil {
			return NotificationSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	} else if in.Telegram != nil && in.Telegram.APIBase != nil && *in.Telegram.APIBase != "" {
		if err := validateTelegramAPIBase(ctx, next.Telegram.APIBase, httpAllowLoopback); err != nil {
			return NotificationSettings{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}

	// All validations passed: persist secrets and config.
	if ntfyPtr != nil {
		if err := s.saveSealed(ctx, notifyNtfyTokenKey, notifyNtfyTokenAAD, *ntfyPtr); err != nil {
			return NotificationSettings{}, err
		}
	}
	if smtpPtr != nil {
		if err := s.saveSealed(ctx, notifySMTPPassKey, notifySMTPPassAAD, *smtpPtr); err != nil {
			return NotificationSettings{}, err
		}
	}
	if hookPtr != nil {
		if err := s.saveSealed(ctx, notifyWebhookSecretKey, notifyWebhookSecretAAD, *hookPtr); err != nil {
			return NotificationSettings{}, err
		}
	}
	if zaloPtr != nil {
		if err := s.saveSealed(ctx, notifyZaloTokenKey, notifyZaloTokenAAD, *zaloPtr); err != nil {
			return NotificationSettings{}, err
		}
	}
	if tgPtr != nil {
		if err := s.saveSealed(ctx, notifyTelegramTokenKey, notifyTelegramTokenAAD, *tgPtr); err != nil {
			return NotificationSettings{}, err
		}
	}

	raw, err := json.Marshal(next)
	if err != nil {
		return NotificationSettings{}, err
	}
	if err := s.st.SetSetting(ctx, notifyConfigKey, string(raw)); err != nil {
		return NotificationSettings{}, err
	}
	return s.readNotificationSettingsLocked(ctx)
}

// TestNotificationChannel sends a test alert to the named channel ("ntfy",
// "email", "webhook", "zalo", or "telegram"). Unknown channel names return
// ErrInvalid; delivery failures return a redacted non-ErrInvalid error.
func (s *Service) TestNotificationChannel(ctx context.Context, req NotificationTestRequest) error {
	ch := strings.ToLower(strings.TrimSpace(req.Channel))
	switch ch {
	case "ntfy", "email", "webhook", "zalo", "telegram":
	default:
		return fmt.Errorf("%w: unknown notification channel %q", ErrInvalid, req.Channel)
	}

	s.notifyCfgMu.Lock()
	cfg, err := s.loadNotifyConfigLocked(ctx)
	if err != nil {
		s.notifyCfgMu.Unlock()
		return err
	}
	var (
		ntfyTok  string
		smtpPass string
		hookSec  string
		zaloTok  string
		tgTok    string
	)
	switch ch {
	case "ntfy":
		ntfyTok, err = s.sealedSetting(ctx, notifyNtfyTokenKey, notifyNtfyTokenAAD)
	case "email":
		smtpPass, err = s.sealedSetting(ctx, notifySMTPPassKey, notifySMTPPassAAD)
	case "webhook":
		hookSec, err = s.sealedSetting(ctx, notifyWebhookSecretKey, notifyWebhookSecretAAD)
	case "zalo":
		zaloTok, err = s.sealedSetting(ctx, notifyZaloTokenKey, notifyZaloTokenAAD)
	case "telegram":
		tgTok, err = s.sealedSetting(ctx, notifyTelegramTokenKey, notifyTelegramTokenAAD)
	}
	s.notifyCfgMu.Unlock()
	if err != nil {
		return err
	}

	msg := notify.Message{
		Title: "Braveduck test notification",
		Body:  fmt.Sprintf("Test notification from braveduck (%s)", ch),
		Event: "test",
		Date:  s.now().Format("2006-01-02"),
	}

	httpOpts := notify.SendOptions{AllowLoopback: s.httpAllowLoopback()}
	emailOpts := notify.SendOptions{AllowLoopback: true}

	switch ch {
	case "ntfy":
		return notify.SendNtfy(ctx, notify.NtfyConfig{
			Enabled:  true,
			URL:      cfg.Ntfy.URL,
			Topic:    cfg.Ntfy.Topic,
			Token:    ntfyTok,
			Priority: cfg.Ntfy.Priority,
		}, msg, httpOpts)
	case "email":
		return notify.SendEmail(ctx, notify.EmailConfig{
			Enabled:  true,
			Host:     cfg.Email.Host,
			Port:     cfg.Email.Port,
			Username: cfg.Email.Username,
			Password: smtpPass,
			From:     cfg.Email.From,
			To:       cfg.Email.To,
			TLSMode:  cfg.Email.TLSMode,
		}, msg, emailOpts)
	case "webhook":
		return notify.SendWebhook(ctx, notify.WebhookConfig{
			Enabled: true,
			URL:     cfg.Webhook.URL,
			Secret:  hookSec,
		}, msg, httpOpts)
	case "zalo":
		return notify.SendZalo(ctx, notify.ZaloConfig{
			Enabled:     true,
			EndpointURL: cfg.Zalo.EndpointURL,
			Token:       zaloTok,
		}, msg, httpOpts)
	case "telegram":
		return notify.SendTelegram(ctx, notify.TelegramConfig{
			Enabled:  true,
			BotToken: tgTok,
			ChatID:   cfg.Telegram.ChatID,
			APIBase:  cfg.Telegram.APIBase,
		}, msg, httpOpts)
	}
	return nil
}

func (s *Service) loadNotifyConfigLocked(ctx context.Context) (storedNotifyConfig, error) {
	cfg := defaultStoredNotifyConfig()
	raw, ok, err := s.st.Setting(ctx, notifyConfigKey)
	if err != nil || !ok || raw == "" {
		return cfg, err
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return storedNotifyConfig{}, fmt.Errorf("corrupt notification config: %w", err)
	}
	if cfg.ScheduleTime == "" {
		cfg.ScheduleTime = defaultNotifyScheduleTime
	}
	return cfg, nil
}

func (s *Service) hasSavedSetting(ctx context.Context, key string) (bool, error) {
	v, ok, err := s.st.Setting(ctx, key)
	if err != nil {
		return false, err
	}
	return ok && v != "", nil
}

func (s *Service) resolveCandidateSecret(ctx context.Context, key, aad string, upd *string, channelEnabled bool) (val string, hadSaved bool, err error) {
	hadSaved, err = s.hasSavedSetting(ctx, key)
	if err != nil {
		return "", false, err
	}
	if upd != nil {
		return *upd, hadSaved, nil
	}
	if !hadSaved || !channelEnabled {
		return "", hadSaved, nil
	}
	plain, err := s.sealedSetting(ctx, key, aad)
	if err != nil {
		return "", hadSaved, err
	}
	return plain, hadSaved, nil
}

func applyNotifyPatch(cur storedNotifyConfig, in NotificationUpdate) storedNotifyConfig {
	next := cur
	if in.Enabled != nil {
		next.Enabled = *in.Enabled
	}
	if in.ScheduleTime != nil {
		next.ScheduleTime = *in.ScheduleTime
	}
	if in.ClosingOnlyAB != nil {
		next.ClosingOnlyAB = *in.ClosingOnlyAB
	}
	if in.Ntfy != nil {
		if in.Ntfy.Enabled != nil {
			next.Ntfy.Enabled = *in.Ntfy.Enabled
		}
		if in.Ntfy.URL != nil {
			next.Ntfy.URL = *in.Ntfy.URL
		}
		if in.Ntfy.Topic != nil {
			next.Ntfy.Topic = *in.Ntfy.Topic
		}
		if in.Ntfy.Priority != nil {
			next.Ntfy.Priority = *in.Ntfy.Priority
		}
	}
	if in.Email != nil {
		if in.Email.Enabled != nil {
			next.Email.Enabled = *in.Email.Enabled
		}
		if in.Email.Host != nil {
			next.Email.Host = *in.Email.Host
		}
		if in.Email.Port != nil {
			next.Email.Port = *in.Email.Port
		}
		if in.Email.TLSMode != nil {
			next.Email.TLSMode = *in.Email.TLSMode
		}
		if in.Email.Username != nil {
			next.Email.Username = *in.Email.Username
		}
		if in.Email.From != nil {
			next.Email.From = *in.Email.From
		}
		if in.Email.To != nil {
			next.Email.To = *in.Email.To
		}
	}
	if in.Webhook != nil {
		if in.Webhook.Enabled != nil {
			next.Webhook.Enabled = *in.Webhook.Enabled
		}
		if in.Webhook.URL != nil {
			next.Webhook.URL = *in.Webhook.URL
		}
	}
	if in.Zalo != nil {
		if in.Zalo.Enabled != nil {
			next.Zalo.Enabled = *in.Zalo.Enabled
		}
		if in.Zalo.EndpointURL != nil {
			next.Zalo.EndpointURL = *in.Zalo.EndpointURL
		}
	}
	if in.Telegram != nil {
		if in.Telegram.Enabled != nil {
			next.Telegram.Enabled = *in.Telegram.Enabled
		}
		if in.Telegram.ChatID != nil {
			next.Telegram.ChatID = *in.Telegram.ChatID
		}
		if in.Telegram.APIBase != nil {
			next.Telegram.APIBase = *in.Telegram.APIBase
		}
	}
	return next
}

func validateSecretPtrs(in NotificationUpdate) error {
	checks := []struct {
		name string
		ptr  *string
	}{}
	if in.Ntfy != nil {
		checks = append(checks, struct {
			name string
			ptr  *string
		}{"ntfy token", in.Ntfy.Token})
	}
	if in.Email != nil {
		checks = append(checks, struct {
			name string
			ptr  *string
		}{"email password", in.Email.Password})
	}
	if in.Webhook != nil {
		checks = append(checks, struct {
			name string
			ptr  *string
		}{"webhook secret", in.Webhook.Secret})
	}
	if in.Zalo != nil {
		checks = append(checks, struct {
			name string
			ptr  *string
		}{"zalo token", in.Zalo.Token})
	}
	if in.Telegram != nil {
		checks = append(checks, struct {
			name string
			ptr  *string
		}{"telegram bot_token", in.Telegram.BotToken})
	}
	for _, c := range checks {
		if c.ptr == nil || *c.ptr == "" {
			continue
		}
		if strings.ContainsAny(*c.ptr, " \t\r\n") || hasSpaceOrControl(*c.ptr) {
			return fmt.Errorf("%w: %s cannot contain spaces or control characters", ErrInvalid, c.name)
		}
	}
	return nil
}

func hasSpaceOrControl(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func validateScheduleTime(v string) error {
	if len(v) != 5 || v[2] != ':' {
		return fmt.Errorf("%w: schedule_time must be HH:MM (00:00-23:59)", ErrInvalid)
	}
	for i := 0; i < 5; i++ {
		if i == 2 {
			continue
		}
		if v[i] < '0' || v[i] > '9' {
			return fmt.Errorf("%w: schedule_time must be HH:MM (00:00-23:59)", ErrInvalid)
		}
	}
	if _, err := time.Parse("15:04", v); err != nil {
		return fmt.Errorf("%w: schedule_time must be HH:MM (00:00-23:59)", ErrInvalid)
	}
	return nil
}

func validateTelegramAPIBase(ctx context.Context, apiBase string, allowLoopback bool) error {
	if hasControlChar(apiBase) || strings.TrimSpace(apiBase) != apiBase {
		return notify.ErrDisallowedURL
	}
	target := strings.TrimSpace(apiBase)
	if target == "" {
		target = notify.DefaultTelegramAPIBase
	} else {
		target = strings.TrimRight(target, "/")
	}
	return notify.ValidatePublicOrLocalURL(ctx, target, allowLoopback)
}
