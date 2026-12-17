package hosted

import (
	"context"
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

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/khangpworking/braveduck-cli/internal/service"
)

func musePilot(t *testing.T, viaAccess bool) (*Server, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TYPESAFE_API_KEY", "")
	dir := t.TempDir()
	key := "muse_" + strings.Repeat("a", 64)
	path := filepath.Join(t.TempDir(), "hash")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%x\n", sha256.Sum256([]byte(key)))), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	opts := Options{Owner: "Alice", Dir: dir, UserHeader: "Remote-User", Secret: secret, MaxUsers: 2, MuseKeyHashFile: path}
	if viaAccess {
		f := newFakeAccess(t)
		ctx = oidc.ClientContext(ctx, f.Client())
		opts.AccessTeam, opts.AccessAUD, opts.Secret, opts.UserHeader = f.URL, "board-aud", "", ""
	}
	s, err := New(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, key
}

func TestMuseIsolation(t *testing.T) {
	disabled := newServer(t, t.TempDir(), 1)
	if code, _ := do(t, disabled, "", secret, "GET", musePath, "", ""); code != 404 {
		t.Fatal(code)
	}
	s, key := musePilot(t, false)
	check := func(path, token string, want int) {
		t.Helper()
		if code, _ := do(t, s, "bob", secret, "POST", path, token, "{}"); code != want {
			t.Fatalf("%s got %d want %d", path, code, want)
		}
	}
	check(musePath, key, 401)
	if len(s.users) != 0 {
		t.Fatal("created board")
	}
	ownerKey := agentKey(t, s, "alice")
	check(musePath, ownerKey, 401)
	check(musePath, agentKey(t, s, "bob"), 401)
	check(musePath, "", 401)
	check(musePath, key[:len(key)-1]+"b", 401)
	check(MCPPath, key, 401)
	check(musePath+"?token=ignored", key, 403)
	check(musePath, key, 400) // malformed JSON-RPC, authenticated
	for _, tc := range []struct {
		header, value string
		want          int
	}{
		{"Authorization", "Bearer " + key, 401},
		{"Origin", "https://another.example", 403},
	} {
		r := httptest.NewRequest("POST", musePath, nil)
		r.Header.Set(SecretHeader, secret)
		r.Header.Set("Authorization", "Bearer "+key)
		r.Header.Add(tc.header, tc.value)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("%s: %d", tc.header, w.Code)
		}
	}
	if code, _ := do(t, s, "", secret, "POST", musePath, key, strings.Repeat("x", museBodyLimit+1)); code != 413 {
		t.Fatal(code)
	}
	usersFile := filepath.Join(t.TempDir(), "users.yml")
	if err := os.WriteFile(usersFile, []byte("users:\n  alice:\n    disabled: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s.logins = &loginUsers{path: usersFile}
	check(musePath, key, 401)
	s.logins = nil
	if err := os.WriteFile(s.opts.MuseKeyHashFile, []byte("revoked"), 0600); err != nil {
		t.Fatal(err)
	}
	check(musePath, key, 401)
	if err := os.Remove(s.opts.MuseKeyHashFile); err != nil {
		t.Fatal(err)
	}
	check(musePath, key, 401)
}

func TestMuseStreamableHTTP(t *testing.T) {
	s, key := musePilot(t, true)
	agentKey(t, s, "alice")
	agentKey(t, s, "bob")
	if code, _ := do(t, s, "", "", "GET", "/", key, ""); code != 401 {
		t.Fatalf("Muse key reached board: %d", code)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(SecretHeader)
		s.ServeHTTP(w, r)
	}))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "muse-pilot", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + musePath, HTTPClient: &http.Client{Transport: withKey{key}}, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "submit_facebook_results" {
		t.Fatalf("tools %+v %v", tools, err)
	}
	var schema any
	if err := json.Unmarshal(museSchema, &schema); err != nil || !reflect.DeepEqual(schema, tools.Tools[0].InputSchema) {
		t.Fatalf("unexpected tool schema %v", err)
	}
	if r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_jobs", Arguments: map[string]any{}}); err == nil && !r.IsError {
		t.Fatal("general tool available")
	}
	fixture, err := os.ReadFile("testdata/muse.json")
	if err != nil {
		t.Fatal(err)
	}
	type obj = map[string]any
	fresh := func() obj {
		var a obj
		if err := json.Unmarshal(fixture, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	call := func(t *testing.T, a obj, wantOK bool) {
		t.Helper()
		r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "submit_facebook_results", Arguments: a})
		if err != nil {
			t.Fatal(err)
		}
		if r.IsError == wantOK {
			t.Fatalf("tool response %+v", r.Content[0])
		}
		if !wantOK {
			return
		}
		want := obj{"batch_id": a["batch_id"], "complete": a["complete"], "dry_run": true, "validated": float64(len(a["posts"].([]any))), "imported": float64(0), "mark_seen": false}
		if !reflect.DeepEqual(r.StructuredContent, want) {
			t.Fatalf("response %+v", r.StructuredContent)
		}
	}
	call(t, fresh(), true)
	a := fresh()
	a["posts"] = []any{}
	call(t, a, true)
	a["complete"] = false
	a["reason"] = "rate_limited"
	call(t, a, true)
	for _, tc := range []struct {
		name   string
		ok     bool
		change func(obj, obj)
	}{
		{"writes", false, func(a, p obj) { a["dry_run"] = false }},
		{"missing flag", false, func(a, p obj) { delete(a, "dry_run") }},
		{"different board", false, func(a, p obj) { a["board"] = "bob" }},
		{"different group", false, func(a, p obj) { a["group_id"] = "123" }},
		{"different URL", false, func(a, p obj) { p["permalink"] = "https://facebook.com/groups/123/posts/444/" }},
		{"extra post field", false, func(a, p obj) { p["author"] = "x" }},
		{"blank", false, func(a, p obj) { p["text"] = "   " }},
		{"utf8 limit", true, func(a, p obj) { p["text"] = strings.Repeat("ế", 6666) + "ab" }},
		{"utf8 too long", false, func(a, p obj) { p["text"] = strings.Repeat("ế", 6667) }},
		{"missing reason", false, func(a, p obj) { a["complete"] = false }},
		{"unexpected reason", false, func(a, p obj) { a["reason"] = "x" }},
		{"wrong zone", false, func(a, p obj) { p["published_at"] = "2026-12-17T13:50:05Z" }},
		{"short window", false, func(a, p obj) { a["window"].(obj)["from"] = "2026-12-17T09:00:00+07:00" }},
		{"inclusive start", true, func(a, p obj) { p["published_at"] = a["window"].(obj)["from"] }},
		{"exclusive end", false, func(a, p obj) { p["published_at"] = a["window"].(obj)["to"] }},
		{"alias duplicate", false, func(a, p obj) {
			q := fresh()["posts"].([]any)[0]
			p["permalink"] = "https://www.facebook.com/groups/1092167969340374/posts/1593785822511917/"
			a["posts"] = []any{p, q}
		}},
		{"out of order", false, func(a, p obj) {
			q := fresh()["posts"].([]any)[0]
			p["permalink"] = "https://facebook.com/groups/1092167969340374/posts/55/"
			p["published_at"] = a["window"].(obj)["from"]
			a["posts"] = []any{p, q}
		}},
		{"too many", false, func(a, p obj) {
			var posts []any
			for i := 1; i <= 11; i++ {
				q := fresh()["posts"].([]any)[0].(obj)
				q["permalink"] = fmt.Sprintf("https://facebook.com/groups/1092167969340374/posts/%d/", i)
				posts = append(posts, q)
			}
			a["posts"] = posts
		}},
	} {
		t.Run(tc.name, func(t *testing.T) { a := fresh(); tc.change(a, a["posts"].([]any)[0].(obj)); call(t, a, tc.ok) })
	}
	for name, tenant := range s.users {
		jobs, err := tenant.svc.ListJobs(ctx, service.ListFilter{})
		if err != nil || len(jobs) != 0 {
			t.Fatalf("%s board changed %v", name, err)
		}
	}
}
