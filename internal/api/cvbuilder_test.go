package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/service"
)

func builderDocJSON(name string) string {
	d := cvdoc.Blank()
	d.Basics.Name = name
	d.Basics.Headline = "Backend engineer"
	d.Sections[0].Items = []cvdoc.Item{{
		ID: "job-1", Title: "Engineer", Subtitle: "Duck Co", Start: "2021", Current: true,
		Bullets: []string{"Built Go services"}, Visible: true,
	}}
	raw, _ := json.Marshal(map[string]any{"document": d, "revision": 0})
	return string(raw)
}

func TestCVBuilderAPI(t *testing.T) {
	ts, st := newTestServer(t)
	ctx := context.Background()
	j, err := st.Add(ctx, jobs.Job{Title: "Go Engineer", Company: "Duck Co", FullJD: "Go and Kubernetes"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	// Master: blank, save, stale conflict, private caching.
	resp := do(t, http.MethodGet, ts.URL+"/api/cv/master", "")
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
		t.Fatalf("master get = %d %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	var state service.CVDocState
	json.NewDecoder(resp.Body).Decode(&state)
	if state.Exists {
		t.Fatal("master should not exist yet")
	}
	resp = do(t, http.MethodPut, ts.URL+"/api/cv/master", builderDocJSON("Nguyễn Văn A"))
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("master put = %d %s", resp.StatusCode, body)
	}
	resp = do(t, http.MethodPut, ts.URL+"/api/cv/master", builderDocJSON("Other"))
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale master put = %d, want 409", resp.StatusCode)
	}
	// Unsupported schema version is rejected without touching saved work.
	bad := strings.Replace(builderDocJSON("X"), `"schema_version":1`, `"schema_version":99`, 1)
	if resp := do(t, http.MethodPut, ts.URL+"/api/cv/master", bad); resp.StatusCode != 400 {
		t.Fatalf("schema 99 = %d, want 400", resp.StatusCode)
	}
	// Malicious markup is escaped on the render path.
	var gotHTML string
	t.Cleanup(service.SwapPDFRenderer(func(_ context.Context, html string) ([]byte, error) {
		gotHTML = html
		return []byte("%PDF-fake"), nil
	}))
	resp = do(t, http.MethodPost, ts.URL+"/api/cv/preview.pdf", builderDocJSON("<script>alert(1)</script>"))
	if resp.StatusCode != 200 || strings.Contains(gotHTML, "<script>alert") {
		t.Fatalf("preview = %d, html has raw script: %v", resp.StatusCode, strings.Contains(gotHTML, "<script>alert"))
	}

	// Job draft seeded from master, save, commit, versions, PDF.
	base := fmt.Sprintf("%s/api/jobs/%d/cv", ts.URL, j)
	resp = do(t, http.MethodGet, base+"/draft?source=master", "")
	json.NewDecoder(resp.Body).Decode(&state)
	if state.Document.Basics.Name != "Nguyễn Văn A" {
		t.Fatalf("draft seed = %q", state.Document.Basics.Name)
	}
	raw, _ := json.Marshal(map[string]any{"document": state.Document, "revision": 0})
	if resp := do(t, http.MethodPut, base+"/draft", string(raw)); resp.StatusCode != 200 {
		t.Fatalf("draft put = %d", resp.StatusCode)
	}
	commit := `{"expected_current":0,"draft_revision":1,"request_id":"api-req-1"}`
	resp = do(t, http.MethodPost, base+"/commit", commit)
	var reply CVCommitReply
	json.NewDecoder(resp.Body).Decode(&reply)
	if resp.StatusCode != 200 || reply.Version != 1 {
		t.Fatalf("commit = %d %+v", resp.StatusCode, reply)
	}
	// Retry with the same request ID returns the same version.
	resp = do(t, http.MethodPost, base+"/commit", commit)
	json.NewDecoder(resp.Body).Decode(&reply)
	if reply.Version != 1 {
		t.Fatalf("commit retry version = %d", reply.Version)
	}
	resp = do(t, http.MethodGet, base+"/versions", "")
	var versions []service.CVVersionInfo
	json.NewDecoder(resp.Body).Decode(&versions)
	if len(versions) != 1 || !versions[0].Structured || !versions[0].Current {
		t.Fatalf("versions = %+v", versions)
	}
	resp = do(t, http.MethodGet, base+"/versions/1/pdf", "")
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("version pdf = %d", resp.StatusCode)
	}
	// Export round-trips.
	resp = do(t, http.MethodPost, ts.URL+"/api/cv/export",
		strings.Replace(builderDocJSON("Nguyễn Văn A"), `"revision":0`, `"format":"json"`, 1))
	body, _ := io.ReadAll(resp.Body)
	var exported cvdoc.Document
	if err := json.Unmarshal(body, &exported); err != nil || exported.Basics.Name != "Nguyễn Văn A" {
		t.Fatalf("export = %v %q", err, exported.Basics.Name)
	}
	// Import keeps unclassified text.
	resp = do(t, http.MethodPost, ts.URL+"/api/cv/import",
		`{"text":"# Trần B\n\nA paragraph nobody classified.\n\n## Skills\n- Go"}`)
	var imported CVImportReply
	json.NewDecoder(resp.Body).Decode(&imported)
	found := false
	for _, s := range imported.Document.Sections {
		for _, it := range s.Items {
			if strings.Contains(it.Summary, "nobody classified") {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("import dropped unclassified paragraph")
	}
	// Unauthenticated access is refused.
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/cv/master", nil)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated master = %d", resp2.StatusCode)
	}
}

// The HTTP payload cap is separate from the R-DOC04 character cap: an
// over-1MiB JSON body is refused before any document validation.
func TestCVBuilderPayloadCap(t *testing.T) {
	ts, _ := newTestServer(t)
	big := `{"text":"` + strings.Repeat("ế", 600_000) + `"}`
	if resp := do(t, http.MethodPost, ts.URL+"/api/cv/import", big); resp.StatusCode != 400 {
		t.Fatalf("oversized import payload = %d, want 400", resp.StatusCode)
	}
	// Import-uploaded with nothing uploaded is a clean 404.
	if resp := do(t, http.MethodPost, ts.URL+"/api/cv/import-uploaded", ""); resp.StatusCode != 404 {
		t.Fatalf("import-uploaded without upload = %d, want 404", resp.StatusCode)
	}
}
