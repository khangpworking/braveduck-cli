package notify

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/scrape"
)

func TestValidatePublicOrLocalURL(t *testing.T) {
	origLookup := lookupIP
	t.Cleanup(func() { lookupIP = origLookup })

	lookupIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		switch strings.ToLower(host) {
		case "public.example":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		case "123.example.com", "01.example.com", "0x7f.example.com":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		case "public-v6.example":
			return []netip.Addr{netip.MustParseAddr("2606:2800:220:1:248:1893:25c8:1946")}, nil
		case "localhost":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")}, nil
		case "rebind.example":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("10.0.0.5")}, nil
		case "rebind-loopback.example":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("127.0.0.1")}, nil
		case "metadata.example":
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		case "empty.example":
			return nil, nil
		default:
			return nil, errors.New("no such host")
		}
	}

	cases := []struct {
		name          string
		rawURL        string
		allowLoopback bool
		wantOK        bool
	}{
		{"public https", "https://public.example/hook", false, true},
		{"public http", "http://public.example/hook", false, true},
		{"public ipv6", "https://public-v6.example/hook", false, true},
		{"public ip literal", "https://93.184.216.34/hook", false, true},
		{"numeric subdomain 123.example.com", "https://123.example.com/hook", false, true},
		{"zero-prefixed subdomain 01.example.com", "https://01.example.com/hook", false, true},
		{"hex-prefixed subdomain 0x7f.example.com", "https://0x7f.example.com/hook", false, true},
		{"octal ipv4 0177.0.0.1 denied (non-owner)", "http://0177.0.0.1:8080/hook", false, false},
		{"octal ipv4 0177.0.0.1 denied (owner)", "http://0177.0.0.1:8080/hook", true, false},
		{"decimal ipv4 2130706433 denied (non-owner)", "http://2130706433/hook", false, false},
		{"decimal ipv4 2130706433 denied (owner)", "http://2130706433/hook", true, false},
		{"hex ipv4 0x7f000001 denied (non-owner)", "http://0x7f000001/hook", false, false},
		{"hex ipv4 0x7f000001 denied (owner)", "http://0x7f000001/hook", true, false},
		{"short ipv4 127.1 denied (non-owner)", "http://127.1/hook", false, false},
		{"short ipv4 127.1 denied (owner)", "http://127.1/hook", true, false},
		{"short octal ipv4 0177.1 denied (non-owner)", "http://0177.1/hook", false, false},
		{"short octal ipv4 0177.1 denied (owner)", "http://0177.1/hook", true, false},
		{"mixed hex ipv4 0x7f.0.0.1 denied", "http://0x7f.0.0.1/hook", false, false},
		{"trailing dot ipv4 127.0.0.1. denied (non-owner)", "http://127.0.0.1./hook", false, false},
		{"trailing dot ipv4 127.0.0.1. denied (owner)", "http://127.0.0.1./hook", true, false},
		{"non-http scheme file", "file:///etc/passwd", true, false},
		{"non-http scheme ftp", "ftp://public.example/a", true, false},
		{"non-http scheme gopher", "gopher://127.0.0.1:70/", true, false},
		{"empty url", "", true, false},
		{"leading whitespace", " https://public.example/hook", false, false},
		{"newline in url", "https://public.example/\nhook", false, false},
		{"loopback v4 denied when non-owner", "http://127.0.0.1:8790/alerts/kuma", false, false},
		{"loopback v6 denied when non-owner", "http://[::1]:8790/alerts/kuma", false, false},
		{"localhost denied when non-owner", "http://localhost:8790/alerts/kuma", false, false},
		{"sub.localhost denied when non-owner", "http://sub.localhost:8790/alerts/kuma", false, false},
		{"loopback v4 allowed when owner", "http://127.0.0.1:8790/alerts/kuma", true, true},
		{"loopback v6 allowed when owner", "http://[::1]:8790/alerts/kuma", true, true},
		{"loopback v6 8080 allowed when owner", "http://[::1]:8080/hook", true, true},
		{"loopback v6 8080 denied when non-owner", "http://[::1]:8080/hook", false, false},
		{"localhost allowed when owner", "http://localhost:8790/alerts/kuma", true, true},
		{"mapped loopback denied when non-owner", "http://[::ffff:127.0.0.1]:8080/", false, false},
		{"mapped loopback allowed when owner", "http://[::ffff:127.0.0.1]:8080/", true, true},
		{"private 10/8 blocked even with allowLoopback", "http://10.0.0.1/hook", true, false},
		{"private 172.16/12 blocked even with allowLoopback", "http://172.16.5.4/hook", true, false},
		{"private 192.168/16 blocked even with allowLoopback", "http://192.168.1.1/hook", true, false},
		{"cgnat 100.64/10 blocked even with allowLoopback", "http://100.64.0.1/hook", true, false},
		{"metadata 169.254.169.254 blocked even with allowLoopback", "http://169.254.169.254/latest/meta-data", true, false},
		{"mapped metadata blocked even with allowLoopback", "http://[::ffff:169.254.169.254]/latest/meta-data", true, false},
		{"0.0.0.0 blocked even with allowLoopback", "http://0.0.0.0:8080/", true, false},
		{"0.1.2.3 blocked even with allowLoopback", "http://0.1.2.3/", true, false},
		{"broadcast 255.255.255.255 blocked even with allowLoopback", "http://255.255.255.255/", true, false},
		{"ula fc00::1 blocked even with allowLoopback", "http://[fc00::1]/", true, false},
		{"link-local fe80::1 blocked even with allowLoopback", "http://[fe80::1]/", true, false},
		{"unspecified :: blocked even with allowLoopback", "http://[::]/", true, false},
		{"ipv4-compatible loopback ::127.0.0.1 blocked (non-owner)", "http://[::127.0.0.1]/", false, false},
		{"ipv4-compatible loopback ::127.0.0.1 blocked (owner)", "http://[::127.0.0.1]/", true, false},
		{"ipv4-compatible private ::10.0.0.1 blocked", "http://[::10.0.0.1]/", true, false},
		{"ipv4-compatible metadata ::169.254.169.254 blocked", "http://[::169.254.169.254]/", true, false},
		{"ipv4-translated loopback ::ffff:0:127.0.0.1 blocked (non-owner)", "http://[::ffff:0:127.0.0.1]/hook", false, false},
		{"ipv4-translated loopback ::ffff:0:127.0.0.1 blocked (owner)", "http://[::ffff:0:127.0.0.1]/hook", true, false},
		{"ipv4-translated hex loopback ::ffff:0:7f00:1 blocked (non-owner)", "http://[::ffff:0:7f00:1]/hook", false, false},
		{"ipv4-translated hex loopback ::ffff:0:7f00:1 blocked (owner)", "http://[::ffff:0:7f00:1]/hook", true, false},
		{"ipv4-translated metadata ::ffff:0:169.254.169.254 blocked (non-owner)", "http://[::ffff:0:169.254.169.254]/latest/meta-data", false, false},
		{"ipv4-translated metadata ::ffff:0:169.254.169.254 blocked (owner)", "http://[::ffff:0:169.254.169.254]/latest/meta-data", true, false},
		{"ipv4-translated private ::ffff:0:10.0.0.1 blocked (non-owner)", "http://[::ffff:0:10.0.0.1]/hook", false, false},
		{"ipv4-translated private ::ffff:0:10.0.0.1 blocked (owner)", "http://[::ffff:0:10.0.0.1]/hook", true, false},
		{"nat64 well-known 64:ff9b::127.0.0.1 blocked (non-owner)", "http://[64:ff9b::127.0.0.1]/", false, false},
		{"nat64 well-known 64:ff9b::127.0.0.1 blocked (owner)", "http://[64:ff9b::127.0.0.1]/", true, false},
		{"nat64 local-use 64:ff9b:1::10.0.0.1 blocked", "http://[64:ff9b:1::10.0.0.1]/", true, false},
		{"discard-only 100::1 blocked", "http://[100::1]/", true, false},
		{"teredo 2001::1 blocked", "http://[2001::1]/", true, false},
		{"benchmarking v6 2001:2::1 blocked", "http://[2001:2::1]/", true, false},
		{"benchmarking v4 198.18.0.1 blocked", "http://198.18.0.1/", true, false},
		{"orchid v1 2001:10::1 blocked (non-owner)", "http://[2001:10::1]/", false, false},
		{"orchid v1 2001:10::1 blocked (owner)", "http://[2001:10::1]/", true, false},
		{"orchid v2 2001:20::1 blocked (non-owner)", "http://[2001:20::1]/", false, false},
		{"orchid v2 2001:20::1 blocked (owner)", "http://[2001:20::1]/", true, false},
		{"6to4 loopback 2002:7f00:1:: blocked", "http://[2002:7f00:1::]/", true, false},
		{"ietf protocol 192.0.0.1 blocked", "http://192.0.0.1/", true, false},
		{"documentation 192.0.2.1 blocked", "http://192.0.2.1/", true, false},
		{"documentation 198.51.100.1 blocked", "http://198.51.100.1/", true, false},
		{"documentation 203.0.113.1 blocked", "http://203.0.113.1/", true, false},
		{"documentation 2001:db8::1 blocked", "http://[2001:db8::1]/", true, false},
		{"documentation rfc9637 3fff::1 blocked (non-owner)", "http://[3fff::1]/", false, false},
		{"documentation rfc9637 3fff::1 blocked (owner)", "http://[3fff::1]/", true, false},
		{"reserved 240.0.0.1 blocked", "http://240.0.0.1/", true, false},
		{"site-local fec0::1 blocked (non-owner)", "http://[fec0::1]/", false, false},
		{"site-local fec0::1 blocked (owner)", "http://[fec0::1]/", true, false},
		{"zoned ::127.0.0.1%eth0 blocked (non-owner)", "http://[::127.0.0.1%25eth0]/", false, false},
		{"zoned ::127.0.0.1%eth0 blocked (owner)", "http://[::127.0.0.1%25eth0]/", true, false},
		{"zoned ::127.0.0.1%lo blocked (non-owner)", "http://[::127.0.0.1%25lo]/", false, false},
		{"zoned ::127.0.0.1%lo blocked (owner)", "http://[::127.0.0.1%25lo]/", true, false},
		{"zoned nat64 64:ff9b::127.0.0.1%eth0 blocked (non-owner)", "http://[64:ff9b::127.0.0.1%25eth0]/", false, false},
		{"zoned nat64 64:ff9b::127.0.0.1%eth0 blocked (owner)", "http://[64:ff9b::127.0.0.1%25eth0]/", true, false},
		{"zoned 6to4 2002:7f00:1::%eth0 blocked (non-owner)", "http://[2002:7f00:1::%25eth0]/", false, false},
		{"zoned 6to4 2002:7f00:1::%eth0 blocked (owner)", "http://[2002:7f00:1::%25eth0]/", true, false},
		{"zoned discard 100::1%eth0 blocked (non-owner)", "http://[100::1%25eth0]/", false, false},
		{"zoned discard 100::1%eth0 blocked (owner)", "http://[100::1%25eth0]/", true, false},
		{"zoned teredo 2001::1%eth0 blocked (non-owner)", "http://[2001::1%25eth0]/", false, false},
		{"zoned teredo 2001::1%eth0 blocked (owner)", "http://[2001::1%25eth0]/", true, false},
		{"zoned doc 2001:db8::1%eth0 blocked (non-owner)", "http://[2001:db8::1%25eth0]/", false, false},
		{"zoned doc 2001:db8::1%eth0 blocked (owner)", "http://[2001:db8::1%25eth0]/", true, false},
		{"zoned loopback ::1%eth0 blocked (owner)", "http://[::1%25eth0]/", true, false},
		{"zoned public ipv6 blocked (non-owner)", "http://[2606:2800:220:1:248:1893:25c8:1946%25eth0]/", false, false},
		{"dns rebinding private ip blocked", "https://rebind.example/hook", true, false},
		{"dns rebinding loopback blocked when non-owner", "https://rebind-loopback.example/hook", false, false},
		{"dns rebinding loopback allowed when owner", "https://rebind-loopback.example/hook", true, true},
		{"dns resolving to metadata blocked", "https://metadata.example/", true, false},
		{"dns returning empty ips blocked", "https://empty.example/", true, false},
	}

	ctx := context.Background()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePublicOrLocalURL(ctx, tc.rawURL, tc.allowLoopback)
			if tc.wantOK && err != nil {
				t.Fatalf("ValidatePublicOrLocalURL(%q, %v) = %v, want nil", tc.rawURL, tc.allowLoopback, err)
			}
			if !tc.wantOK {
				if err == nil {
					t.Fatalf("ValidatePublicOrLocalURL(%q, %v) = nil, want error", tc.rawURL, tc.allowLoopback)
				}
				if !errors.Is(err, ErrDisallowedURL) || !errors.Is(err, scrape.ErrNonPublicURL) {
					t.Fatalf("err = %v, want errors.Is(ErrDisallowedURL) and errors.Is(scrape.ErrNonPublicURL)", err)
				}
			}
		})
	}
}

