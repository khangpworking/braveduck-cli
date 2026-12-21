package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/service"
)

// Regression tests converted from the 2026-12-17 review scenarios
// (braveduck-cv-review-f03b22b), adjusted to the draft_revision and
// import-json contracts.

// Tab A reviewed draft revision 1; tab B autosaved revision 2 before A's
// commit arrived. A's commit is a 409 and consumes no version; committing
// the reviewed revision works, and retrying that commit after the draft
// was edited still returns the original version.
func TestCommitStaleDraftRevisionConflictAPI(t *testing.T) {
	ts, st := newTestServer(t)
	j, err := st.Add(context.Background(), jobs.Job{Title: "Go", Company: "Duck"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("%s/api/jobs/%d/cv", ts.URL, j)
	for rev, name := range []string{"Tab A", "Tab B"} {
		body := strings.Replace(builderDocJSON(name), `"revision":0`, fmt.Sprintf(`"revision":%d`, rev), 1)
		if resp := do(t, http.MethodPut, base+"/draft", body); resp.StatusCode != 200 {
			t.Fatalf("draft save %s = %d", name, resp.StatusCode)
		}
	}
	resp := do(t, http.MethodPost, base+"/commit",
		`{"expected_current":0,"draft_revision":1,"request_id":"commit-tab-a"}`)
	if resp.StatusCode != http.StatusConflict {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("tab A commit after B autosave = %d %s, want 409", resp.StatusCode, body)
	}
	resp = do(t, http.MethodGet, base+"/versions", "")
	var versions []service.CVVersionInfo
	json.NewDecoder(resp.Body).Decode(&versions)
	if len(versions) != 0 {
		t.Fatalf("stale commit consumed a version: %+v", versions)
	}

	commit := `{"expected_current":0,"draft_revision":2,"request_id":"commit-tab-b"}`
	resp = do(t, http.MethodPost, base+"/commit", commit)
	var reply CVCommitReply
	json.NewDecoder(resp.Body).Decode(&reply)
	if resp.StatusCode != 200 || reply.Version != 1 {
		t.Fatalf("commit of reviewed revision = %d %+v", resp.StatusCode, reply)
	}
	resp = do(t, http.MethodGet, base+"/versions/1", "")
	var ver CVVersionReply
	json.NewDecoder(resp.Body).Decode(&ver)
	if ver.Document.Basics.Name != "Tab B" {
		t.Fatalf("v1 = %q, want the reviewed Tab B draft", ver.Document.Basics.Name)
	}

	// The response was lost and the draft has since been blanked; the
	// retry with the same request ID still returns the original result.
	raw, _ := json.Marshal(map[string]any{"document": cvdoc.Blank(), "revision": 2})
	if resp := do(t, http.MethodPut, base+"/draft", string(raw)); resp.StatusCode != 200 {
		t.Fatalf("blank draft save = %d", resp.StatusCode)
	}
	resp = do(t, http.MethodPost, base+"/commit", commit)
	json.NewDecoder(resp.Body).Decode(&reply)
	if resp.StatusCode != 200 || reply.Version != 1 {
		t.Fatalf("retry after draft edit = %d %+v, want original v1", resp.StatusCode, reply)
	}
	resp = do(t, http.MethodGet, base+"/versions", "")
	json.NewDecoder(resp.Body).Decode(&versions)
	if len(versions) != 1 {
		t.Fatalf("retry consumed another version: %+v", versions)
	}
}

// Exported JSON re-imports through /api/cv/import-json with content,
// section order, hidden flags and presentation intact. A wrong schema
// version or invalid file is a 400 and changes no state: the endpoint
// never writes the draft or master.
func TestImportCVJSONRoundTripAndRejections(t *testing.T) {
	ts, _ := newTestServer(t)

	// Existing saved work that imports must never touch.
	if resp := do(t, http.MethodPut, ts.URL+"/api/cv/master", builderDocJSON("Keeper")); resp.StatusCode != 200 {
		t.Fatalf("master put = %d", resp.StatusCode)
	}

	doc := cvdoc.Blank()
	doc.Basics = cvdoc.Basics{
		Name: "Nguyễn Văn A", Headline: "Backend Engineer", Email: "a@example.com",
		Phone: "0900 000 000", Location: "Hà Nội", Website: "https://example.com/a",
		Summary: "Go and SQLite.",
	}
	// Non-default order: skills first, experience second; a hidden section
	// and a hidden item ride along.
	skills := doc.Sections[2]
	skills.Items = []cvdoc.Item{{
		ID: "sk-1", Title: "Go, SQLite", Visible: true, Bullets: []string{},
	}}
	exp := doc.Sections[0]
	exp.Items = []cvdoc.Item{
		{ID: "exp-1", Title: "Backend Engineer", Subtitle: "Duck Co", Start: "2021",
			Current: true, Visible: true, Bullets: []string{"Built Go services", "Shipped SQLite"}},
		{ID: "exp-hidden", Title: "Old Role", Visible: false, Bullets: []string{"hidden bullet"}},
	}
	hidden := doc.Sections[3]
	hidden.Visible = false
	hidden.Items = []cvdoc.Item{{
		ID: "proj-1", Title: "Side Project", Visible: true, Bullets: []string{},
	}}
	doc.Sections = []cvdoc.Section{skills, exp, hidden, doc.Sections[1], doc.Sections[4], doc.Sections[5]}
	doc.Presentation = cvdoc.Presentation{
		Template: "compact", Font: "serif", FontSize: 11, Spacing: 1.3, Margin: 14, Accent: "#123abc",
	}

	raw, _ := json.Marshal(map[string]any{"document": doc, "format": "json"})
	resp := do(t, http.MethodPost, ts.URL+"/api/cv/export", string(raw))
	exported, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("export = %d %s", resp.StatusCode, exported)
	}
	body, _ := json.Marshal(map[string]string{"text": string(exported)})
	resp = do(t, http.MethodPost, ts.URL+"/api/cv/import-json", string(body))
	var imported CVImportReply
	json.NewDecoder(resp.Body).Decode(&imported)
	if resp.StatusCode != 200 {
		t.Fatalf("import-json = %d", resp.StatusCode)
	}
	if !reflect.DeepEqual(imported.Document, doc) {
		t.Fatalf("round trip changed the document:\n got %+v\nwant %+v", imported.Document, doc)
	}

	for name, text := range map[string]string{
		"wrong schema version": strings.Replace(string(exported), `"schema_version": 1`, `"schema_version": 99`, 1),
		"not json":             "Nguyễn Văn A, backend engineer",
		"trailing data":        string(exported) + " {}",
		"unknown field":        strings.Replace(string(exported), "{", `{"bogus": 1,`, 1),
		"empty":                "",
	} {
		body, _ := json.Marshal(map[string]string{"text": text})
		if resp := do(t, http.MethodPost, ts.URL+"/api/cv/import-json", string(body)); resp.StatusCode != 400 {
			t.Errorf("%s: import-json = %d, want 400", name, resp.StatusCode)
		}
	}

	// Neither the good import nor the rejected ones wrote anything.
	resp = do(t, http.MethodGet, ts.URL+"/api/cv/master", "")
	var state service.CVDocState
	json.NewDecoder(resp.Body).Decode(&state)
	if !state.Exists || state.Revision != 1 || state.Document.Basics.Name != "Keeper" {
		t.Fatalf("master after imports = %+v, want untouched Keeper rev 1", state)
	}
}

// The commit reply carries the exact snapshot, the current version and
// the replayed flag, so the board can judge the difference warning from
// the server's version — a lost-response retry after further edits (and
// after a newer commit) still reports the originally frozen content.
func TestCommitReplyCarriesSnapshotAndReplay(t *testing.T) {
	ts, st := newTestServer(t)
	j, err := st.Add(context.Background(), jobs.Job{Title: "Go", Company: "Duck"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf("%s/api/jobs/%d/cv", ts.URL, j)
	save := func(rev int, name string) {
		body := strings.Replace(builderDocJSON(name), `"revision":0`, fmt.Sprintf(`"revision":%d`, rev), 1)
		if resp := do(t, http.MethodPut, base+"/draft", body); resp.StatusCode != 200 {
			t.Fatalf("draft save %s = %d", name, resp.StatusCode)
		}
	}
	commit := func(body string) CVCommitReply {
		resp := do(t, http.MethodPost, base+"/commit", body)
		var reply CVCommitReply
		json.NewDecoder(resp.Body).Decode(&reply)
		if resp.StatusCode != 200 {
			t.Fatalf("commit %s = %d %+v", body, resp.StatusCode, reply)
		}
		return reply
	}
	save(0, "Alpha")
	reply := commit(`{"expected_current":0,"draft_revision":1,"request_id":"req-alpha"}`)
	if reply.Version != 1 || reply.CurrentVersion != 1 || reply.Replayed ||
		reply.Document.Basics.Name != "Alpha" {
		t.Fatalf("commit reply = %+v", reply)
	}
	save(1, "Beta")
	reply = commit(`{"expected_current":1,"draft_revision":2,"request_id":"req-beta"}`)
	if reply.Version != 2 || reply.CurrentVersion != 2 || reply.Replayed ||
		reply.Document.Basics.Name != "Beta" {
		t.Fatalf("second commit reply = %+v", reply)
	}
	// Lost-response retry of the first commit: original snapshot, newer
	// current version, replayed — no duplicate version.
	reply = commit(`{"expected_current":0,"draft_revision":1,"request_id":"req-alpha"}`)
	if reply.Version != 1 || reply.CurrentVersion != 2 || !reply.Replayed ||
		reply.Document.Basics.Name != "Alpha" {
		t.Fatalf("replay reply = v%d current=v%d replayed=%v doc=%q",
			reply.Version, reply.CurrentVersion, reply.Replayed, reply.Document.Basics.Name)
	}
}
