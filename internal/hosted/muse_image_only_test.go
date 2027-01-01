package hosted

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/khangpworking/braveduck-cli/internal/service"
)

// The actual hosted submission path (MCP over HTTP, schema enforced by the
// SDK before the handler) accepts an image-only post: empty caption, fbcdn
// images, scanner-transcribed image_text. Dry run validates and writes
// nothing; the live synthetic delivery imports it onto the owner's board
// only, image_text and original image URLs intact.
func TestMuseHostedImageOnlyDryRunAndImport(t *testing.T) {
	ctx := t.Context()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	key := "muse_" + strings.Repeat("e", 64)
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

	end := time.Now().In(time.FixedZone("ICT", 7*3600)).Truncate(time.Second)
	imageText := "Tuyển Developer tại Đà Nẵng\nLương 20 triệu (synthetic poster)"
	args := map[string]any{
		"source":     "facebook_group",
		"group_id":   "123456789",
		"group_name": "Synthetic Group",
		"window": map[string]any{
			"from": end.Add(-24 * time.Hour).Format(time.RFC3339),
			"to":   end.Format(time.RFC3339),
		},
		"complete": true,
		"posts": []any{map[string]any{
			"published_at": end.Add(-10 * time.Minute).Format(time.RFC3339),
			"permalink":    "https://www.facebook.com/groups/123456789/posts/9101/",
			"text":         "",
			"images":       []any{"https://scontent.fhan2-5.fna.fbcdn.net/v/t39/poster_n.jpg?oh=synthetic"},
			"image_text":   imageText,
		}},
		"batch_id": "image_only_synthetic_01",
		"dry_run":  true,
		"scan_stats": map[string]any{
			"scan_id": "image_only_synthetic", "batch_index": 1, "batch_count": 1,
			"mode": "full", "discovered": 1, "recruitment": 1, "already_seen": 0, "page_requests": 1,
		},
	}
	call := func() map[string]any {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "submit_facebook_results", Arguments: args})
		if err != nil || res.IsError {
			t.Fatalf("submit_facebook_results: %+v %v", res, err)
		}
		return res.StructuredContent.(map[string]any)
	}

	dry := call()
	if dry["dry_run"] != true || dry["validated"] != float64(1) || dry["committed"] != nil {
		t.Fatalf("image-only dry run = %+v", dry)
	}
	if jobs, _ := owner.svc.ListJobs(ctx, service.ListFilter{}); len(jobs) != 0 {
		t.Fatalf("dry run wrote %d jobs", len(jobs))
	}

	args["dry_run"] = false
	live := call()
	if live["committed"] != true || live["imported"] != float64(1) {
		t.Fatalf("image-only live delivery = %+v", live)
	}
	jobs, _ := owner.svc.ListJobs(ctx, service.ListFilter{Query: "da nang"})
	if len(jobs) != 1 || jobs[0].ImageText != imageText ||
		len(jobs[0].Images) != 1 || !strings.Contains(jobs[0].Images[0], "fbcdn.net") {
		t.Fatalf("stored image-only job = %+v", jobs)
	}
	if other, _ := s.users["bob"].svc.ListJobs(ctx, service.ListFilter{}); len(other) != 0 {
		t.Fatal("image-only job leaked to another board")
	}
}
