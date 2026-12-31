package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/service"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// R-DOC11 permits only the authenticated per-job review route.
func TestGmailRoutesRequireReview(t *testing.T) {
	ts, _ := newTestServer(t)
	t.Setenv("BRAVEDUCK_GMAIL_CLIENT_FILE", "")
	t.Setenv(service.GmailClientIDEnv, "")
	t.Setenv(service.GmailClientSecretEnv, "")

	resp := do(t, http.MethodGet, ts.URL+"/api/gmail/status", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var st service.GmailStatus
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if st.Connected || st.Configured {
		t.Fatalf("status = %+v, want unconfigured + disconnected", st)
	}

	resp = do(t, http.MethodDelete, ts.URL+"/api/gmail/connection", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disconnect = %d", resp.StatusCode)
	}

	const path = "/api/jobs/1/gmail-send"
	for _, bad := range []string{"{}", "[]", `{"confirmed":true,"to":"x@y.example"}`, "{}{}"} {
		resp := do(t, http.MethodPost, ts.URL+path, bad)
		if resp.StatusCode != 400 || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("invalid confirmation accepted or cached", resp.StatusCode)
		}
	}
	unauth, err := http.Post(ts.URL+path, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer unauth.Body.Close()
	if unauth.StatusCode != 401 {
		t.Fatal("missing authorization", unauth.StatusCode)
	}
	// No other send or connect endpoints.
	for _, attempt := range []struct{ method, path string }{
		{http.MethodPost, "/api/gmail/send"},

		{http.MethodPost, "/api/jobs/1/send"},
		{http.MethodPost, "/api/jobs/1/draft/send"},
		{http.MethodPost, "/api/gmail/connect"},
	} {
		resp := do(t, attempt.method, ts.URL+attempt.path, "{}")
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == http.StatusOK {
			t.Fatalf("%s %s succeeded (%s) — a send/connect route must not exist",
				attempt.method, attempt.path, body)
		}
		if strings.Contains(string(body), "fake-refresh") {
			t.Fatalf("%s %s leaks a token", attempt.method, attempt.path)
		}
	}

	// Preview of a job with no draft is a clean 404, not a send.
	resp = do(t, http.MethodGet, ts.URL+"/api/jobs/999/gmail-preview", "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("preview missing job = %d, want 404", resp.StatusCode)
	}
}

func TestGmailPreviewDownloadAndHostedAccess(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := service.New(st)
	svc.SetDataDir(t.TempDir())
	svc.SetHosted(service.HostedInfo{Owner: true})
	j, err := svc.AddJob(ctx, service.NewJob{Title: "Developer", JD: "Go role"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.SubmitDraft(ctx, j.ID, service.Draft{To: "hr@example.org", Subject: "Application", Body: "I am applying for this Go developer role."})
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := os.ReadFile("../core/cvfile/testdata/cv-vi.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = svc.UploadCV(ctx, "Reviewed.pdf", pdf, true); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(Handler(st, svc, testToken))
	defer ts.Close()
	path := fmt.Sprintf("/api/jobs/%d/gmail-preview", j.ID)
	var p service.GmailPreview
	getJSON(t, ts.URL+path, &p)
	if p.Connected || p.PreviewKey == "" || p.CV.SHA256 != fmt.Sprintf("%x", sha256.Sum256(pdf)) {
		t.Fatal("review without OAuth failed")
	}
	for _, key := range []string{"wrong-key", p.PreviewKey} {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path+".pdf", nil)
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("X-Gmail-Review", key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("private review download failed")
		}
		if key == p.PreviewKey {
			if resp.StatusCode != 200 || !bytes.Equal(data, pdf) {
				t.Fatal("attachment differs from preview")
			}
		} else if resp.StatusCode != 409 || bytes.Equal(data, pdf) {
			t.Fatal("wrong key exposed the attachment")
		}
	}
	// A hosted guest cannot use these routes even with a valid board token.
	guest := service.New(st)
	guest.SetHosted(service.HostedInfo{User: "guest"})
	guestServer := httptest.NewServer(Handler(st, guest, testToken))
	defer guestServer.Close()
	for _, path := range []string{path, path + ".pdf", "/api/gmail/status"} {
		resp := do(t, "GET", guestServer.URL+path, "")
		if resp.StatusCode < 400 {
			t.Fatal("hosted guest access", path)
		}
	}
}
