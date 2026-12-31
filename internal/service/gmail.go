package service

import (
	"bytes"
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
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/mail"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Gmail delivery requires a separate owner confirmation under R-DOC11.

// Gmail OAuth client settings accept environment values or the path to a Desktop client JSON file.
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
	gmailSendURL   = "https://gmail.googleapis.com/gmail/v1/users/me/messages/send"
)

// gmailHTTPClient is swapped in tests; the timeout bounds token/revoke
// calls so a hung endpoint can't wedge the CLI.
var gmailHTTPClient = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// gmailConnectTimeout bounds the whole wait for the loopback callback
// (ConnectGmail timeout <= 0 means this default).
const gmailConnectTimeout = 5 * time.Minute

// GmailStatus is what any face may see about the connection: never a token.
type GmailStatus struct {
	Configured  bool   `json:"configured"` // OAuth desktop credentials available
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
	if id == "" && secret == "" {
		if path := os.Getenv("BRAVEDUCK_GMAIL_CLIENT_FILE"); path != "" {
			var cfg struct {
				Installed struct {
					ID     string `json:"client_id"`
					Secret string `json:"client_secret"`
				} `json:"installed"`
			}
			f, err := os.Open(path)
			if err != nil {
				return "", "", false
			}
			defer f.Close()
			if json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&cfg) != nil {
				return "", "", false
			}
			id, secret = strings.TrimSpace(cfg.Installed.ID), strings.TrimSpace(cfg.Installed.Secret)
		}
	}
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
	if g, err := s.gmailUnseal(c); err != nil || c.Scope != GmailSendScope || g.Scope != GmailSendScope {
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
			fail("Google declined the connection")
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
	if scope != GmailSendScope {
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

// GmailPreviewCV is the exact CV PDF a preview is bound to.
type GmailPreviewCV struct {
	Source  string `json:"source"` // "base" or "tailored"
	Name    string `json:"name"`
	Size    int    `json:"size"`
	SHA256  string `json:"sha256"`
	Version int    `json:"version,omitempty"` // tailored CV version
}

// GmailPreview is a single time-limited review of a draft and its PDF.
type GmailPreview struct {
	JobID       int64          `json:"job_id"`
	To          string         `json:"to"`
	Subject     string         `json:"subject"`
	Body        string         `json:"body"`
	CV          GmailPreviewCV `json:"cv"`
	ContentHash string         `json:"content_hash"`
	PreviewKey  string         `json:"preview_key"`
	Blocked     bool           `json:"blocked,omitempty"`
	Connected   bool           `json:"connected"`
}

// GmailPreviewFor builds the preview for job id. cvSource is "base",
// "tailored", or "" for the apply default (tailored when one exists, else
// base). The draft must exist and have a valid recipient.
func (s *Service) GmailPreviewFor(ctx context.Context, id int64, cvSource string) (GmailPreview, error) {
	if err := s.gmailOwnerGate(); err != nil {
		return GmailPreview{}, err
	}
	p, _, err := s.gmailPreviewAndPDF(ctx, id, cvSource)
	return p, err
}

func (s *Service) gmailPreviewAndPDF(ctx context.Context, id int64, cvSource string) (GmailPreview, []byte, error) {
	d, j, err := s.currentDraft(ctx, id)
	if err != nil {
		return GmailPreview{}, nil, err
	}
	to := strings.TrimSpace(d.To)
	if to == "" {
		to = strings.TrimSpace(j.ContactEmail)
	}
	addr, err := mail.ParseAddress(to)
	if err != nil || strings.ContainsAny(to+d.Subject, "\r\n") {
		return GmailPreview{}, nil, fmt.Errorf("%w: the draft has no valid recipient — add the company's email first", ErrInvalid)
	}
	if cvSource == "" {
		if j.CVVersion > 0 {
			cvSource = "tailored"
		} else {
			cvSource = "base"
		}
	}
	source, err := s.gmailSource(ctx, j, cvSource)
	if err != nil {
		return GmailPreview{}, nil, err
	}
	var pdf []byte
	var cv GmailPreviewCV
	switch cvSource {
	case "tailored":
		b, _, err := s.JobCVPDF(ctx, id, j.CVVersion)
		if err != nil {
			return GmailPreview{}, nil, err
		}
		pdf = b
		cv = GmailPreviewCV{Source: "tailored", Version: j.CVVersion,
			Name: fmt.Sprintf("cv-job-%d-v%d.pdf", id, j.CVVersion)}
	case "base":
		b, name, err := s.baseCVPDF(ctx)
		if err != nil {
			return GmailPreview{}, nil, err
		}
		pdf = b
		cv = GmailPreviewCV{Source: "base", Name: name}
	default:
		return GmailPreview{}, nil, fmt.Errorf("%w: cv source must be \"base\" or \"tailored\"", ErrInvalid)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF")) || len(pdf) > 10<<20 {
		return GmailPreview{}, nil, fmt.Errorf("%w: expected a PDF up to 10 MiB", ErrInvalid)
	}
	sum := sha256.Sum256(pdf)
	cv.Size = len(pdf)
	cv.SHA256 = hex.EncodeToString(sum[:])
	p := GmailPreview{
		JobID: id, To: addr.Address, Subject: d.Subject, Body: d.Body, CV: cv,
	}
	p.ContentHash = GmailContentHash(p)
	key, err := randomToken()
	if err != nil {
		return GmailPreview{}, nil, err
	}
	p.PreviewKey = key
	j2, err := s.GetJob(ctx, id)
	if err != nil {
		return GmailPreview{}, nil, err
	}
	after, err := s.gmailSource(ctx, j2, cvSource)
	if err != nil || after != source {
		return GmailPreview{}, nil, ErrGmailStale
	}
	p.Blocked, err = s.st.GmailBlocked(ctx, id, p.ContentHash)
	if err != nil {
		return GmailPreview{}, nil, err
	}
	c, err := s.st.GetGmailConnection(ctx)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return GmailPreview{}, nil, err
	}
	if _, _, configured := gmailClientCreds(); configured && !p.Blocked && c.Scope == GmailSendScope && jobs.IsOpen(j2.Status) && j2.DraftStatus == DraftReady {
		g, e := s.gmailUnseal(c)
		p.Connected = e == nil && g.Scope == GmailSendScope
	}
	s.rememberReview(gmailReview{preview: p, pdf: pdf, sender: sha256.Sum256(c.TokenEnc), source: source, expires: s.now().Add(10 * time.Minute)})
	return p, pdf, nil
}

// GmailContentHash binds a preview to its exact contents: any change to
// recipient, subject, body or the CV PDF bytes changes the hash, so a
// stale preview can never silently stand for different content.
func GmailContentHash(p GmailPreview) string {
	h := sha256.New()
	_ = json.NewEncoder(h).Encode([]any{p.JobID, p.To, p.Subject, p.Body, p.CV})
	return hex.EncodeToString(h.Sum(nil))
}

// GmailSendRequest is accepted only by the owner-facing board route. It binds
// the send to the exact preview and its one-time idempotency key.
type GmailSendRequest struct {
	Confirmed   bool   `json:"confirmed"`
	PreviewKey  string `json:"preview_key"`
	ContentHash string `json:"content_hash"`
	CVSource    string `json:"cv"`
}

type GmailSendReceipt struct {
	JobChanged bool   `json:"job_changed,omitempty"`
	PreviewKey string `json:"preview_key"`
	MessageID  string `json:"message_id"`
	SentAt     string `json:"sent_at"`
}

func gmailRefreshAccessToken(ctx context.Context, clientID, clientSecret, refresh string) (string, error) {
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID}, "client_secret": {clientSecret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gmailTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := gmailHTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("refreshing the Gmail connection: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: Gmail token refresh refused the request", ErrInvalid)
	}
	var tok gmailTokenReply
	if err := json.Unmarshal(body, &tok); err != nil || tok.AccessToken == "" || (tok.Scope != "" && tok.Scope != GmailSendScope) {
		return "", fmt.Errorf("%w: Gmail returned no access token", ErrInvalid)
	}
	return tok.AccessToken, nil
}

