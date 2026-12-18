package hosted

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/khangpworking/braveduck-cli/internal/service"
)

// An old payload (no scan_stats) must marshal byte-identically to the
// pre-upgrade struct, so its digest and receipt replay are unchanged.
func TestMuseOldPayloadDigestUnchanged(t *testing.T) {
	type legacyPost struct {
		PublishedAt time.Time `json:"published_at"`
		Permalink   string    `json:"permalink"`
		Text        string    `json:"text"`
	}
	type legacyBatch struct {
		Source    string `json:"source"`
		GroupID   string `json:"group_id"`
		GroupName string `json:"group_name"`
		BatchID   string `json:"batch_id"`
		DryRun    bool   `json:"dry_run"`
		Complete  bool   `json:"complete"`
		Reason    string `json:"reason,omitempty"`
		Window    struct {
			From time.Time `json:"from"`
			To   time.Time `json:"to"`
		} `json:"window"`
		Posts []legacyPost `json:"posts"`
	}
	raw, err := os.ReadFile("testdata/muse.json")
	if err != nil {
		t.Fatal(err)
	}
	var current museBatch
	if err := json.Unmarshal(raw, &current); err != nil {
		t.Fatal(err)
	}
	var legacy legacyBatch
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(current)
	b, _ := json.Marshal(legacy)
	if string(a) != string(b) || sha256.Sum256(a) != sha256.Sum256(b) {
		t.Fatalf("old payload digest changed:\n%s\n%s", a, b)
	}
	if strings.Contains(string(a), "scan_stats") {
		t.Fatal("scan_stats serialized when absent")
	}
	// The configured schema offers scan_stats optionally; the pilot schema
	// still rejects it (additionalProperties: false, no such property).
	var schema map[string]any
	if err := json.Unmarshal(museGroupsSchema, &schema); err != nil {
		t.Fatal(err)
	}
	props := schema["properties"].(map[string]any)
	if _, ok := props["scan_stats"]; !ok {
		t.Fatal("configured schema lacks scan_stats")
	}
	for _, req := range schema["required"].([]any) {
		if req == "scan_stats" {
			t.Fatal("scan_stats must stay optional for old clients")
		}
	}
	var pilot map[string]any
	if err := json.Unmarshal(museSchema, &pilot); err != nil {
		t.Fatal(err)
	}
	if _, ok := pilot["properties"].(map[string]any)["scan_stats"]; ok {
		t.Fatal("pilot schema changed")
	}
}

