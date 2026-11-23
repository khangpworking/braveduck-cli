package errreport

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getsentry/sentry-go"
)

func lookup(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := env[k]; return v, ok }
}

func TestDSN(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		dsn  string
		on   bool
	}{
		{"default", map[string]string{}, DefaultDSN, true},
		{"override", map[string]string{"SENTRY_DSN": "https://k@o1.ingest.sentry.io/2"}, "https://k@o1.ingest.sentry.io/2", true},
		{"empty SENTRY_DSN turns it off", map[string]string{"SENTRY_DSN": ""}, "", false},
		{"off switch", map[string]string{"BRAVEDUCK_SENTRY": "off"}, "", false},
		{"off switch wins over a DSN", map[string]string{"BRAVEDUCK_SENTRY": "0", "SENTRY_DSN": "https://k@o1.ingest.sentry.io/2"}, "", false},
		{"other values keep it on", map[string]string{"BRAVEDUCK_SENTRY": "on"}, DefaultDSN, true},
	}
	for _, c := range cases {
		dsn, on := DSN(lookup(c.env))
		if dsn != c.dsn || on != c.on {
			t.Errorf("%s: got (%q, %v), want (%q, %v)", c.name, dsn, on, c.dsn, c.on)
		}
	}
}

func TestDefaultDSNIsValid(t *testing.T) {
	if _, err := sentry.NewDsn(DefaultDSN); err != nil {
		t.Fatalf("DefaultDSN: %v", err)
	}
}

func TestTracesRate(t *testing.T) {
	t.Setenv("SENTRY_ENVIRONMENT", "")
	if o := clientOptions("", Config{Environment: "development"}); o.TracesSampleRate != 1.0 {
		t.Errorf("development rate = %v", o.TracesSampleRate)
	}
	o := clientOptions("", Config{Environment: "production"})
	if o.TracesSampleRate != 0.1 || o.Debug || o.ServerName != "braveduck" || o.Release == "" {
		t.Errorf("production options: rate %v debug %v server %q release %q", o.TracesSampleRate, o.Debug, o.ServerName, o.Release)
	}
}

func TestScrubTextRules(t *testing.T) {
	cases := []struct {
		rule, in string
		gone     []string // must not be in the output
		kept     []string // must still be there
	}{
		{"email", "mail to nguyen.van.a+jobs@gmail.com failed", []string{"nguyen.van.a", "gmail.com"}, []string{"[email]", "mail to"}},
		{"masked email", "account ng…@gmail.com", []string{"gmail.com"}, []string{"[email]"}},
		{"VN mobile", "call 0912 345 678 or 0912.345.678 or 0912345678", []string{"345"}, []string{"[phone]"}},
		{"international phone", "phone +84 912 345 678", []string{"912"}, []string{"[phone]"}},
		{"timestamps and ids stay", "job 12345 at 1763900000", nil, []string{"12345", "1763900000"}},
		{"URL query", `Get "https://www.topcv.vn/viec-lam?token=abc123&session=xyz": EOF`, []string{"abc123", "xyz"}, []string{"https://www.topcv.vn/viec-lam?[redacted]", "EOF"}},
		{"URL credentials", "https://user:hunter2@example.com/x", []string{"hunter2", "user:"}, []string{"https://example.com/x"}},
		{"token in URL path", "https://api.example.com/v1/reset/9f8e7d6c5b4a39281706f5e4d3c2b1a0/confirm", []string{"9f8e7d6c5b4a"}, []string{"/v1/reset/", "/confirm"}},
		{"bearer", "Authorization: Bearer sk-abcdef0123456789", []string{"sk-abcdef0123456789"}, []string{"[redacted]"}},
		{"secret key=value", `password=hunter2 api_key: "K1234" session=deadbeef`, []string{"hunter2", "K1234", "deadbeef"}, []string{"password=[redacted]"}},
		{"cookie header", "cookie: a=1; b=2; c=3", []string{"a=1", "c=3"}, nil},
		{"cookie list", "sent PHPSESSID=x1; topcv_session=y2; _ga=z3", []string{"x1", "y2", "z3"}, nil},
		{"JWT", "token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl here", []string{"eyJhbGciOiJIUzI1NiJ9"}, []string{"here"}},
		{"long blob", "session blob dGhpcyBpcyBhIHNlY3JldCBzZXNzaW9uIGJsb2IxMjM0NTY3ODk= end", []string{"dGhpcyBpcyBh"}, []string{"end"}},
		{"long identifiers stay", "in TestSomethingWithAVeryLongFunctionName", nil, []string{"TestSomethingWithAVeryLongFunctionName"}},
		{"linux home", "open /home/khang/.braveduck/cv.pdf: no such file", []string{"khang"}, []string{"~/.braveduck/cv.pdf"}},
		{"mac home", "open /Users/lan/Documents/cv.pdf", []string{"lan/"}, []string{"~/Documents/cv.pdf"}},
		{"windows home", `open C:\Users\LanAnh\cv.pdf`, []string{"LanAnh"}, []string{`~\cv.pdf`}},
		{"windows home, slashes", "open c:/Users/lan/cv.pdf", []string{"lan"}, []string{"~/cv.pdf"}},
		{"windows home, escaped", `"C:\\Users\\lan\\cv.pdf"`, []string{"lan"}, []string{`~\\cv.pdf`}},
		{"WSL path to Windows home", "/mnt/c/Users/lan/Downloads/cv.pdf", []string{"lan"}, []string{"~/Downloads/cv.pdf"}},
		{"coordinates", "distance from 10.776889, 106.700806 failed", []string{"10.776889", "106.700806"}, []string{"[location]"}},
		{"lat lng", "lat=10.77 lng=106.70", []string{"10.77", "106.70"}, nil},
		{"IP address", "dial tcp 203.0.113.7:443: timeout", []string{"203.0.113.7"}, []string{"[ip]", ":443"}},
		{"loopback stays", "listen tcp 127.0.0.1:8080: in use", nil, []string{"127.0.0.1:8080"}},
	}
	for _, c := range cases {
		out := ScrubText(c.in)
		for _, g := range c.gone {
			if strings.Contains(out, g) {
				t.Errorf("%s: %q still in %q", c.rule, g, out)
			}
		}
		for _, k := range c.kept {
			if !strings.Contains(out, k) {
				t.Errorf("%s: %q missing from %q", c.rule, k, out)
			}
		}
	}
}