func TestValidateSMTPTarget(t *testing.T) {
	origLookup := lookupIP
	t.Cleanup(func() { lookupIP = origLookup })

	lookupIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		switch strings.ToLower(host) {
		case "smtp.public.example", "123.example.com", "01.example.com":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		case "localhost":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		case "internal.example":
			return []netip.Addr{netip.MustParseAddr("192.168.10.25")}, nil
		default:
			return nil, errors.New("unknown host")
		}
	}

	ctx := context.Background()
	if err := ValidateSMTPTarget(ctx, "smtp.public.example", 587, false); err != nil {
		t.Fatalf("public smtp failed: %v", err)
	}
	if err := ValidateSMTPTarget(ctx, "123.example.com", 587, false); err != nil {
		t.Fatalf("numeric-label domain smtp failed: %v", err)
	}
	if err := ValidateSMTPTarget(ctx, "01.example.com", 587, false); err != nil {
		t.Fatalf("zero-prefixed domain smtp failed: %v", err)
	}
	if err := ValidateSMTPTarget(ctx, "127.0.0.1", 1025, false); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("loopback smtp non-owner = %v, want ErrDisallowedURL", err)
	}
	if err := ValidateSMTPTarget(ctx, "127.0.0.1", 1025, true); err != nil {
		t.Fatalf("loopback smtp owner failed: %v", err)
	}
	if err := ValidateSMTPTarget(ctx, "[::1]", 1025, true); err != nil {
		t.Fatalf("ipv6 bracketed loopback failed: %v", err)
	}
	if err := ValidateSMTPTarget(ctx, "169.254.169.254", 25, true); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("metadata smtp = %v, want ErrDisallowedURL", err)
	}
	if err := ValidateSMTPTarget(ctx, "internal.example", 25, true); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("private LAN smtp = %v, want ErrDisallowedURL", err)
	}
	for _, badHost := range []string{
		"::127.0.0.1",
		"[::127.0.0.1]",
		"::ffff:0:127.0.0.1",
		"[::ffff:0:127.0.0.1]",
		"[::ffff:0:7f00:1]",
		"[::ffff:0:169.254.169.254]",
		"[::ffff:0:10.0.0.1]",
		"64:ff9b::127.0.0.1",
		"64:ff9b::127.0.0.1%eth0",
		"::127.0.0.1%eth0",
		"::127.0.0.1%lo",
		"2001:10::1",
		"[2001:10::1]",
		"2001:20::1",
		"[2001:20::1]",
		"3fff::1",
		"[3fff::1]",
		"fec0::1",
		"[fec0::1]",
		"2002:7f00:1::",
		"198.18.0.1",
		"203.0.113.5",
		"0177.0.0.1",
		"[0177.0.0.1]",
		"2130706433",
		"0x7f000001",
		"127.1",
		"0177.1",
		"127.0.0.1.",
	} {
		for _, allow := range []bool{false, true} {
			err := ValidateSMTPTarget(ctx, badHost, 25, allow)
			if !errors.Is(err, ErrDisallowedURL) || !errors.Is(err, scrape.ErrNonPublicURL) {
				t.Fatalf("special-use smtp %q with allowLoopback=%v = %v, want ErrDisallowedURL/ErrNonPublicURL", badHost, allow, err)
			}
		}
	}
	if err := ValidateSMTPTarget(ctx, "smtp.public.example", 0, false); err == nil {
		t.Fatal("port 0 should fail")
	}
	if err := ValidateSMTPTarget(ctx, "smtp.public.example", 70000, false); err == nil {
		t.Fatal("port 70000 should fail")
	}
}

