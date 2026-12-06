package notify

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"errors"
	"math/big"
	"mime"
	"net"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockSMTPServer struct {
	ln       net.Listener
	tlsCfg   *tls.Config
	rootPool *x509.CertPool
	mode     string // "none", "starttls", "tls"
	wantAuth bool
	wantUser string
	wantPass string
	failAuth bool
	failRcpt bool

	mu       sync.Mutex
	mailFrom string
	rcptTo   []string
	data     string
	sawTLS   bool
	sawAuth  bool
}

func newMockSMTPServer(t *testing.T, mode string, wantUser, wantPass string) *mockSMTPServer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)

	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{der},
			PrivateKey:  key,
		}},
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &mockSMTPServer{
		ln:       ln,
		tlsCfg:   tlsCfg,
		rootPool: pool,
		mode:     mode,
		wantAuth: wantUser != "" || wantPass != "",
		wantUser: wantUser,
		wantPass: wantPass,
	}
	t.Cleanup(func() { ln.Close() })
	go srv.serve()
	return srv
}

func (s *mockSMTPServer) port() int {
	return s.ln.Addr().(*net.TCPAddr).Port
}

func (s *mockSMTPServer) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *mockSMTPServer) handleConn(conn net.Conn) {
	defer conn.Close()
	if s.mode == "tls" {
		tlsConn := tls.Server(conn, s.tlsCfg)
		if err := tlsConn.Handshake(); err != nil {
			return
		}
		conn = tlsConn
		s.mu.Lock()
		s.sawTLS = true
		s.mu.Unlock()
	}

	tp := textproto.NewConn(conn)
	_ = tp.PrintfLine("220 localhost ESMTP mock")

	inTLS := s.mode == "tls"
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO ") || strings.HasPrefix(upper, "HELO "):
			caps := []string{"250-localhost"}
			if s.mode == "starttls" && !inTLS {
				caps = append(caps, "250-STARTTLS")
			}
			if s.wantAuth && (inTLS || s.mode == "none") {
				caps = append(caps, "250-AUTH PLAIN")
			}
			caps = append(caps, "250 OK")
			for _, c := range caps {
				_ = tp.PrintfLine("%s", c)
			}
		case upper == "STARTTLS":
			_ = tp.PrintfLine("220 Ready to start TLS")
			tlsConn := tls.Server(conn, s.tlsCfg)
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			tp = textproto.NewConn(conn)
			inTLS = true
			s.mu.Lock()
			s.sawTLS = true
			s.mu.Unlock()
		case strings.HasPrefix(upper, "AUTH PLAIN "):
			rawB64 := strings.TrimSpace(line[len("AUTH PLAIN "):])
			decoded, err := base64.StdEncoding.DecodeString(rawB64)
			if err != nil || s.failAuth {
				_ = tp.PrintfLine("535 5.7.8 Authentication credentials invalid: %s", s.wantPass)
				continue
			}
			parts := strings.Split(string(decoded), "\x00")
			if len(parts) != 3 || parts[1] != s.wantUser || parts[2] != s.wantPass {
				_ = tp.PrintfLine("535 5.7.8 Authentication credentials invalid")
				continue
			}
			s.mu.Lock()
			s.sawAuth = true
			s.mu.Unlock()
			_ = tp.PrintfLine("235 2.7.0 Authentication successful")
		case strings.HasPrefix(upper, "MAIL FROM:"):
			addr := strings.Trim(strings.TrimPrefix(line[len("MAIL FROM:"):], " "), "<>")
			s.mu.Lock()
			s.mailFrom = addr
			s.mu.Unlock()
			_ = tp.PrintfLine("250 OK")
		case strings.HasPrefix(upper, "RCPT TO:"):
			if s.failRcpt {
				_ = tp.PrintfLine("550 5.1.1 User unknown")
				continue
			}
			addr := strings.Trim(strings.TrimPrefix(line[len("RCPT TO:"):], " "), "<>")
			s.mu.Lock()
			s.rcptTo = append(s.rcptTo, addr)
			s.mu.Unlock()
			_ = tp.PrintfLine("250 OK")
		case upper == "DATA":
			_ = tp.PrintfLine("354 End data with <CR><LF>.<CR><LF>")
			dr := tp.DotReader()
			r := bufio.NewReader(dr)
			var sb strings.Builder
			for {
				chunk, err := r.ReadString('\n')
				sb.WriteString(chunk)
				if err != nil {
					break
				}
			}
			s.mu.Lock()
			s.data = sb.String()
			s.mu.Unlock()
			_ = tp.PrintfLine("250 OK queued")
		case upper == "QUIT":
			_ = tp.PrintfLine("221 Bye")
			return
		default:
			_ = tp.PrintfLine("502 Command not implemented")
		}
	}
}

