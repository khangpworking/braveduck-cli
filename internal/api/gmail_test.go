package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/service"
)

// Gmail status/disconnect/preview exist; a send route must not (R-DOC05).
func TestGmailRoutesNoSend(t *testing.T) {
	ts, _ := newTestServer(t)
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

	// No send path, under any plausible name or method.
	for _, attempt := range []struct{ method, path string }{
		{http.MethodPost, "/api/gmail/send"},
		{http.MethodPost, "/api/jobs/1/gmail-send"},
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