func TestMuseScanStatsOverHTTP(t *testing.T) {
	ctx := t.Context()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	key := "muse_" + strings.Repeat("d", 64)
	path := filepath.Join(t.TempDir(), "digest")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%x", sha256.Sum256([]byte(key)))), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alice", "bob"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	opts := Options{Dir: dir, UserHeader: "Remote-User", Secret: secret, Owner: "alice", MaxUsers: 2,
		MuseKeyHashFile: path, MuseLive: true, MuseConfig: true}
	s, err := New(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	owner := s.users["alice"]
	if _, err := owner.svc.SetLeadCheck(ctx, "facebook", false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := owner.svc.FollowGroup(ctx, "https://facebook.com/groups/123456789/"); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.svc.SetGroupStatus(ctx, "123456789", "Synthetic Group", service.FBPublic, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.st.AddKeywords(ctx, "search_queries", []string{"developer"}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	defer ts.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-muse", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + musePath, HTTPClient: &http.Client{Transport: withKey{key}}, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 2 {
		t.Fatalf("tools %+v %v", tools, err)
	}
	type obj = map[string]any
	call := func(name string, args obj, fail bool) obj {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError != fail {
			t.Fatalf("%s: %+v %v", name, res, err)
		}
		if fail {
			return nil
		}
		return res.StructuredContent.(obj)
	}
	cfg := call("get_facebook_config", obj{}, false)
	groups := cfg["groups"].([]any)
	if cfg["enabled"] != true || len(groups) != 1 || groups[0].(obj)["scan_mode"] != "full" {
		t.Fatalf("config %+v", cfg)
	}
	if _, ok := groups[0].(obj)["scan_from"]; ok {
		t.Fatal("scan_from present for a full scan")
	}

	load := func(name string) obj {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		var a obj
		if err := json.Unmarshal(raw, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	// Keep the live fixture within the current reporting slot on any test date.
	end := time.Now().In(time.FixedZone("ICT", 7*3600)).Truncate(time.Second)
	setWindow := func(a obj, to time.Time) {
		a["window"] = obj{"from": to.Add(-24 * time.Hour).Format(time.RFC3339), "to": to.Format(time.RFC3339)}
	}
	// Clock errors are definitive. A client following a generic retry
	// instruction could otherwise block later scans behind a bad batch.
	future := load("muse-scan-empty.json")
	setWindow(future, end.Add(24*time.Hour))
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "submit_facebook_results", Arguments: future})
	if err != nil || !result.IsError || len(result.Content) == 0 {
		t.Fatalf("expected clock error, got %+v %v", result, err)
	}
	detail, ok := result.Content[0].(*mcp.TextContent)
	if !ok || !strings.Contains(detail.Text, "clock") || strings.Contains(detail.Text, "retry unchanged") {
		t.Fatalf("expected actionable clock error, got %+v", result.Content[0])
	}
	// The corrected live delivery below reuses the rejected batch ID.
	// Dry run with scan_stats validates and changes nothing.
	empty := load("muse-scan-empty.json")
	setWindow(empty, end)
	dry := load("muse-scan-empty.json")
	dry["dry_run"] = true
	if r := call("submit_facebook_results", dry, false); r["dry_run"] != true || r["committed"] != nil {
		t.Fatalf("dry run %+v", r)
	}
	if _, ok, _ := owner.st.Setting(ctx, "muse.receipt.v1.example_20261218_1400_a_01"); ok {
		t.Fatal("dry run wrote a receipt")
	}
	if gs, _ := owner.svc.FBGroups(ctx); len(gs) != 1 || gs[0].Muse == nil || gs[0].Muse.State != "never_reported" {
		t.Fatalf("dry run changed status: %+v", gs)
	}
	// Live quiet scan, then an identical replay.
	first := call("submit_facebook_results", empty, false)
	if first["committed"] != true || first["imported"] != float64(0) {
		t.Fatalf("empty live %+v", first)
	}
	if again := call("submit_facebook_results", empty, false); !reflect.DeepEqual(again, first) {
		t.Fatalf("replay %+v vs %+v", again, first)
	}
	if gs, _ := owner.svc.FBGroups(ctx); gs[0].Muse.State != "all_seen" || *gs[0].Muse.Discovered != 12 {
		t.Fatalf("status after quiet scan: %+v", gs[0].Muse)
	}
	// Invalid totals and unknown scan_stats fields are rejected.
	bad := load("muse-scan-part.json")
	bad["scan_stats"].(obj)["already_seen"] = float64(5)
	call("submit_facebook_results", bad, true)
	bad2 := load("muse-scan-part.json")
	bad2["scan_stats"].(obj)["author"] = "x"
	call("submit_facebook_results", bad2, true)
	// The valid part fixture imports once; replay is identical.
	partArgs := load("muse-scan-part.json")
	setWindow(partArgs, end)
	partArgs["posts"].([]any)[0].(obj)["published_at"] = end.Add(-10 * time.Minute).Format(time.RFC3339)
	r := call("submit_facebook_results", partArgs, false)
	if r["committed"] != true || r["imported"] != float64(1) {
		t.Fatalf("part %+v", r)
	}
	if again := call("submit_facebook_results", partArgs, false); !reflect.DeepEqual(again, r) {
		t.Fatal("part replay changed")
	}
	// A filtered post exposes only a stable category. It can be reconsidered later.
	excluded := load("muse-scan-part.json")
	setWindow(excluded, end)
	excluded["batch_id"] = "excluded_batch_01"
	excluded["scan_stats"].(obj)["scan_id"] = "excluded_scan_01"
	post := excluded["posts"].([]any)[0].(obj)
	post["published_at"] = end.Add(-time.Minute).Format(time.RFC3339)
	post["permalink"] = "https://www.facebook.com/groups/123456789/posts/9002/"
	post["text"] = "Tuyển kế toán"
	response := call("submit_facebook_results", excluded, false)
	item := response["results"].([]any)[0].(obj)
	if item["status"] != "filtered" || item["mark_seen"] != false || item["filter_reason"] != "no_search_match" {
		t.Fatalf("filtered outcome %+v", item)
	}
	if replay := call("submit_facebook_results", excluded, false); !reflect.DeepEqual(response, replay) {
		t.Fatal("replay changed filter reason")
	}
	if jobs, _ := owner.svc.ListJobs(ctx, service.ListFilter{}); len(jobs) != 1 {
		t.Fatalf("jobs %d", len(jobs))
	}
	if jobs, _ := s.users["bob"].svc.ListJobs(ctx, service.ListFilter{}); len(jobs) != 0 {
		t.Fatal("other board changed")
	}
}
