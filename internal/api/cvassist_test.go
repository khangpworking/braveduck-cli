package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/cvassist"
	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/service"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// AI Tailor CV HTTP tests (T01/T02/T08/T09): synthetic board, fake
// provider, loopback only.

func aiTestServer(t *testing.T, fake *cvassist.FakeProvider) (*httptest.Server, int64, cvdoc.Document) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	svc := service.New(st)
	svc.SetDataDir(t.TempDir())
	if fake != nil {
		svc.SetCVAssistProvider(fake, "")
	}
	ts := httptest.NewServer(Handler(st, svc, testToken))
	t.Cleanup(func() { ts.Close(); st.Close() })
	ctx := context.Background()
	id, err := st.Add(ctx, jobs.Job{Title: "Automation Engineer", Company: "Example Co",
		FullJD: "Experience with n8n\nAWS preferred"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	doc := cvdoc.Blank()
	doc.Basics.Name = "Synthetic Person"
	doc.Basics.Headline = "Automation Engineer"
	doc.Basics.Summary = "Builds n8n workflows"
	doc.Sections[0].Items = []cvdoc.Item{{ID: "exp-1", Title: "Engineer",
		Subtitle: "Example Co", Visible: true,
		Bullets: []string{"Built 3 n8n workflows for marketing."}}}
	if _, err := svc.SaveMasterCV(ctx, doc, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveJobCVDraft(ctx, id, doc, 0); err != nil {
		t.Fatal(err)
	}
	return ts, id, doc
}

func previewBody(doc cvdoc.Document) string {
	raw, _ := json.Marshal(map[string]any{
		"action": "tailor", "language": "preserve", "source": "job_draft",
		"document": doc, "revision": 1,
	})
	return string(raw)
}

func TestCVAssistAPI(t *testing.T) {
	fake := &cvassist.FakeProvider{}
	ts, id, doc := aiTestServer(t, fake)

	// Unauthenticated: no disclosure, no dispatch.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/cv/ai/capabilities", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated = %d", resp.StatusCode)
	}

	resp = do(t, http.MethodGet, ts.URL+"/api/cv/ai/capabilities", "")
	var caps service.CVAssistCapabilities
	if err := json.NewDecoder(resp.Body).Decode(&caps); err != nil {
		t.Fatal(err)
	}
	if !caps.Enabled || caps.Model != cvassist.DefaultModel || caps.Remaining != 20 {
		t.Fatalf("caps = %+v", caps)
	}
	if !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
		t.Fatal("capabilities not private/no-store")
	}

	// Preview: zero provider calls, exact outgoing items.
	resp = do(t, http.MethodPost, fmt.Sprintf("%s/api/jobs/%d/cv/ai/preview", ts.URL, id), previewBody(doc))
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("preview = %d %s", resp.StatusCode, body)
	}
	if fake.Calls != 0 {
		t.Fatal("preview dispatched")
	}
	var preview service.CVAssistPreview
	if err := json.Unmarshal(body, &preview); err != nil {
		t.Fatal(err)
	}
	if preview.PreviewID == "" || len(preview.Items) == 0 {
		t.Fatalf("preview = %+v", preview)
	}
	if strings.Contains(string(body), "Synthetic Person") {
		t.Fatal("preview leaks name")
	}

	// Unconfirmed suggest is refused without dispatch.
	resp = do(t, http.MethodPost, fmt.Sprintf("%s/api/jobs/%d/cv/ai/suggest", ts.URL, id),
		fmt.Sprintf(`{"preview_id":%q,"confirmed":false}`, preview.PreviewID))
	resp.Body.Close()
	if resp.StatusCode != 400 || fake.Calls != 0 {
		t.Fatalf("unconfirmed = %d calls=%d", resp.StatusCode, fake.Calls)
	}

	// Confirmed suggest: one dispatch, fake requirements mapped.
	resp = do(t, http.MethodPost, fmt.Sprintf("%s/api/jobs/%d/cv/ai/suggest", ts.URL, id),
		fmt.Sprintf(`{"preview_id":%q,"confirmed":true}`, preview.PreviewID))
	body, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("suggest = %d %s", resp.StatusCode, body)
	}
	var out service.CVAssistResult
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if fake.Calls != 1 || len(out.Requirements) != 2 {
		t.Fatalf("calls=%d requirements=%+v", fake.Calls, out.Requirements)
	}
	if out.Requirements[0].Status != "supported" || out.Requirements[1].Status != "unverified" {
		t.Fatalf("requirements = %+v", out.Requirements)
	}

	// Master preview route works without a job.
	masterBody, _ := json.Marshal(map[string]any{
		"action": "review", "language": "vi", "source": "master",
		"document": doc, "revision": 1,
	})
	resp = do(t, http.MethodPost, ts.URL+"/api/cv/master/ai/preview", string(masterBody))
	body, _ = io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("master preview = %d %s", resp.StatusCode, body)
	}

	// Oversized board request: 413, no dispatch.
	big := `{"action":"tailor","language":"en","source":"job_draft","document":` +
		string(mustJSON(doc)) + `,"revision":1,"selection":["` + strings.Repeat("x", 1<<20) + `"]}`
	resp = do(t, http.MethodPost, fmt.Sprintf("%s/api/jobs/%d/cv/ai/preview", ts.URL, id), big)
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized = %d, want 413", resp.StatusCode)
	}
	// Unknown fields (caller instructions/model) are refused.
	resp = do(t, http.MethodPost, fmt.Sprintf("%s/api/jobs/%d/cv/ai/preview", ts.URL, id),
		`{"action":"tailor","language":"en","source":"job_draft","model":"other","document":`+
			string(mustJSON(doc))+`,"revision":1}`)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("unknown field = %d, want 400", resp.StatusCode)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestCVAssistAPIDisabled(t *testing.T) {
	ts, id, doc := aiTestServer(t, nil)
	resp := do(t, http.MethodPost, fmt.Sprintf("%s/api/jobs/%d/cv/ai/preview", ts.URL, id), previewBody(doc))
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 503 || !strings.Contains(string(body), `"code":"disabled"`) {
		t.Fatalf("disabled preview = %d %s", resp.StatusCode, body)
	}
	resp = do(t, http.MethodGet, ts.URL+"/api/cv/ai/capabilities", "")
	var caps service.CVAssistCapabilities
	_ = json.NewDecoder(resp.Body).Decode(&caps)
	if caps.Enabled {
		t.Fatal("disabled board reports enabled")
	}
}