func TestSendEmailModes(t *testing.T) {
	t.Run("starttls with auth and utf8 subject", func(t *testing.T) {
		srv := newMockSMTPServer(t, "starttls", "user@example.com", "smtp_secret_pw")
		err := SendEmail(context.Background(), EmailConfig{
			Enabled:  true,
			Host:     "127.0.0.1",
			Port:     srv.port(),
			Username: "user@example.com",
			Password: "smtp_secret_pw",
			From:     "BraveDuck <noreply@example.com>",
			To:       "Kháng <khang@example.com>",
			TLSMode:  "starttls",
		}, Message{
			Title: "3 việc làm sắp hết hạn — gửi CV",
			Body:  "Line 1\nLine 2\n.dot-line",
		}, SendOptions{
			AllowLoopback: true,
			TLSRootCAs:    srv.rootPool,
		})
		if err != nil {
			t.Fatalf("SendEmail starttls: %v", err)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if !srv.sawTLS || !srv.sawAuth {
			t.Fatalf("sawTLS=%v sawAuth=%v, want both true", srv.sawTLS, srv.sawAuth)
		}
		if srv.mailFrom != "noreply@example.com" || len(srv.rcptTo) != 1 || srv.rcptTo[0] != "khang@example.com" {
			t.Fatalf("envelope mismatch: from=%q to=%v", srv.mailFrom, srv.rcptTo)
		}
		if !strings.Contains(srv.data, "Subject: =?utf-8?q?") {
			t.Fatalf("expected RFC 2047 UTF-8 subject in data:\n%s", srv.data)
		}
		dec := new(mime.WordDecoder)
		for _, line := range strings.Split(srv.data, "\n") {
			if strings.HasPrefix(line, "Subject: ") {
				gotSubj, err := dec.DecodeHeader(strings.TrimPrefix(line, "Subject: "))
				if err != nil || gotSubj != "3 việc làm sắp hết hạn — gửi CV" {
					t.Fatalf("decoded subject = %q, err=%v", gotSubj, err)
				}
			}
		}
		if !strings.Contains(srv.data, ".dot-line") {
			t.Fatalf("dot-stuffed line lost:\n%s", srv.data)
		}
	})

	t.Run("implicit tls with auth", func(t *testing.T) {
		srv := newMockSMTPServer(t, "tls", "mailer", "tls_pw_99")
		err := SendEmail(context.Background(), EmailConfig{
			Enabled:  true,
			Host:     "127.0.0.1",
			Port:     srv.port(),
			Username: "mailer",
			Password: "tls_pw_99",
			From:     "bot@example.com",
			To:       "dest@example.com",
			TLSMode:  "tls",
		}, Message{Title: "2 job found today", Body: "Summary"}, SendOptions{
			AllowLoopback: true,
			TLSRootCAs:    srv.rootPool,
		})
		if err != nil {
			t.Fatalf("SendEmail tls: %v", err)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if !srv.sawTLS || !srv.sawAuth {
			t.Fatalf("sawTLS=%v sawAuth=%v, want both true", srv.sawTLS, srv.sawAuth)
		}
	})

	t.Run("plain none without auth", func(t *testing.T) {
		srv := newMockSMTPServer(t, "none", "", "")
		err := SendEmail(context.Background(), EmailConfig{
			Enabled: true,
			Host:    "127.0.0.1",
			Port:    srv.port(),
			From:    "bot@example.com",
			To:      "dest@example.com",
			TLSMode: "none",
		}, Message{Title: "Plain Alert", Body: "Hello"}, SendOptions{
			AllowLoopback: true,
		})
		if err != nil {
			t.Fatalf("SendEmail none: %v", err)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if srv.sawTLS {
			t.Fatal("plain mode unexpectedly used TLS")
		}
	})

	t.Run("plain none with auth on loopback succeeds", func(t *testing.T) {
		srv := newMockSMTPServer(t, "none", "localuser", "localpass")
		err := SendEmail(context.Background(), EmailConfig{
			Enabled:  true,
			Host:     "127.0.0.1",
			Port:     srv.port(),
			Username: "localuser",
			Password: "localpass",
			From:     "bot@example.com",
			To:       "dest@example.com",
			TLSMode:  "none",
		}, Message{Title: "Plain Auth Alert", Body: "Hello"}, SendOptions{
			AllowLoopback: true,
		})
		if err != nil {
			t.Fatalf("SendEmail none loopback auth: %v", err)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if !srv.sawAuth {
			t.Fatal("expected AUTH PLAIN on loopback none mode")
		}
	})

	t.Run("starttls refused when server lacks STARTTLS extension", func(t *testing.T) {
		srv := newMockSMTPServer(t, "none", "", "")
		err := SendEmail(context.Background(), EmailConfig{
			Enabled: true,
			Host:    "127.0.0.1",
			Port:    srv.port(),
			From:    "bot@example.com",
			To:      "dest@example.com",
			TLSMode: "starttls",
		}, Message{Title: "Alert", Body: "Hello"}, SendOptions{
			AllowLoopback: true,
		})
		if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
			t.Fatalf("expected STARTTLS unsupported error, got %v", err)
		}
	})

	t.Run("auth failure redacts password", func(t *testing.T) {
		pw := "very_secret_smtp_pass"
		srv := newMockSMTPServer(t, "starttls", "user", pw)
		srv.failAuth = true
		err := SendEmail(context.Background(), EmailConfig{
			Enabled:  true,
			Host:     "127.0.0.1",
			Port:     srv.port(),
			Username: "user",
			Password: pw,
			From:     "bot@example.com",
			To:       "dest@example.com",
			TLSMode:  "starttls",
		}, Message{Title: "Alert", Body: "Body"}, SendOptions{
			AllowLoopback: true,
			TLSRootCAs:    srv.rootPool,
		})
		if err == nil {
			t.Fatal("expected auth failure")
		}
		if strings.Contains(err.Error(), pw) {
			t.Fatalf("error leaked SMTP password: %v", err)
		}
	})
}

func TestValidateEmailAndSSRF(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name          string
		cfg           EmailConfig
		allowLoopback bool
		wantErr       error
	}{
		{
			name:          "invalid recipient",
			cfg:           EmailConfig{Enabled: true, Host: "127.0.0.1", Port: 25, From: "a@b.com", To: "not-an-email", TLSMode: "none"},
			allowLoopback: true,
			wantErr:       nil,
		},
		{
			name:          "invalid sender",
			cfg:           EmailConfig{Enabled: true, Host: "127.0.0.1", Port: 25, From: "bad", To: "a@b.com", TLSMode: "none"},
			allowLoopback: true,
			wantErr:       nil,
		},
		{
			name:          "crlf injection in to",
			cfg:           EmailConfig{Enabled: true, Host: "127.0.0.1", Port: 25, From: "a@b.com", To: "a@b.com\r\nBcc: c@d.com", TLSMode: "none"},
			allowLoopback: true,
			wantErr:       nil,
		},
		{
			name:          "invalid tls mode",
			cfg:           EmailConfig{Enabled: true, Host: "127.0.0.1", Port: 25, From: "a@b.com", To: "c@d.com", TLSMode: "sslv2"},
			allowLoopback: true,
			wantErr:       nil,
		},
		{
			name:          "non-owner loopback smtp refused",
			cfg:           EmailConfig{Enabled: true, Host: "127.0.0.1", Port: 25, From: "a@b.com", To: "c@d.com", TLSMode: "none"},
			allowLoopback: false,
			wantErr:       ErrDisallowedURL,
		},
		{
			name:          "owner metadata smtp refused",
			cfg:           EmailConfig{Enabled: true, Host: "169.254.169.254", Port: 25, From: "a@b.com", To: "c@d.com", TLSMode: "none"},
			allowLoopback: true,
			wantErr:       ErrDisallowedURL,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateEmail(ctx, tc.cfg, tc.allowLoopback)
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want errors.Is(%v)", err, tc.wantErr)
			}
		})
	}
}
