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

func TestMuseLiveOwnerOnly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TYPESAFE_API_KEY", "")
	ctx := t.Context()
	dir := t.TempDir()
	key := "muse_" + strings.Repeat("c", 64)
	path := filepath.Join(t.TempDir(), "digest")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%x", sha256.Sum256([]byte(key)))), 0600); err != nil {
		t.Fatal(err)
	}
	f := newFakeAccess(t)
	ctx = oidc.ClientContext(ctx, f.Client())
	opts := Options{Dir: dir, Owner: "Alice", MaxUsers: 2, AccessTeam: f.URL, AccessAUD: "board-aud", MuseLive: true, MuseKeyHashFile: path}
	if s, err := New(ctx, opts); err == nil {
		s.Close()
		t.Fatal("accepted missing owner")
	}
	for _, name := range []string{"alice", "bob"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tn := range s.users {
		if _, _, err := tn.svc.FollowGroup(ctx, "https://facebook.com/groups/"+service.MuseGroup+"/"); err != nil {
			t.Fatal(err)
		}
		if _, err := tn.svc.SetLeadCheck(ctx, "facebook", false); err != nil {
			t.Fatal(err)
		}
		if _, err := tn.st.AddKeywords(ctx, "search_queries", []string{"developer"}); err != nil {
			t.Fatal(err)
		}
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
	if err != nil || len(tools.Tools) != 1 || !strings.Contains(tools.Tools[0].Description, "committed=true") {
		t.Fatalf("unexpected tools %v %v", tools, err)
	}
	raw, err := os.ReadFile("testdata/muse.json")
	if err != nil {
		t.Fatal(err)
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		t.Fatal(err)
	}
	p := args["posts"].([]any)[0].(map[string]any)
	p["text"] = "Tuyển Developer tại Đà Nẵng"
	call := func(fail bool) map[string]any {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "submit_facebook_results", Arguments: args})
		if err != nil || res.IsError != fail {
			t.Fatalf("call %+v %v", res, err)
		}
		if fail {
			return nil
		}
		return res.StructuredContent.(map[string]any)
	}
	if r := call(false); r["mark_seen"] != false || r["committed"] != nil {
		t.Fatal(r)
	}
	args["dry_run"] = false
	args["batch_id"] = "live_test_01"
	call(true)
	for _, tn := range s.users {
		if _, err := tn.svc.SetGroupStatus(ctx, service.MuseGroup, "KHU PHỐ FREELANCER", service.FBPublic, ""); err != nil {
			t.Fatal(err)
		}
	}
	first := call(false)
	if first["committed"] != true || first["imported"] != float64(1) || first["mark_seen"] != true {
		t.Fatal(first)
	}
	if again := call(false); !reflect.DeepEqual(again, first) {
		t.Fatal(again)
	}
	p["text"] = "Tuyển Developer tại Hà Nội"
	call(true)
	args["batch_id"] = "live_test_02"
	if dup := call(false); dup["imported"] != float64(0) || dup["mark_seen"] != true {
		t.Fatal(dup)
	}
	args["batch_id"] = "live_test_03"
	args["posts"] = []any{}
	args["complete"] = false
	args["reason"] = "rate_limited"
	if empty := call(false); empty["committed"] != true || empty["complete"] != false || empty["mark_seen"] != false || empty["imported"] != float64(0) {
		t.Fatal(empty)
	}
	for name, tn := range s.users {
		jobs, err := tn.svc.ListJobs(ctx, service.ListFilter{})
		if err != nil || len(jobs) != map[string]int{"alice": 1, "bob": 0}[name] {
			t.Fatalf("%s jobs %v %v", name, jobs, err)
		}
		if _, ok, err := tn.st.Setting(ctx, "muse.receipt.v1.live_test_03"); err != nil || ok != (name == "alice") {
			t.Fatalf("%s heartbeat %v %v", name, ok, err)
		}
	}
}