func TestScrubTextRemovesDocuments(t *testing.T) {
	cv := "Nguyen Van A\nSenior Go developer in Ho Chi Minh City\nExperience: 5 years at Acme building payment systems for banks and shops\nEducation: HCMUT, computer science\nSkills: Go, SQL, Kubernetes, Postgres, observability, and leading a small team of engineers"
	if out := ScrubText("parse failed: " + cv); strings.Contains(out, "Nguyen") || !strings.Contains(out, "document text removed") {
		t.Errorf("CV text kept: %q", out)
	}
	jd := strings.Repeat("We are hiring. ", 8) + "Requirements: 3 years of Go. Benefits: 13th month salary, insurance, and a laptop for every engineer on the team."
	if out := ScrubText(jd); !strings.Contains(out, "document text removed") {
		t.Errorf("job text kept: %q", out)
	}
	if out := ScrubText("query \"n8n\": unexpected status 503 from the site"); strings.Contains(out, "removed") {
		t.Errorf("an ordinary error was removed: %q", out)
	}
}

func TestScrubTextRemovesSessions(t *testing.T) {
	blob := `{"cookies":[{"name":"topcv_session","value":"abc","domain":".topcv.vn"}],"origins":[]}`
	if out := ScrubText("bad session " + blob); strings.Contains(out, "topcv_session") || !strings.Contains(out, "session data removed") {
		t.Errorf("session kept: %q", out)
	}
}

func TestScrubTextTruncates(t *testing.T) {
	out := ScrubText(strings.Repeat("x ", 2000))
	if len(out) > maxText+len("…[truncated]") {
		t.Errorf("not truncated: %d chars", len(out))
	}
}

