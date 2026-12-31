package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Gmail connect + preview (owner, local only). R-DOC05 today: braveduck
// MUST never send an application email, so this file deliberately has no
// send path at all — no Gmail send endpoint is called, no route, CLI
// command, MCP tool, cron or agent can send. What exists: connecting the
// owner's own Gmail over OAuth Desktop (loopback + PKCE) from the CLI,
// a sealed refresh token per board, status/disconnect, and a read-only
// preview of exactly what would be sent. Sending stays with the user's
// own mail app (mailto) until the owner approves a rule change.

// Gmail OAuth client credentials come from the environment, like the Maps
// Embed key: the owner's own Google Cloud Desktop client, never hardcoded,
// never logged, never stored.
const (
	GmailClientIDEnv     = "BRAVEDUCK_GMAIL_CLIENT_ID"
	GmailClientSecretEnv = "BRAVEDUCK_GMAIL_CLIENT_SECRET"
)

// GmailSendScope is the only scope ever requested.
const GmailSendScope = "https://www.googleapis.com/auth/gmail.send"

// OAuth endpoints; vars so tests point them at a fake server.
var (
	gmailAuthURL   = "https://accounts.google.com/o/oauth2/v2/auth"
	gmailTokenURL  = "https://oauth2.googleapis.com/token"
	gmailRevokeURL = "https://oauth2.googleapis.com/revoke"
)

// gmailHTTPClient is swapped in tests; the timeout bounds token/revoke
// calls so a hung endpoint can't wedge the CLI.
var gmailHTTPClient = &http.Client{Timeout: 30 * time.Second}

// gmailConnectTimeout bounds the whole wait for the loopback callback
// (ConnectGmail timeout <= 0 means this default).
const gmailConnectTimeout = 5 * time.Minute

// GmailStatus is what any face may see about the connection: never a token.
type GmailStatus struct {
	Configured  bool   `json:"configured"` // client id+secret present in env
	Connected   bool   `json:"connected"`
	Scope       string `json:"scope,omitempty"`
	ConnectedAt string `json:"connected_at,omitempty"`
	// NeedsReconnect: a row exists but its sealed token no longer opens
	// (key changed / tampered), so the owner should connect again.
	NeedsReconnect bool `json:"needs_reconnect,omitempty"`
}

func gmailClientCreds() (id, secret string, ok bool) {
	id = strings.TrimSpace(os.Getenv(GmailClientIDEnv))
	secret = strings.TrimSpace(os.Getenv(GmailClientSecretEnv))
	return id, secret, id != "" && secret != ""
}

// gmailOwnerGate: Gmail connect/status/disconnect/preview are the owner's,
// on their own computer only (like assisted apply, R-APL06's reasoning).
func (s *Service) gmailOwnerGate() error {
	if !s.OnOwnComputer() {
		return ErrHosted
	}
	return nil
}

// gmailSealed is the plaintext inside the vault blob. It never leaves this
// package except to Google's revoke endpoint on disconnect.
type gmailSealed struct {
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	ObtainedAt   string `json:"obtained_at"`
}

const gmailVaultPlatform = "gmail"

