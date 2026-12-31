package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/vault"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

func gmailSvc(t *testing.T) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "board.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := New(st)
	s.SetDataDir(dir)
	if err := os.WriteFile(filepath.Join(dir, "profile.md"),
		[]byte("# About me\nBackend engineer, five years of Go.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	origVault := openVault
	openVault = vault.OpenFile
	t.Cleanup(func() { openVault = origVault })
	t.Setenv("BRAVEDUCK_GMAIL_CLIENT_FILE", "")
	t.Setenv(GmailClientIDEnv, "test-client-id")
	t.Setenv(GmailClientSecretEnv, "test-client-secret")
	return s, dir
}

// fakeGoogle is a token+revoke endpoint that checks the PKCE verifier
// against the challenge the test captured from the consent URL.
type fakeGoogle struct {
	srv       *httptest.Server
	challenge string
	revoked   string
	scope     string
	sentRaw   []byte
	sendCount int
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	t.Helper()
	f := &fakeGoogle{scope: GmailSendScope}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") == "refresh_token" {
			if r.Form.Get("refresh_token") != "fake-refresh-token" {
				http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"fake-send-access","scope":"https://www.googleapis.com/auth/gmail.send","token_type":"Bearer","expires_in":3600}`)
			return
		}
		if r.Form.Get("grant_type") != "authorization_code" ||
			r.Form.Get("code") != "fake-code" ||
			r.Form.Get("client_id") != "test-client-id" {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != f.challenge {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":"fake-access","refresh_token":"fake-refresh-token","scope":%q,"token_type":"Bearer","expires_in":3600}`, f.scope)
	})
	mux.HandleFunc("/revoke", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.revoked = r.Form.Get("token")
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/send", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-send-access" {
			http.Error(w, `{"error":{"message":"unauthorized"}}`, http.StatusUnauthorized)
			return
		}
		var body struct {
			Raw string `json:"raw"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
			http.Error(w, `{"error":{"message":"bad body"}}`, http.StatusBadRequest)
			return
		}
		raw, err := base64.RawURLEncoding.DecodeString(body.Raw)
		if err != nil {
			http.Error(w, `{"error":{"message":"bad raw"}}`, http.StatusBadRequest)
			return
		}
		f.sentRaw = raw
		f.sendCount++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"fake-message-1","threadId":"fake-thread"}`)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	origToken, origRevoke, origSend := gmailTokenURL, gmailRevokeURL, gmailSendURL
	gmailTokenURL, gmailRevokeURL, gmailSendURL = f.srv.URL+"/token", f.srv.URL+"/revoke", f.srv.URL+"/send"
	t.Cleanup(func() { gmailTokenURL, gmailRevokeURL, gmailSendURL = origToken, origRevoke, origSend })
	return f
}

// driveCallback plays Google's redirect: it reads the consent URL the
// service produced, then GETs the loopback callback like the browser would.
func driveCallback(t *testing.T, f *fakeGoogle, mutate func(q url.Values)) func(string) error {
	t.Helper()
	return func(authURL string) error {
		u, err := url.Parse(authURL)
		if err != nil {
			return err
		}
		q := u.Query()
		if q.Get("scope") != GmailSendScope || q.Get("code_challenge_method") != "S256" ||
			q.Get("response_type") != "code" || q.Get("access_type") != "offline" {
			return fmt.Errorf("consent URL missing scope/PKCE/offline: %s", authURL)
		}
		f.challenge = q.Get("code_challenge")
		cb, err := url.Parse(q.Get("redirect_uri"))
		if err != nil {
			return err
		}
		if cb.Hostname() != "127.0.0.1" {
			return fmt.Errorf("redirect is not loopback: %s", cb)
		}
		cq := url.Values{"code": {"fake-code"}, "state": {q.Get("state")}}
		if mutate != nil {
			mutate(cq)
		}
		cb.RawQuery = cq.Encode()
		go func() {
			resp, err := http.Get(cb.String())
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
}

func TestGmailConnectStatusDisconnect(t *testing.T) {
	s, _ := gmailSvc(t)
	f := newFakeGoogle(t)
	ctx := context.Background()

	st, err := s.GmailStatus(ctx)
	if err != nil || st.Connected || !st.Configured {
		t.Fatalf("before connect: %+v, %v", st, err)
	}
	st, err = s.ConnectGmail(ctx, driveCallback(t, f, nil), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Connected || st.Scope != GmailSendScope || st.ConnectedAt == "" {
		t.Fatalf("after connect: %+v", st)
	}
	// The sealed blob in the DB must not contain the token in clear.
	c, err := s.st.GetGmailConnection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(c.TokenEnc), "fake-refresh-token") {
		t.Fatal("refresh token stored in clear")
	}
	// Status JSON never carries a token.
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), "fake-refresh") || strings.Contains(string(raw), "fake-access") {
		t.Fatalf("status leaks a token: %s", raw)
	}

	existed, revoked, err := s.DisconnectGmail(ctx)
	if err != nil || !existed || !revoked {
		t.Fatalf("disconnect: %v %v %v", existed, revoked, err)
	}
	if f.revoked != "fake-refresh-token" {
		t.Fatalf("revoke got %q", f.revoked)
	}
	st, _ = s.GmailStatus(ctx)
	if st.Connected {
		t.Fatalf("still connected after disconnect: %+v", st)
	}
	if existed, _, _ := s.DisconnectGmail(ctx); existed {
		t.Fatal("second disconnect should report nothing existed")
	}
}

