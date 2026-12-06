package notify

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/scrape"
)

type disallowedURLError struct {
	reason string
}

func (e disallowedURLError) Error() string {
	if e.reason == "" {
		return "destination URL must be a public http(s) address"
	}
	return e.reason
}

func (e disallowedURLError) Is(target error) bool {
	return target == ErrDisallowedURL || target == scrape.ErrNonPublicURL
}

// ErrDisallowedURL is returned when an outbound URL or SMTP host violates the
// SSRF policy. It also matches scrape.ErrNonPublicURL via errors.Is.
var ErrDisallowedURL error = disallowedURLError{}

var (
	blockedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),       // "this network"
		netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT (RFC 6598)
		netip.MustParsePrefix("192.0.0.0/24"),    // IETF Protocol Assignments
		netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1 (Documentation)
		netip.MustParsePrefix("198.18.0.0/15"),   // Benchmarking
		netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2 (Documentation)
		netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3 (Documentation)
		netip.MustParsePrefix("240.0.0.0/4"),     // Reserved for future use
		netip.MustParsePrefix("::/96"),           // IPv4-compatible IPv6 (::1 handled by IsLoopback)
		netip.MustParsePrefix("::ffff:0:0:0/96"), // IPv4-translated IPv6 (RFC 2765)
		netip.MustParsePrefix("64:ff9b::/96"),    // NAT64 well-known prefix
		netip.MustParsePrefix("64:ff9b:1::/48"),  // NAT64 local-use prefix
		netip.MustParsePrefix("100::/64"),        // Discard-Only
		netip.MustParsePrefix("2001::/32"),       // Teredo
		netip.MustParsePrefix("2001:2::/48"),     // Benchmarking (IPv6)
		netip.MustParsePrefix("2001:10::/28"),    // Deprecated ORCHID (RFC 4843)
		netip.MustParsePrefix("2001:20::/28"),    // ORCHIDv2 (RFC 7343)
		netip.MustParsePrefix("2001:db8::/32"),   // Documentation (IPv6)
		netip.MustParsePrefix("2002::/16"),       // 6to4
		netip.MustParsePrefix("3fff::/20"),       // Documentation (RFC 9637)
		netip.MustParsePrefix("fec0::/10"),       // Deprecated IPv6 site-local (RFC 3879)
	}
	ipv4Broadcast = netip.AddrFrom4([4]byte{255, 255, 255, 255})
	lookupIP      = net.DefaultResolver.LookupNetIP
)

func isAllowedAddr(ip netip.Addr, allowLoopback bool) bool {
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsValid() || ip.IsUnspecified() {
		return false
	}
	if ip.IsLoopback() {
		return allowLoopback
	}
	if ip == ipv4Broadcast {
		return false
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return false
	}
	checkIP := ip.WithZone("")
	for _, p := range blockedPrefixes {
		if p.Contains(checkIP) {
			return false
		}
	}
	return true
}

func isLocalhostName(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return h == "localhost" || strings.HasSuffix(h, ".localhost")
}

func isNumericSegment(seg string) bool {
	if seg == "" {
		return false
	}
	if strings.HasPrefix(seg, "0x") || strings.HasPrefix(seg, "0X") {
		if len(seg) == 2 {
			return false
		}
		for i := 2; i < len(seg); i++ {
			if !isHexDigit(seg[i]) {
				return false
			}
		}
		return true
	}
	for i := 0; i < len(seg); i++ {
		if seg[i] < '0' || seg[i] > '9' {
			return false
		}
	}
	return true
}

func isNonCanonicalIPv4Literal(host string) bool {
	h := strings.TrimSuffix(host, ".")
	if h == "" {
		return false
	}
	parts := strings.Split(h, ".")
	if len(parts) > 4 {
		return false
	}
	for _, p := range parts {
		if !isNumericSegment(p) {
			return false
		}
	}
	return true
}

