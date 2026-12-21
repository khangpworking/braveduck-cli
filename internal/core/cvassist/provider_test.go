package cvassist

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func providerProjection(t *testing.T) Projection {
	t.Helper()
	p, err := Project(ProjectInput{Doc: syntheticDoc(), Action: ActionTailor,
		JD: "Experience with n8n\nAWS preferred"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCLIProxyAdapterRecordingFake(t *testing.T) {
	var calls atomic.Int32
	var gotAuth, gotModel string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		gotAuth = r.Header.Get("Authorization")
		gotBody, _ = io.ReadAll(r.Body)
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(gotBody, &payload)
		gotModel = payload.Model
		content := `{"schema_version":1,"requirements":[],"suggestions":[],"questions":[],"findings":[]}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		})
	}))
	defer srv.Close()
	p := &CLIProxyProvider{APIKey: "synthetic-test-key", Endpoint: srv.URL}
	res, err := p.Suggest(context.Background(), Request{
		Model: DefaultModel, Action: ActionTailor, Language: LanguagePreserve,
		Projection: providerProjection(t)})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || gotModel != DefaultModel || gotAuth != "Bearer synthetic-test-key" {
		t.Fatalf("calls=%d model=%q auth=%q", calls.Load(), gotModel, gotAuth)
	}
	if res.SchemaVersion != 1 {
		t.Fatalf("result %+v", res)
	}
	// No contact data, raw IDs or document paths in the payload.
	for _, banned := range []string{"person@example.com", "Synthetic Person", "exp-1", "experience"} {
		if strings.Contains(string(gotBody), banned) {
			t.Errorf("provider payload leaks %q", banned)
		}
	}
	if !strings.Contains(string(gotBody), "json_schema") {
		t.Error("strict schema not requested")
	}
}

func TestCLIProxyAdapterErrorsNoRetry(t *testing.T) {
	cases := []struct {
		status int
		kind   string
		body   string
	}{
		{401, "auth", `{"error":"bad key"}`},
		{429, "rate_limited", `{"error":"slow down"}`},
		{500, "unavailable", `{"error":"boom"}`},
		{200, "rejected", `{"choices":[{"message":{"content":"not json"}}]}`},
		{200, "rejected", `{"choices":[]}`},
	}
	for _, tc := range cases {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if tc.status == 429 {
				w.Header().Set("Retry-After", "60")
			}
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		p := &CLIProxyProvider{APIKey: "k", Endpoint: srv.URL}
		_, err := p.Suggest(context.Background(), Request{
			Model: DefaultModel, Action: ActionReview, Language: LanguageEnglish,
			Projection: providerProjection(t)})
		srv.Close()
		pe, ok := err.(*ProviderError)
		if !ok || pe.Kind != tc.kind {
			t.Errorf("status %d: err=%v want kind %s", tc.status, err, tc.kind)
		}
		if calls.Load() != 1 {
			t.Errorf("status %d: %d calls, want exactly 1 (no silent retry)", tc.status, calls.Load())
		}
		if err != nil && strings.Contains(err.Error(), "bad key") {
			t.Error("provider body echoed in error")
		}
	}
	// Unlisted model and missing key never dispatch.
	p := &CLIProxyProvider{APIKey: "k", Endpoint: "http://127.0.0.1:1"}
	if _, err := p.Suggest(context.Background(), Request{Model: "gpt-unknown",
		Projection: providerProjection(t)}); err == nil {
		t.Error("unlisted model dispatched")
	}
	p.APIKey = ""
	if _, err := p.Suggest(context.Background(), Request{Model: DefaultModel,
		Projection: providerProjection(t)}); err == nil {
		t.Error("missing key dispatched")
	}
}

func TestCLIProxyAdapterTimeoutAndOversized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	p := &CLIProxyProvider{APIKey: "k", Endpoint: srv.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := p.Suggest(ctx, Request{Model: DefaultModel, Action: ActionReview,
		Language: LanguageEnglish, Projection: providerProjection(t)})
	if pe, ok := err.(*ProviderError); !ok || pe.Kind != "timeout" {
		t.Fatalf("timeout err=%v", err)
	}

	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", maxUpstreamBody+1)))
	}))
	defer big.Close()
	p.Endpoint = big.URL
	_, err = p.Suggest(context.Background(), Request{Model: DefaultModel,
		Action: ActionReview, Language: LanguageEnglish, Projection: providerProjection(t)})
	if pe, ok := err.(*ProviderError); !ok || pe.Kind != "rejected" {
		t.Fatalf("oversized err=%v", err)
	}
}

func TestFakeProviderDeterministic(t *testing.T) {
	f := &FakeProvider{}
	res, err := f.Suggest(context.Background(), Request{Model: DefaultModel,
		Action: ActionTailor, Language: LanguageVietnamese, Projection: providerProjection(t)})
	if err != nil {
		t.Fatal(err)
	}
	if f.Calls != 1 || len(res.Suggestions) != 0 {
		t.Fatalf("fake calls=%d suggestions=%d", f.Calls, len(res.Suggestions))
	}
	// n8n grounded, AWS unverified.
	status := map[string]string{}
	for _, r := range res.Requirements {
		status[r.JobRef] = r.Status
	}
	if status["J1"] != "supported" || status["J2"] != "unverified" {
		t.Fatalf("fake requirements %v", status)
	}
}