func TestNonCanonicalIPv4SkipsDNSLookup(t *testing.T) {
	origLookup := lookupIP
	t.Cleanup(func() { lookupIP = origLookup })

	lookupIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		switch strings.ToLower(host) {
		case "123.example.com", "01.example.com":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		default:
			t.Fatalf("unexpected DNS lookup for %q", host)
			return nil, errors.New("unexpected lookup")
		}
	}

	ctx := context.Background()
	for _, host := range []string{
		"0177.0.0.1",
		"2130706433",
		"0x7f000001",
		"0X7F000001",
		"127.1",
		"0177.1",
		"0x7f.0.0.1",
		"127.0.0.1.",
	} {
		for _, allow := range []bool{false, true} {
			err := ValidatePublicOrLocalURL(ctx, "http://"+host+"/hook", allow)
			if !errors.Is(err, ErrDisallowedURL) || !errors.Is(err, scrape.ErrNonPublicURL) {
				t.Fatalf("ValidatePublicOrLocalURL(%q, %v) = %v, want ErrDisallowedURL/ErrNonPublicURL", host, allow, err)
			}
			err = ValidateSMTPTarget(ctx, host, 25, allow)
			if !errors.Is(err, ErrDisallowedURL) || !errors.Is(err, scrape.ErrNonPublicURL) {
				t.Fatalf("ValidateSMTPTarget(%q, %v) = %v, want ErrDisallowedURL/ErrNonPublicURL", host, allow, err)
			}
		}
	}

	for _, domain := range []string{"123.example.com", "01.example.com"} {
		if err := ValidatePublicOrLocalURL(ctx, "https://"+domain+"/hook", false); err != nil {
			t.Fatalf("ValidatePublicOrLocalURL(%q) = %v, want nil", domain, err)
		}
		if err := ValidateSMTPTarget(ctx, domain, 587, false); err != nil {
			t.Fatalf("ValidateSMTPTarget(%q) = %v, want nil", domain, err)
		}
	}
}