// GmailStatus reports the connection state without touching the token
// beyond checking the sealed blob still opens.
func (s *Service) GmailStatus(ctx context.Context) (GmailStatus, error) {
	if err := s.gmailOwnerGate(); err != nil {
		return GmailStatus{}, err
	}
	_, _, configured := gmailClientCreds()
	st := GmailStatus{Configured: configured}
	c, err := s.st.GetGmailConnection(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.Scope, st.ConnectedAt = c.Scope, c.ConnectedAt
	if _, err := s.gmailUnseal(c); err != nil {
		st.NeedsReconnect = true
		return st, nil
	}
	st.Connected = true
	return st, nil
}

func (s *Service) gmailUnseal(c store.GmailConnection) (gmailSealed, error) {
	_, v, err := s.setup()
	if err != nil {
		return gmailSealed{}, err
	}
	plain, err := v.Open(gmailVaultPlatform, c.TokenEnc)
	if err != nil {
		return gmailSealed{}, err
	}
	var g gmailSealed
	if err := json.Unmarshal(plain, &g); err != nil || g.RefreshToken == "" {
		return gmailSealed{}, errors.New("gmail connection is unreadable — connect again")
	}
	return g, nil
}

// ConnectGmail runs the OAuth Desktop loopback flow: it listens on
// 127.0.0.1 with a random port, hands the consent URL to open (the CLI
// opens the browser and/or prints it), waits up to timeout for Google's
// redirect, checks state, exchanges the code with the PKCE verifier, and
// stores only the sealed refresh token. The access token is discarded.
func (s *Service) ConnectGmail(ctx context.Context, open func(url string) error, timeout time.Duration) (GmailStatus, error) {
	if err := s.gmailOwnerGate(); err != nil {
		return GmailStatus{}, err
	}
	clientID, clientSecret, ok := gmailClientCreds()
	if !ok {
		return GmailStatus{}, fmt.Errorf("%w: set %s and %s (your Google Cloud OAuth Desktop client) first — see docs/gmail-connect.md",
			ErrInvalid, GmailClientIDEnv, GmailClientSecretEnv)
	}
	if timeout <= 0 {
		timeout = gmailConnectTimeout
	}
	verifier, challenge, err := pkcePair()
	if err != nil {
		return GmailStatus{}, err
	}
	state, err := randomToken()
	if err != nil {
		return GmailStatus{}, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return GmailStatus{}, err
	}
	defer ln.Close()
	redirect := "http://" + ln.Addr().String() + "/oauth2/callback"

	type result struct {
		code string
		err  error
	}
	resCh := make(chan result, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth2/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		fail := func(msg string) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<p>Gmail connection failed. You can close this tab and try again in braveduck.</p>")
			select {
			case resCh <- result{err: fmt.Errorf("%w: %s", ErrInvalid, msg)}:
			default:
			}
		}
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			fail("state mismatch (possible CSRF) — connection refused")
			return
		}
		if e := q.Get("error"); e != "" {
			fail("Google refused: " + e)
			return
		}
		code := q.Get("code")
		if code == "" {
			fail("no authorization code in the redirect")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<p>Authorization received. Return to braveduck to finish the connection.</p>")
		select {
		case resCh <- result{code: code}:
		default:
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	auth := gmailAuthURL + "?" + url.Values{
		"client_id":             {clientID},
		"redirect_uri":          {redirect},
		"response_type":         {"code"},
		"scope":                 {GmailSendScope},
		"access_type":           {"offline"},
		"prompt":                {"consent"},
		"state":                 {state},
		"code_challenge":        {challenge},
		"code_challenge_method": {"S256"},
	}.Encode()
	if open != nil {
		if err := open(auth); err != nil {
			return GmailStatus{}, err
		}
	}

	var code string
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return GmailStatus{}, ctx.Err()
	case <-timer.C:
		return GmailStatus{}, fmt.Errorf("%w: timed out after %s waiting for Google's redirect — run braveduck gmail connect again", ErrInvalid, timeout)
	case res := <-resCh:
		if res.err != nil {
			return GmailStatus{}, res.err
		}
		code = res.code
	}

	tok, err := gmailExchangeCode(ctx, clientID, clientSecret, code, redirect, verifier)
	if err != nil {
		return GmailStatus{}, err
	}
	if tok.RefreshToken == "" {
		return GmailStatus{}, fmt.Errorf("%w: Google returned no refresh token — revoke braveduck in your Google account permissions and connect again", ErrInvalid)
	}
	scope := tok.Scope
	if scope == "" {
		scope = GmailSendScope
	}
	if !scopeHas(scope, GmailSendScope) {
		return GmailStatus{}, fmt.Errorf("%w: Google granted %q, not gmail.send — nothing was stored", ErrInvalid, scope)
	}
	now := s.now().UTC().Format(time.RFC3339)
	plain, _ := json.Marshal(gmailSealed{RefreshToken: tok.RefreshToken, Scope: scope, ObtainedAt: now})
	_, v, err := s.setup()
	if err != nil {
		return GmailStatus{}, err
	}
	enc, err := v.Seal(gmailVaultPlatform, plain)
	if err != nil {
		return GmailStatus{}, err
	}
	if err := s.st.SaveGmailConnection(ctx, store.GmailConnection{
		TokenEnc: enc, Scope: scope, ConnectedAt: now,
	}); err != nil {
		return GmailStatus{}, err
	}
	return s.GmailStatus(ctx)
}

type gmailTokenReply struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

func gmailExchangeCode(ctx context.Context, clientID, clientSecret, code, redirect, verifier string) (gmailTokenReply, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"code_verifier": {verifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gmailTokenURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return gmailTokenReply{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := gmailHTTPClient.Do(req)
	if err != nil {
		return gmailTokenReply{}, fmt.Errorf("talking to Google's token endpoint: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		// Google's error body can echo request fields; report only the
		// OAuth error code, never the body (it must not carry secrets
		// into logs or the terminal).
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return gmailTokenReply{}, fmt.Errorf("%w: Google's token endpoint refused the exchange (%s)", ErrInvalid, e.Error)
	}
	var tok gmailTokenReply
	if err := json.Unmarshal(body, &tok); err != nil {
		return gmailTokenReply{}, fmt.Errorf("reading Google's token reply: %w", err)
	}
	return tok, nil
}

// DisconnectGmail deletes the sealed token from this board and best-effort
// revokes it at Google. The local delete always happens, even when the
// revoke call fails or the blob no longer opens. Returns whether a
// connection existed and whether Google confirmed the revoke.
func (s *Service) DisconnectGmail(ctx context.Context) (existed, revoked bool, err error) {
	if err := s.gmailOwnerGate(); err != nil {
		return false, false, err
	}
	c, err := s.st.GetGmailConnection(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	if g, uerr := s.gmailUnseal(c); uerr == nil {
		revoked = gmailRevoke(ctx, g.RefreshToken)
	}
	deleted, err := s.st.DeleteGmailConnection(ctx)
	return deleted, revoked, err
}

func gmailRevoke(ctx context.Context, refreshToken string) bool {
	form := url.Values{"token": {refreshToken}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gmailRevokeURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := gmailHTTPClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode == http.StatusOK
}

func scopeHas(scope, want string) bool {
	for _, f := range strings.Fields(scope) {
		if f == want {
			return true
		}
	}
	return false
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// pkcePair returns an RFC 7636 verifier and its S256 challenge.
func pkcePair() (verifier, challenge string, err error) {
	verifier, err = randomToken()
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// --- preview (read-only; sending is not implemented, R-DOC05) ---

// GmailPreviewCV is the exact CV PDF a preview is bound to.
type GmailPreviewCV struct {
	Source  string `json:"source"` // "base" or "tailored"
	Name    string `json:"name"`
	Size    int    `json:"size"`
	SHA256  string `json:"sha256"`
	Version int    `json:"version,omitempty"` // tailored CV version
}

// GmailPreview is exactly what would be sent for a job's draft: recipient,
// subject, body and the CV PDF, bound by ContentHash. It is a review
// surface only — there is no send operation behind it.
type GmailPreview struct {
	JobID       int64          `json:"job_id"`
	To          string         `json:"to"`
	Subject     string         `json:"subject"`
	Body        string         `json:"body"`
	CV          GmailPreviewCV `json:"cv"`
	ContentHash string         `json:"content_hash"`
	Connected   bool           `json:"connected"`
}

// GmailPreviewFor builds the preview for job id. cvSource is "base",
// "tailored", or "" for the apply default (tailored when one exists, else
// base). The draft must exist and have a valid recipient.
func (s *Service) GmailPreviewFor(ctx context.Context, id int64, cvSource string) (GmailPreview, error) {
	if err := s.gmailOwnerGate(); err != nil {
		return GmailPreview{}, err
	}
	d, j, err := s.currentDraft(ctx, id)
	if err != nil {
		return GmailPreview{}, err
	}
	to := strings.TrimSpace(d.To)
	if to == "" {
		to = strings.TrimSpace(j.ContactEmail)
	}
	if _, err := mail.ParseAddress(to); err != nil {
		return GmailPreview{}, fmt.Errorf("%w: the draft has no valid recipient — add the company's email first", ErrInvalid)
	}
	if cvSource == "" {
		if j.CVVersion > 0 {
			cvSource = "tailored"
		} else {
			cvSource = "base"
		}
	}
	var pdf []byte
	var cv GmailPreviewCV
	switch cvSource {
	case "tailored":
		b, _, err := s.JobCVPDF(ctx, id, j.CVVersion)
		if err != nil {
			return GmailPreview{}, err
		}
		pdf = b
		cv = GmailPreviewCV{Source: "tailored", Version: j.CVVersion,
			Name: fmt.Sprintf("cv-job-%d-v%d.pdf", id, j.CVVersion)}
	case "base":
		b, name, err := s.baseCVPDF(ctx)
		if err != nil {
			return GmailPreview{}, err
		}
		pdf = b
		cv = GmailPreviewCV{Source: "base", Name: name}
	default:
		return GmailPreview{}, fmt.Errorf("%w: cv source must be \"base\" or \"tailored\"", ErrInvalid)
	}
	sum := sha256.Sum256(pdf)
	cv.Size = len(pdf)
	cv.SHA256 = hex.EncodeToString(sum[:])
	p := GmailPreview{
		JobID: id, To: to, Subject: d.Subject, Body: d.Body, CV: cv,
	}
	p.ContentHash = GmailContentHash(p)
	if st, err := s.GmailStatus(ctx); err == nil {
		p.Connected = st.Connected
	}
	return p, nil
}

// GmailContentHash binds a preview to its exact contents: any change to
// recipient, subject, body or the CV PDF bytes changes the hash, so a
// stale preview can never silently stand for different content.
func GmailContentHash(p GmailPreview) string {
	h := sha256.New()
	for _, f := range []string{p.To, p.Subject, p.Body, p.CV.Source, p.CV.Name, p.CV.SHA256} {
		h.Write([]byte(f))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// baseCVPDF is the uploaded base CV as PDF bytes + attachment name. A
// .docx base CV is refused here (the preview is the PDF that would be
// attached); the tailored CV or a PDF upload is the way.
func (s *Service) baseCVPDF(ctx context.Context) ([]byte, string, error) {
	cv, ok, err := s.BaseCV(ctx)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", fmt.Errorf("%w: upload your CV (📄 My CV) or tailor one for this job first", ErrInvalid)
	}
	if cv.Kind == "docx" {
		return nil, "", fmt.Errorf("%w: your uploaded CV is a .docx — the preview attaches a PDF, so tailor a CV for this job or upload a PDF", ErrInvalid)
	}
	path, err := s.baseCVFile(ctx)
	if err != nil {
		return nil, "", err
	}
	if path == "" {
		return nil, "", fmt.Errorf("%w: upload your CV (📄 My CV) or tailor one for this job first", ErrInvalid)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	return b, filepath.Base(path), nil
}
