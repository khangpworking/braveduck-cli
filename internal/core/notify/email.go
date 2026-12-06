package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// EmailConfig holds SMTP settings for delivering user alert emails.
type EmailConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	From     string `json:"from"`
	To       string `json:"to"`
	TLSMode  string `json:"tls_mode"` // "starttls" | "tls" | "none"
}

func normalizeTLSMode(mode string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		return "starttls", nil
	}
	switch m {
	case "starttls", "tls", "none":
		return m, nil
	default:
		return "", fmt.Errorf("invalid email tls_mode %q (want starttls, tls, or none)", mode)
	}
}

// ValidateEmail validates SMTP host/port (including SSRF checks), TLS mode, and
// From/To email addresses.
func ValidateEmail(ctx context.Context, cfg EmailConfig, allowLoopback bool) error {
	if hasControlOrCRLF(cfg.Host) || hasControlOrCRLF(cfg.Username) || hasControlOrCRLF(cfg.Password) ||
		hasControlOrCRLF(cfg.From) || hasControlOrCRLF(cfg.To) {
		return errors.New("email configuration contains invalid control characters")
	}
	if _, err := normalizeTLSMode(cfg.TLSMode); err != nil {
		return err
	}
	from, err := mail.ParseAddress(strings.TrimSpace(cfg.From))
	if err != nil || from.Address == "" || hasControlOrCRLF(from.Address) {
		return errors.New("invalid email sender address")
	}
	to, err := mail.ParseAddress(strings.TrimSpace(cfg.To))
	if err != nil || to.Address == "" || hasControlOrCRLF(to.Address) {
		return errors.New("invalid email recipient address")
	}
	return ValidateSMTPTarget(ctx, cfg.Host, cfg.Port, allowLoopback)
}

// SendEmail sends msg to cfg.To via pure-Go SMTP using STARTTLS, implicit TLS,
// or plain transport with SSRF dial-time protection.
func SendEmail(ctx context.Context, cfg EmailConfig, msg Message, opts SendOptions) error {
	if err := ValidateEmail(ctx, cfg, opts.AllowLoopback); err != nil {
		return redactError(err, cfg.Password)
	}
	tlsMode, err := normalizeTLSMode(cfg.TLSMode)
	if err != nil {
		return err
	}
	fromAddr, err := mail.ParseAddress(strings.TrimSpace(cfg.From))
	if err != nil {
		return err
	}
	toAddr, err := mail.ParseAddress(strings.TrimSpace(cfg.To))
	if err != nil {
		return err
	}

	host := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(cfg.Host), "["), "]")
	addr := net.JoinHostPort(host, strconv.Itoa(cfg.Port))

	dial := opts.DialContext
	if dial == nil {
		dial = ssrfDialer(opts.AllowLoopback).DialContext
	}
	conn, err := dial(ctx, "tcp", addr)
	if err != nil {
		return redactError(fmt.Errorf("email dial: %w", err), cfg.Password)
	}

	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(30 * time.Second)
	}
	_ = conn.SetDeadline(deadline)

	tlsCfg := &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
		RootCAs:    opts.TLSRootCAs,
	}

	if tlsMode == "tls" {
		tlsConn := tls.Client(conn, tlsCfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return redactError(fmt.Errorf("email tls handshake: %w", err), cfg.Password)
		}
		conn = tlsConn
	}

	client, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return redactError(fmt.Errorf("email smtp connect: %w", err), cfg.Password)
	}
	defer client.Close()

	if tlsMode == "starttls" {
		ok, _ := client.Extension("STARTTLS")
		if !ok {
			return errors.New("email: SMTP server does not support STARTTLS")
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			return redactError(fmt.Errorf("email starttls: %w", err), cfg.Password)
		}
	}

	if cfg.Username != "" || cfg.Password != "" {
		auth := smtp.PlainAuth("", cfg.Username, cfg.Password, host)
		if err := client.Auth(auth); err != nil {
			return redactError(fmt.Errorf("email auth: %w", err), cfg.Password)
		}
	}

	if err := client.Mail(fromAddr.Address); err != nil {
		return redactError(fmt.Errorf("email MAIL FROM: %w", err), cfg.Password)
	}
	if err := client.Rcpt(toAddr.Address); err != nil {
		return redactError(fmt.Errorf("email RCPT TO: %w", err), cfg.Password)
	}

	w, err := client.Data()
	if err != nil {
		return redactError(fmt.Errorf("email DATA: %w", err), cfg.Password)
	}

	subject := sanitizeHeaderValue(msg.Title)
	if subject == "" {
		subject = "Job Alert"
	}
	body := msg.Body
	if strings.TrimSpace(body) == "" {
		body = subject
	}
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")

	encodedSubject := mime.QEncoding.Encode("utf-8", subject)
	rawMsg := strings.Join([]string{
		"From: " + fromAddr.String(),
		"To: " + toAddr.String(),
		"Subject: " + encodedSubject,
		"Date: " + time.Now().UTC().Format(time.RFC1123Z),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: 8bit",
		"",
		body,
	}, "\n")
	if !strings.HasSuffix(rawMsg, "\n") {
		rawMsg += "\n"
	}

	if _, err := w.Write([]byte(rawMsg)); err != nil {
		_ = w.Close()
		return redactError(fmt.Errorf("email write: %w", err), cfg.Password)
	}
	if err := w.Close(); err != nil {
		return redactError(fmt.Errorf("email finish data: %w", err), cfg.Password)
	}
	if err := client.Quit(); err != nil {
		return redactError(fmt.Errorf("email quit: %w", err), cfg.Password)
	}
	return nil
}