func TestMuseConfigOverHTTP(t *testing.T) {
	ctx := t.Context()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	key := "muse_" + strings.Repeat("a", 64)
	path := filepath.Join(t.TempDir(), "digest")
	if err := os.WriteFile(path, []byte(fmt.Sprintf("%x", sha256.Sum256([]byte(key)))), 0600); err != nil {
		t.Fatal(err)
	}
	opts := Options{Dir: dir, UserHeader: "Remote-User", Secret: secret, Owner: "alice", MaxUsers: 2, MuseKeyHashFile: path, MuseConfig: true}
	if s, err := New(ctx, opts); err == nil {
		s.Close()
		t.Fatal("config without live flag")
	}
	opts.MuseLive = true
	for _, name := range []string{"alice", "bob"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	owner := s.users["alice"]
	other := s.users["bob"]
	if _, err := owner.svc.SetLeadCheck(ctx, "facebook", false); err != nil {
		t.Fatal(err)
	}
	follow := func(tn *tenant, id string, public bool) {
		t.Helper()
		if _, _, err := tn.svc.FollowGroup(ctx, "https://facebook.com/groups/"+id+"/"); err != nil {
			t.Fatal(err)
		}
		if public {
			if _, err := tn.svc.SetGroupStatus(ctx, id, "Group "+id, service.FBPublic, "internal only"); err != nil {
				t.Fatal(err)
			}
		}
	}
	follow(owner, "123", true)
	follow(owner, "456", true)
	follow(owner, "789", false)
	follow(other, "999", true)
	if _, err := other.st.AddKeywords(ctx, "search_queries", []string{"other-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err := other.svc.MuseFacebookConfig(ctx); err == nil {
		t.Fatal("other tenant exposed")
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
		t.Fatalf("%+v %v", tools, err)
	}
	type obj = map[string]any
	call := func(name string, args obj, fail bool) obj {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError != fail {
			t.Fatalf("%s failed %v %+v", name, err, res)
		}
		if fail {
			return nil
		}
		return res.StructuredContent.(obj)
	}
	config := func() obj { return call("get_facebook_config", obj{}, false) }
	if config()["enabled"] != false {
		t.Fatal("enabled without keywords")
	}
	call("get_facebook_config", obj{"user": "bob"}, true)
	if _, err := owner.st.AddKeywords(ctx, "search_queries", []string{"developer"}); err != nil {
		t.Fatal(err)
	}
	c := config()
	if c["enabled"] != true || len(c["groups"].([]any)) != 2 {
		t.Fatal(c)
	}
	raw, _ := json.Marshal(c)
	for _, leak := range []string{"other-secret", "internal only", "999", "789", "alice", "bob"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("leaked %s: %s", leak, raw)
		}
	}
	sample, err := os.ReadFile("testdata/muse.json")
	if err != nil {
		t.Fatal(err)
	}
	var args obj
	if err := json.Unmarshal(sample, &args); err != nil {
		t.Fatal(err)
	}
	args["dry_run"] = false
	post := args["posts"].([]any)[0].(obj)
	post["text"] = "Tuyển Developer"
	send := func(group, link, id string, fail bool) obj {
		args["group_id"], args["group_name"], args["batch_id"] = group, "Group "+group, id
		post["permalink"] = "https://facebook.com/groups/" + link + "/posts/12345/"
		return call("submit_facebook_results", args, fail)
	}
	send("123", "456", "mismatch_01", true)
	send("789", "789", "checking_01", true)
	send("999", "999", "wrong_user", true)
	first := send("123", "123", "group_one", false)
	if first["imported"] != float64(1) {
		t.Fatal(first)
	}
	if _, err := owner.svc.PauseGroup(ctx, "123", true); err != nil {
		t.Fatal(err)
	}
	if len(config()["groups"].([]any)) != 1 {
		t.Fatal("pause ignored")
	}
	send("123", "123", "paused_01", true)
	if !reflect.DeepEqual(first, send("123", "123", "group_one", false)) {
		t.Fatal("retry changed")
	}
	send("456", "456", "group_one", true)
	if _, err := owner.st.AddKeywords(ctx, "negative_title", []string{"developer"}); err != nil {
		t.Fatal(err)
	}
	if len(config()["filters"].(obj)["negative_title"].([]any)) != 1 {
		t.Fatal("stale filters")
	}
	if r := send("456", "456", "group_two", false); r["results"].([]any)[0].(obj)["status"] != "filtered" {
		t.Fatal(r)
	}
	if _, err := owner.svc.SetCrawlSchedule(ctx, "facebook", 0); err != nil {
		t.Fatal(err)
	}
	if config()["enabled"] != false {
		t.Fatal("schedule off ignored")
	}
	send("456", "456", "off_batch", true)
	if jobs, err := other.svc.ListJobs(ctx, service.ListFilter{}); err != nil || len(jobs) != 0 {
		t.Fatal("other board changed")
	}
}