func TestGmailConnectRejectsBadStateAndTimesOut(t *testing.T) {
	s, _ := gmailSvc(t)
	f := newFakeGoogle(t)
	ctx := context.Background()

	_, err := s.ConnectGmail(ctx, driveCallback(t, f, func(q url.Values) {
		q.Set("state", "forged-state")
	}), 10*time.Second)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "state") {
		t.Fatalf("bad state: %v", err)
	}
	if st, _ := s.GmailStatus(ctx); st.Connected {
		t.Fatal("bad-state connect stored a token")
	}

	// Nobody completes consent: the flow must time out, not hang.
	_, err = s.ConnectGmail(ctx, func(string) error { return nil }, 150*time.Millisecond)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("timeout: %v", err)
	}

	// Unconfigured: no client credentials, no flow.
	t.Setenv(GmailClientIDEnv, "")
	if _, err := s.ConnectGmail(ctx, nil, time.Second); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unconfigured connect: %v", err)
	}
}

func TestGmailConnectWrongScopeStoresNothing(t *testing.T) {
	s, _ := gmailSvc(t)
	f := newFakeGoogle(t)
	f.scope = "https://www.googleapis.com/auth/gmail.readonly"
	_, err := s.ConnectGmail(context.Background(), driveCallback(t, f, nil), 10*time.Second)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("wrong scope: %v", err)
	}
	if st, _ := s.GmailStatus(context.Background()); st.Connected {
		t.Fatal("wrong-scope token was stored")
	}
}

// Another board (its own DB + vault key) cannot open this board's token,
// and a hosted non-owner is refused outright.
func TestGmailBoardIsolationAndHostedGate(t *testing.T) {
	s, _ := gmailSvc(t)
	f := newFakeGoogle(t)
	ctx := context.Background()
	if _, err := s.ConnectGmail(ctx, driveCallback(t, f, nil), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	c, err := s.st.GetGmailConnection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := gmailSvc(t)
	if err := other.st.SaveGmailConnection(ctx, c); err != nil {
		t.Fatal(err)
	}
	st, err := other.GmailStatus(ctx)
	if err != nil || st.Connected || !st.NeedsReconnect {
		t.Fatalf("other board status: %+v, %v", st, err)
	}

	s.SetHosted(HostedInfo{User: "someone-else", Owner: false})
	if _, err := s.GmailStatus(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hosted non-owner status: %v", err)
	}
	if _, err := s.ConnectGmail(ctx, nil, time.Second); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hosted non-owner connect: %v", err)
	}
	if _, _, err := s.DisconnectGmail(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("hosted non-owner disconnect: %v", err)
	}
}

func TestGmailPreviewBaseAndTailored(t *testing.T) {
	s, _ := gmailSvc(t)
	ctx := context.Background()
	orig := renderCVPDF
	renderCVPDF = func(_ context.Context, html string) ([]byte, error) { return []byte("%PDF-" + html), nil }
	t.Cleanup(func() { renderCVPDF = orig })

	j, err := s.AddJob(ctx, NewJob{Title: "Go Engineer", Company: "Duck Co", JD: "Go role"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitDraft(ctx, j.ID, Draft{
		To: "hr@duck.vn", Subject: "Ứng tuyển Go Engineer",
		Body: "Kính gửi Duck Co, tôi ứng tuyển vị trí Go Engineer.",
	}); err != nil {
		t.Fatal(err)
	}
	// No CV yet: preview refuses rather than inventing an attachment.
	if _, err := s.GmailPreviewFor(ctx, j.ID, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("preview without CV: %v", err)
	}
	if _, err := s.UploadCV(ctx, "cv.md", []byte("# Nguyen Van A\n\nBackend engineer, five years of Go and Postgres work."), true); err != nil {
		t.Fatal(err)
	}
	p, err := s.GmailPreviewFor(ctx, j.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.To != "hr@duck.vn" || p.Subject != "Ứng tuyển Go Engineer" ||
		!strings.Contains(p.Body, "Duck Co") || p.CV.Source != "base" ||
		p.CV.Name != "cv.pdf" || p.CV.Size == 0 || p.ContentHash == "" {
		t.Fatalf("base preview: %+v", p)
	}
	if p.ContentHash != GmailContentHash(p) {
		t.Fatal("content hash does not bind the preview")
	}

	cv := "# Nguyễn Văn A\n\n## Experience\n- Go and Postgres at Duck Co, five years of backend work"
	if _, err := s.SubmitCV(ctx, j.ID, cv); err != nil {
		t.Fatal(err)
	}
	p2, err := s.GmailPreviewFor(ctx, j.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if p2.CV.Source != "tailored" || p2.CV.Version != 1 ||
		p2.CV.SHA256 == p.CV.SHA256 || p2.ContentHash == p.ContentHash {
		t.Fatalf("tailored preview: %+v (base %+v)", p2, p)
	}
	// Explicit base still works after a tailored CV exists.
	p3, err := s.GmailPreviewFor(ctx, j.ID, "base")
	if err != nil || p3.CV.Source != "base" || p3.ContentHash != p.ContentHash {
		t.Fatalf("explicit base preview: %+v, %v", p3, err)
	}
	if _, err := s.GmailPreviewFor(ctx, j.ID, "bogus"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bogus cv source: %v", err)
	}
	// Editing the draft changes the hash: a stale preview can't pass.
	if _, err := s.SubmitDraft(ctx, j.ID, Draft{
		To: "hr@duck.vn", Subject: "Ứng tuyển Go Engineer",
		Body: "Kính gửi Duck Co, nội dung đã sửa đổi hoàn toàn khác.",
	}); err != nil {
		t.Fatal(err)
	}
	p4, err := s.GmailPreviewFor(ctx, j.ID, "base")
	if err != nil || p4.ContentHash == p.ContentHash {
		t.Fatalf("edited draft kept the old hash: %+v, %v", p4, err)
	}
}