func TestSSRFControlAndRedirects(t *testing.T) {
	var reached bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Real dialer Control refuses loopback when AllowLoopback is false.
	dialer := ssrfDialer(false)
	addr := strings.TrimPrefix(srv.URL, "http://")
	if conn, err := dialer.DialContext(context.Background(), "tcp", addr); err == nil {
		conn.Close()
		t.Fatal("ssrfDialer(false) connected to loopback")
	} else if !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("dialer err = %v, want ErrDisallowedURL", err)
	}
	if reached {
		t.Fatal("loopback server was reached despite Control check")
	}

	// Redirect to metadata IP must be blocked even when AllowLoopback is true.
	redirMetadata := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
	}))
	defer redirMetadata.Close()

	err := SendWebhook(context.Background(), WebhookConfig{
		Enabled: true,
		URL:     redirMetadata.URL,
		Secret:  "topsecret",
	}, Message{Title: "Alert", Body: "Test"}, SendOptions{AllowLoopback: true})
	if err == nil || !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("redirect to metadata = %v, want ErrDisallowedURL", err)
	}

	// Redirect to loopback must be blocked when AllowLoopback is false even with injected HTTPClient.
	origLookup := lookupIP
	lookupIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	}
	t.Cleanup(func() { lookupIP = origLookup })

	client := newHTTPClient(SendOptions{AllowLoopback: false, HTTPClient: &http.Client{}})
	req, _ := http.NewRequest(http.MethodPost, "http://public.example/start", nil)
	// Directly test CheckRedirect against 127.0.0.1 target when AllowLoopback=false.
	nextReq, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:9999/internal", nil)
	if err := client.CheckRedirect(nextReq, []*http.Request{req}); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("CheckRedirect to loopback with AllowLoopback=false = %v, want ErrDisallowedURL", err)
	}

	// HTTPS -> HTTP downgrade blocked.
	httpsReq, _ := http.NewRequest(http.MethodPost, "https://public.example/start", nil)
	httpTarget, _ := http.NewRequest(http.MethodGet, "http://public.example/downgrade", nil)
	if err := client.CheckRedirect(httpTarget, []*http.Request{httpsReq}); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("HTTPS->HTTP downgrade = %v, want ErrDisallowedURL", err)
	}

	// Cross-host redirect strips secret headers.
	crossTarget, _ := http.NewRequest(http.MethodGet, "https://other-public.example/next", nil)
	crossTarget.Header.Set("Authorization", "Bearer secret")
	crossTarget.Header.Set("X-Webhook-Secret", "secret")
	crossTarget.Header.Set("X-Webhook-Signature", "sha256=abc")
	if err := client.CheckRedirect(crossTarget, []*http.Request{httpsReq}); err != nil {
		t.Fatalf("cross-host public redirect unexpected error: %v", err)
	}
	if crossTarget.Header.Get("Authorization") != "" ||
		crossTarget.Header.Get("X-Webhook-Secret") != "" ||
		crossTarget.Header.Get("X-Webhook-Signature") != "" {
		t.Fatalf("secret headers not stripped on cross-host redirect: %+v", crossTarget.Header)
	}

	// Redirect hop cap (>= 5) rejected.
	fiveHops := []*http.Request{httpsReq, httpsReq, httpsReq, httpsReq, httpsReq}
	if err := client.CheckRedirect(httpsReq, fiveHops); err == nil {
		t.Fatal("expected error after 5 redirects")
	}

	// ssrfDialer.Control rejects zoned IPv6 addresses, ::ffff:0:0:0/96, ORCHID,
	// RFC 9637 documentation, and fec0::/10 under both modes, while permitting
	// un-zoned ::1 only when allowLoopback=true.
	for _, addr := range []string{
		"[::127.0.0.1%eth0]:80",
		"[::127.0.0.1%lo]:80",
		"[::ffff:0:127.0.0.1]:80",
		"[::ffff:0:7f00:1]:80",
		"[::ffff:0:169.254.169.254]:80",
		"[::ffff:0:10.0.0.1]:80",
		"[64:ff9b::127.0.0.1%eth0]:80",
		"[2002:7f00:1::%eth0]:80",
		"[100::1%eth0]:80",
		"[2001::1%eth0]:80",
		"[2001:10::1]:80",
		"[2001:20::1]:80",
		"[2001:db8::1%eth0]:80",
		"[3fff::1]:80",
		"[::1%eth0]:80",
		"[fec0::1]:80",
	} {
		for _, allow := range []bool{false, true} {
			err := ssrfDialer(allow).Control("tcp6", addr, nil)
			if !errors.Is(err, ErrDisallowedURL) || !errors.Is(err, scrape.ErrNonPublicURL) {
				t.Fatalf("ssrfDialer(%v).Control(%q) = %v, want ErrDisallowedURL/ErrNonPublicURL", allow, addr, err)
			}
		}
	}
	if err := ssrfDialer(false).Control("tcp6", "[::1]:8080", nil); !errors.Is(err, ErrDisallowedURL) {
		t.Fatalf("ssrfDialer(false).Control([::1]:8080) = %v, want ErrDisallowedURL", err)
	}
	if err := ssrfDialer(true).Control("tcp6", "[::1]:8080", nil); err != nil {
		t.Fatalf("ssrfDialer(true).Control([::1]:8080) = %v, want nil", err)
	}
}