func TestScrubEvent(t *testing.T) {
	e := &sentry.Event{
		Message:    "failed for a@b.co",
		ServerName: "lan-laptop",
		User:       sentry.User{ID: "1", Email: "a@b.co", IPAddress: "198.51.100.4", Username: "lan"},
		Request: &sentry.Request{
			URL: "http://127.0.0.1:8080/api/jobs/3?token=secret", Method: "POST",
			Data: `{"cv":"..."}`, QueryString: "token=secret", Cookies: "s=1",
			Headers: map[string]string{"Authorization": "Bearer x", "Cookie": "s=1"},
			Env:     map[string]string{"REMOTE_ADDR": "198.51.100.4"},
		},
		Tags:     map[string]string{"job": "crawl", "site": "vietnamworks", "where": "/home/lan/x"},
		Contexts: map[string]sentry.Context{"runtime": {"name": "go", "version": "go1.25"}, "extra": {"cookie": "s=1", "note": "mail a@b.co", "count": 3}},
		Exception: []sentry.Exception{{
			Type: "*errors.errorString", Value: "open /home/lan/.braveduck/cv.pdf for a@b.co",
			Stacktrace: &sentry.Stacktrace{Frames: []sentry.Frame{{
				Function: "cmdServe", Module: "main", Lineno: 42,
				AbsPath: "/home/lan/src/braveduck/cmd/braveduck/serve.go", Filename: "cmd/braveduck/serve.go",
				ContextLine: `return errors.New("for a@b.co")`, Vars: map[string]any{"password": "x"},
			}}},
			Mechanism: &sentry.Mechanism{Type: "generic", Data: map[string]any{"session": "blob", "note": "0912345678"}},
		}},
		Breadcrumbs: []*sentry.Breadcrumb{{Message: "GET https://x.vn/a?sid=1", Data: map[string]any{"url": "https://x.vn/a?sid=1", "headers": "Cookie: s"}}},
		Spans:       []*sentry.Span{{Description: "GET /home/lan", Data: map[string]any{"http.query": "q=lan", "status": 200}}},
	}
	Scrub(e)

	if e.ServerName != "" || !e.User.IsEmpty() {
		t.Errorf("server name %q / user %+v kept", e.ServerName, e.User)
	}
	r := e.Request
	if r.Method != "POST" || r.URL != "/api/jobs/3" || r.Data != "" || r.QueryString != "" || r.Cookies != "" || r.Headers != nil || r.Env != nil {
		t.Errorf("request not stripped: %+v", r)
	}
	if strings.Contains(e.Message, "a@b.co") {
		t.Errorf("message: %q", e.Message)
	}
	if e.Tags["job"] != "crawl" || e.Tags["site"] != "vietnamworks" || e.Tags["where"] != "~/x" {
		t.Errorf("tags: %v", e.Tags)
	}
	if e.Contexts["runtime"]["name"] != "go" || e.Contexts["extra"]["cookie"] != filtered || e.Contexts["extra"]["note"] != "mail [email]" || e.Contexts["extra"]["count"] != 3 {
		t.Errorf("contexts: %v", e.Contexts)
	}
	x := e.Exception[0]
	if x.Type != "*errors.errorString" || x.Value != "open ~/.braveduck/cv.pdf for [email]" {
		t.Errorf("exception: %q %q", x.Type, x.Value)
	}
	f := x.Stacktrace.Frames[0]
	if f.Function != "cmdServe" || f.Lineno != 42 || f.AbsPath != "~/src/braveduck/cmd/braveduck/serve.go" || f.Filename != "cmd/braveduck/serve.go" || f.Vars != nil || strings.Contains(f.ContextLine, "a@b.co") {
		t.Errorf("frame: %+v", f)
	}
	if x.Mechanism.Data["session"] != filtered || x.Mechanism.Data["note"] != "[phone]" {
		t.Errorf("mechanism data: %v", x.Mechanism.Data)
	}
	b := e.Breadcrumbs[0]
	if strings.Contains(b.Message, "sid=1") || strings.Contains(b.Data["url"].(string), "sid=1") || b.Data["headers"] != filtered {
		t.Errorf("breadcrumb: %+v", b)
	}
	s := e.Spans[0]
	if s.Description != "GET ~" || s.Data["http.query"] != filtered || s.Data["status"] != 200 {
		t.Errorf("span: %+v", s)
	}
}

// TestClientSendsScrubbedEvents runs the real SDK with braveduck's options
// against a transport that records what would be sent.
func TestClientSendsScrubbedEvents(t *testing.T) {
	tr := &sentry.MockTransport{}
	opts := clientOptions("https://k@o1.ingest.sentry.io/2", Config{Release: "braveduck@test", Environment: "development"})
	opts.Transport = tr
	c, err := sentry.NewClient(opts)
	if err != nil {
		t.Fatal(err)
	}
	hub := sentry.NewHub(c, sentry.NewScope())
	req := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/cv?token=abc", strings.NewReader("my CV"))
	req.Header.Set("Authorization", "Bearer abcdefgh12345678")
	req.Header.Set("Cookie", "s=1")
	req.RemoteAddr = "198.51.100.4:5555"
	hub.Scope().SetRequest(req)
	hub.AddBreadcrumb(&sentry.Breadcrumb{Message: "read /home/lan/cv.pdf"}, nil)
	hub.WithScope(func(s *sentry.Scope) {
		s.SetTag("job", "topcv-sync")
		hub.CaptureException(errors.New("sync failed for lan@example.com in /home/lan"))
	})
	evs := tr.Events()
	if len(evs) != 1 {
		t.Fatalf("%d events sent", len(evs))
	}
	e := evs[0]
	if e.ServerName != "" || e.Environment != "development" || e.Release != "braveduck@test" {
		t.Errorf("server %q env %q release %q", e.ServerName, e.Environment, e.Release)
	}
	if e.Request == nil || e.Request.URL != "/api/cv" || e.Request.Headers != nil || e.Request.Cookies != "" || e.Request.Data != "" || e.Request.Env != nil {
		t.Errorf("request: %+v", e.Request)
	}
	if got := e.Exception[len(e.Exception)-1].Value; got != "sync failed for [email] in ~" {
		t.Errorf("value: %q", got)
	}
	if e.Tags["job"] != "topcv-sync" || len(e.Breadcrumbs) != 1 || e.Breadcrumbs[0].Message != "read ~/cv.pdf" {
		t.Errorf("tags %v breadcrumbs %+v", e.Tags, e.Breadcrumbs)
	}
	if st := e.Exception[len(e.Exception)-1].Stacktrace; st == nil || len(st.Frames) == 0 {
		t.Error("no stack trace")
	}
}