// ValidatePublicOrLocalURL checks that rawURL is an http(s) URL whose host
// resolves solely to allowed IP addresses under the active SSRF mode.
func ValidatePublicOrLocalURL(ctx context.Context, rawURL string, allowLoopback bool) error {
	if rawURL == "" || hasControlOrCRLF(rawURL) || strings.TrimSpace(rawURL) != rawURL {
		return ErrDisallowedURL
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ErrDisallowedURL
	}
	host := u.Hostname()
	if !allowLoopback && isLocalhostName(host) {
		return ErrDisallowedURL
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isAllowedAddr(ip, allowLoopback) {
			return ErrDisallowedURL
		}
		return nil
	}
	if isNonCanonicalIPv4Literal(host) {
		return ErrDisallowedURL
	}
	ips, err := lookupIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("can't resolve %s: %w", host, err)
	}
	if len(ips) == 0 {
		return ErrDisallowedURL
	}
	for _, ip := range ips {
		if !isAllowedAddr(ip, allowLoopback) {
			return ErrDisallowedURL
		}
	}
	return nil
}

// ValidateSMTPTarget checks that host and port are syntactically valid and
// resolve solely to allowed IP addresses under the active SSRF mode.
func ValidateSMTPTarget(ctx context.Context, host string, port int, allowLoopback bool) error {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" || trimmed != host || hasAnyWhitespace(trimmed) || hasControlOrCRLF(trimmed) {
		return disallowedURLError{reason: "invalid SMTP host"}
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid SMTP port %d", port)
	}
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		trimmed = strings.TrimSuffix(strings.TrimPrefix(trimmed, "["), "]")
	}
	if !allowLoopback && isLocalhostName(trimmed) {
		return ErrDisallowedURL
	}
	if ip, err := netip.ParseAddr(trimmed); err == nil {
		if !isAllowedAddr(ip, allowLoopback) {
			return ErrDisallowedURL
		}
		return nil
	}
	if isNonCanonicalIPv4Literal(trimmed) {
		return ErrDisallowedURL
	}
	ips, err := lookupIP(ctx, "ip", trimmed)
	if err != nil {
		return fmt.Errorf("can't resolve %s: %w", trimmed, err)
	}
	if len(ips) == 0 {
		return ErrDisallowedURL
	}
	for _, ip := range ips {
		if !isAllowedAddr(ip, allowLoopback) {
			return ErrDisallowedURL
		}
	}
	return nil
}

func ssrfDialer(allowLoopback bool) *net.Dialer {
	return &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !isAllowedAddr(ap.Addr(), allowLoopback) {
				return ErrDisallowedURL
			}
			return nil
		},
	}
}

func newHTTPClient(opts SendOptions) *http.Client {
	var client http.Client
	if opts.HTTPClient != nil {
		client = *opts.HTTPClient
		if client.Timeout == 0 {
			client.Timeout = defaultHTTPTimeout
		}
	} else {
		client = http.Client{
			Timeout: defaultHTTPTimeout,
			Transport: &http.Transport{
				DialContext:         ssrfDialer(opts.AllowLoopback).DialContext,
				TLSHandshakeTimeout: 10 * time.Second,
				MaxIdleConns:        10,
				IdleConnTimeout:     60 * time.Second,
			},
		}
	}
	prevRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("stopped after 5 redirects")
		}
		if len(via) > 0 && strings.EqualFold(via[len(via)-1].URL.Scheme, "https") && strings.EqualFold(req.URL.Scheme, "http") {
			return disallowedURLError{reason: "HTTPS to HTTP redirect downgrade is not allowed"}
		}
		if err := ValidatePublicOrLocalURL(req.Context(), req.URL.String(), opts.AllowLoopback); err != nil {
			return err
		}
		if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
			req.Header.Del("Authorization")
			req.Header.Del("X-Webhook-Secret")
			req.Header.Del("X-Webhook-Signature")
		}
		if prevRedirect != nil {
			return prevRedirect(req, via)
		}
		return nil
	}
	return &client
}