func gmailMIME(p GmailPreview, pdf []byte) ([]byte, error) {
	if strings.ContainsAny(p.To, "\r\n") || strings.ContainsAny(p.Subject, "\r\n") || strings.ContainsAny(p.CV.Name, "\r\n") {
		return nil, fmt.Errorf("%w: recipient or subject contains a line break", ErrInvalid)
	}
	addr, err := mail.ParseAddress(p.To)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid recipient", ErrInvalid)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	boundary := mw.Boundary()
	// Gmail supplies the authenticated account as the default sender.
	buf.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	buf.WriteString("To: " + addr.String() + "\r\n")
	buf.WriteString("Subject: " + mime.QEncoding.Encode("UTF-8", p.Subject) + "\r\n")
	buf.WriteString("MIME-Version: 1.0\r\n")
	buf.WriteString("Content-Type: multipart/mixed; boundary=\"" + boundary + "\"\r\n\r\n")
	textHeader := textproto.MIMEHeader{}
	textHeader.Set("Content-Type", "text/plain; charset=UTF-8")
	textHeader.Set("Content-Transfer-Encoding", "base64")
	part, err := mw.CreatePart(textHeader)
	if err != nil {
		return nil, err
	}
	if err = writeMIMEBase64(part, []byte(p.Body)); err != nil {
		return nil, err
	}
	attachHeader := textproto.MIMEHeader{}
	attachHeader.Set("Content-Type", "application/pdf")
	attachHeader.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": p.CV.Name}))
	attachHeader.Set("Content-Transfer-Encoding", "base64")
	part, err = mw.CreatePart(attachHeader)
	if err != nil {
		return nil, err
	}
	if err = writeMIMEBase64(part, pdf); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeMIMEBase64(w io.Writer, data []byte) error {
	// 57 bytes give one RFC 2045 line of 76 encoded characters.
	var line [78]byte
	for len(data) > 0 {
		n := min(57, len(data))
		base64.StdEncoding.Encode(line[:], data[:n])
		size := base64.StdEncoding.EncodedLen(n)
		data = data[n:]
		if len(data) > 0 {
			copy(line[size:], "\r\n")
			size += 2
		}
		if _, err := w.Write(line[:size]); err != nil {
			return err
		}
	}
	return nil
}

func gmailSendRaw(ctx context.Context, accessToken string, raw []byte) (messageID string, knownFailure bool, err error) {
	body, err := json.Marshal(map[string]string{"raw": base64.RawURLEncoding.EncodeToString(raw)})
	if err != nil {
		return "", true, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gmailSendURL, bytes.NewReader(body))
	if err != nil {
		return "", true, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := gmailHTTPClient.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("Gmail send outcome is unknown: %w", err)
	}
	defer resp.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408, fmt.Errorf("%w: Gmail refused the message (%d)", ErrInvalid, resp.StatusCode)
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(reply, &out); err != nil || strings.TrimSpace(out.ID) == "" {
		return "", false, fmt.Errorf("Gmail accepted an incomplete response; outcome is unknown")
	}
	return out.ID, false, nil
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
