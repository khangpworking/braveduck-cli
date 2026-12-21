package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/cvassist"
	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
)

// AI Tailor CV service tests: synthetic data, fake provider by default,
// disposable boards. No real CV, no model call, no production AI.

func aiDoc() cvdoc.Document {
	d := cvdoc.Blank()
	d.Basics.Name = "Synthetic Person"
	d.Basics.Headline = "Automation Engineer"
	d.Basics.Summary = "Builds n8n workflows"
	d.Sections[0].Items = []cvdoc.Item{{
		ID: "exp-1", Title: "Engineer", Subtitle: "Example Co", Start: "2022",
		Current: true, Visible: true, Summary: "Automation work",
		Bullets: []string{"Built 3 n8n workflows for marketing."},
	}}
	return d
}

func aiSvc(t *testing.T) (*Service, int64, cvdoc.Document) {
	t.Helper()
	s, _ := docSvc(t)
	ctx := context.Background()
	j, err := s.AddJob(ctx, NewJob{Title: "Automation Engineer", Company: "Example Co",
		JD: "Experience with n8n\nAWS preferred"})
	if err != nil {
		t.Fatal(err)
	}
	doc := aiDoc()
	if _, err := s.SaveMasterCV(ctx, doc, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveJobCVDraft(ctx, j.ID, doc, 0); err != nil {
		t.Fatal(err)
	}
	return s, j.ID, doc
}

func aiPreviewReq(doc cvdoc.Document) CVAssistPreviewRequest {
	return CVAssistPreviewRequest{Action: "tailor", Language: "preserve",
		Source: "job_draft", Document: doc, Revision: 1}
}

func refByText(p CVAssistPreview, kind, substr string) string {
	for _, item := range p.Items {
		if item.Kind == kind && strings.Contains(item.Text, substr) {
			return item.Ref
		}
	}
	return ""
}

func TestCVAssistDisabledAndNonOwner(t *testing.T) { // T01
	s, id, doc := aiSvc(t)
	ctx := context.Background()
	// Disabled by default: no provider injected, env not consulted.
	if _, err := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc)); err == nil {
		t.Fatal("preview allowed while disabled")
	} else {
		var aiErr *AIError
		if !errors.As(err, &aiErr) || aiErr.Code != "disabled" || aiErr.Status != 503 {
			t.Fatalf("disabled err = %v", err)
		}
	}
	caps, err := s.CVAssistCapabilities(ctx)
	if err != nil || caps.Enabled || caps.ReasonCode != "disabled" {
		t.Fatalf("caps = %+v, %v", caps, err)
	}
	// A key alone never enables: env key without the switch.
	t.Setenv("CLIPROXY_API_KEY", "synthetic-key")
	t.Setenv("BRAVEDUCK_CV_AI_ENABLED", "")
	s.ConfigureCVAssistFromEnv()
	if caps, _ := s.CVAssistCapabilities(ctx); caps.Enabled {
		t.Fatal("key alone enabled AI")
	}
	// Hosted non-owner denied even with a provider configured.
	fake := &cvassist.FakeProvider{}
	s.SetCVAssistProvider(fake, "")
	s.SetHosted(HostedInfo{User: "someone", Owner: false})
	if _, err := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc)); err == nil {
		t.Fatal("non-owner preview allowed")
	} else {
		var aiErr *AIError
		if !errors.As(err, &aiErr) || aiErr.Status != 403 {
			t.Fatalf("non-owner err = %v", err)
		}
	}
	if fake.Calls != 0 {
		t.Fatal("provider called for denied request")
	}
	// Owner hosted is eligible.
	s.SetHosted(HostedInfo{User: "owner", Owner: true})
	if caps, _ := s.CVAssistCapabilities(ctx); !caps.Enabled {
		t.Fatal("owner not eligible")
	}
}

func TestCVAssistPreviewSuggestFlow(t *testing.T) { // T02 T03 T06
	s, id, doc := aiSvc(t)
	ctx := context.Background()
	fake := &cvassist.FakeProvider{}
	s.SetCVAssistProvider(fake, "")
	preview, err := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc))
	if err != nil {
		t.Fatal(err)
	}
	if fake.Calls != 0 {
		t.Fatal("preview called the provider")
	}
	if preview.PreviewID == "" || preview.Oversized {
		t.Fatalf("preview = %+v", preview)
	}
	// Exact outgoing text is visible and contact-free.
	for _, item := range preview.Items {
		if strings.Contains(item.Text, "Synthetic Person") {
			t.Fatal("preview leaks name")
		}
	}
	// Canned result: n8n supported, AWS unverified, one supported edit,
	// one AWS claim that must be routed to clarification (T03).
	bulletTarget := refByText(preview, "target", "Built 3 n8n")
	bulletFact := refByText(preview, "cv", "Built 3 n8n")
	headlineTarget := refByText(preview, "target", "Automation Engineer")
	fake.Result = &cvassist.Result{
		SchemaVersion: 1,
		Requirements: []cvassist.Requirement{
			{JobRef: "J1", Priority: "required", Status: "supported", CVRefs: []string{bulletFact}},
			{JobRef: "J2", Priority: "preferred", Status: "supported", CVRefs: []string{bulletFact}},
		},
		Suggestions: []cvassist.Suggestion{
			{TargetRef: bulletTarget, Replacement: "Built 3 n8n workflows for the marketing team.",
				Reason: "Clarifies audience", CVRefs: []string{bulletFact}, JobRefs: []string{"J1"}},
			{TargetRef: headlineTarget, Replacement: "Automation Engineer, improved speed by 40%",
				Reason: "Metric", CVRefs: []string{bulletFact}, JobRefs: []string{}},
		},
		Questions: []cvassist.Question{{CVRef: bulletFact, Text: "Did you measure time saved?"}},
		Findings:  []cvassist.Finding{},
	}
	out, err := s.CVAssistSuggest(ctx, id, preview.PreviewID, true)
	if err != nil {
		t.Fatal(err)
	}
	if fake.Calls != 1 {
		t.Fatalf("provider calls = %d", fake.Calls)
	}
	if len(out.Suggestions) != 1 || out.Suggestions[0].TargetRef != bulletTarget {
		t.Fatalf("applicable = %+v", out.Suggestions)
	}
	if len(out.Questions) < 2 {
		t.Fatalf("unsupported claim not routed to clarification: %+v", out.Questions)
	}
	// AWS downgraded to unverified with no evidence.
	if out.Requirements[1].Status != "unverified" || len(out.Requirements[1].Evidence) != 0 {
		t.Fatalf("AWS requirement = %+v", out.Requirements[1])
	}
	if out.Requirements[0].Status != "supported" {
		t.Fatalf("n8n requirement = %+v", out.Requirements[0])
	}
	// Generation mutated nothing (T06 isolation starts here).
	draft, _ := s.JobCVDraft(ctx, id, "master")
	if draft.Document.Sections[0].Items[0].Bullets[0] != "Built 3 n8n workflows for marketing." {
		t.Fatal("generation mutated the draft")
	}
	master, _ := s.MasterCV(ctx)
	if master.Revision != 1 {
		t.Fatal("generation mutated the master")
	}
	// Duplicate send of the consumed preview: no second dispatch (T08).
	if _, err := s.CVAssistSuggest(ctx, id, preview.PreviewID, true); err == nil {
		t.Fatal("preview reused")
	}
	if fake.Calls != 1 {
		t.Fatal("duplicate dispatched")
	}
	// Apply through the ordinary draft path; master stays untouched.
	bindings := map[string]cvassist.TargetBinding{
		out.Suggestions[0].TargetRef: out.Suggestions[0].Target}
	next, err := cvassist.ApplySuggestions(doc, bindings, []cvassist.Suggestion{{
		TargetRef: out.Suggestions[0].TargetRef, Replacement: out.Suggestions[0].Replacement}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveJobCVDraft(ctx, id, next, 1); err != nil {
		t.Fatal(err)
	}
	master, _ = s.MasterCV(ctx)
	if master.Document.Sections[0].Items[0].Bullets[0] != "Built 3 n8n workflows for marketing." {
		t.Fatal("applying to job draft changed the master")
	}
}

func TestCVAssistStaleAndSeed(t *testing.T) { // T05 T07
	s, id, doc := aiSvc(t)
	ctx := context.Background()
	fake := &cvassist.FakeProvider{}
	s.SetCVAssistProvider(fake, "")
	// Submitted snapshot differs from server draft: stale, no dispatch.
	changed := doc
	changed.Basics.Headline = "Changed elsewhere"
	req := aiPreviewReq(changed)
	if _, err := s.CVAssistPreviewFor(ctx, id, req); err == nil {
		t.Fatal("stale snapshot previewed")
	} else {
		var aiErr *AIError
		if !errors.As(err, &aiErr) || aiErr.Status != 409 {
			t.Fatalf("stale err = %v", err)
		}
	}
	// Preview then edit draft: suggest revalidation blocks stale work.
	preview, err := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc))
	if err != nil {
		t.Fatal(err)
	}
	edited := doc
	edited.Basics.Headline = "Edited after preview"
	if _, err := s.SaveJobCVDraft(ctx, id, edited, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CVAssistSuggest(ctx, id, preview.PreviewID, true); err == nil {
		t.Fatal("stale preview dispatched")
	}
	if fake.Calls != 0 {
		t.Fatal("stale preview reached provider")
	}
	// Unsaved seed preview creates no draft (T05).
	j2, err := s.AddJob(ctx, NewJob{Title: "Seed Job", JD: "Experience with n8n"})
	if err != nil {
		t.Fatal(err)
	}
	seedReq := CVAssistPreviewRequest{Action: "tailor", Language: "en",
		Source: "master", Document: edited, Revision: 0}
	// Master still holds the original doc; seed from master = original.
	seedReq.Document = doc
	if _, err := s.CVAssistPreviewFor(ctx, j2.ID, seedReq); err != nil {
		t.Fatal(err)
	}
	draft, _ := s.JobCVDraft(ctx, j2.ID, "master")
	if draft.Exists {
		t.Fatal("previewing a seed created a draft")
	}
}

func TestCVAssistQuotaBusyAndRestart(t *testing.T) { // T08
	s, id, doc := aiSvc(t)
	ctx := context.Background()
	fake := &cvassist.FakeProvider{}
	s.SetCVAssistProvider(fake, "")
	s.SetCVAssistDailyCap(1)
	preview, err := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CVAssistSuggest(ctx, id, preview.PreviewID, true); err != nil {
		t.Fatal(err)
	}
	preview2, err := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CVAssistSuggest(ctx, id, preview2.PreviewID, true); err == nil {
		t.Fatal("over-budget dispatch allowed")
	} else {
		var aiErr *AIError
		if !errors.As(err, &aiErr) || aiErr.Code != "budget" || aiErr.Status != 429 {
			t.Fatalf("budget err = %v", err)
		}
	}
	if fake.Calls != 1 {
		t.Fatal("over-budget request dispatched")
	}
	// Budget survives a restart (same store, fresh service state).
	s2 := New(s.st)
	s2.now = s.now
	s2.SetCVAssistProvider(&cvassist.FakeProvider{}, "")
	s2.SetCVAssistDailyCap(1)
	if caps, _ := s2.CVAssistCapabilities(ctx); caps.Remaining != 0 {
		t.Fatalf("remaining after restart = %d", caps.Remaining)
	}
	// Concurrent duplicate sends: at most one dispatch.
	s3, id3, doc3 := aiSvc(t)
	slow := &slowProvider{delay: 100 * time.Millisecond}
	s3.SetCVAssistProvider(slow, "")
	p3, err := s3.CVAssistPreviewFor(ctx, id3, aiPreviewReq(doc3))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s3.CVAssistSuggest(ctx, id3, p3.PreviewID, true)
		}(i)
	}
	wg.Wait()
	if slow.calls != 1 {
		t.Fatalf("concurrent duplicates dispatched %d times", slow.calls)
	}
}

type slowProvider struct {
	delay time.Duration
	mu    sync.Mutex
	calls int
}

func (p *slowProvider) Suggest(ctx context.Context, req cvassist.Request) (cvassist.Result, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	select {
	case <-time.After(p.delay):
	case <-ctx.Done():
		return cvassist.Result{}, ctx.Err()
	}
	return cvassist.Result{SchemaVersion: 1, Requirements: []cvassist.Requirement{},
		Suggestions: []cvassist.Suggestion{}, Questions: []cvassist.Question{},
		Findings: []cvassist.Finding{}}, nil
}

func TestCVAssistRejectedOutputAndDisable(t *testing.T) { // T09 T15
	s, id, doc := aiSvc(t)
	ctx := context.Background()
	fake := &cvassist.FakeProvider{Result: &cvassist.Result{
		SchemaVersion: 1, Requirements: []cvassist.Requirement{},
		Suggestions: []cvassist.Suggestion{{TargetRef: "T99", Replacement: "x",
			Reason: "y", CVRefs: []string{"C1"}, JobRefs: []string{}}},
		Questions: []cvassist.Question{}, Findings: []cvassist.Finding{},
	}}
	s.SetCVAssistProvider(fake, "")
	preview, err := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CVAssistSuggest(ctx, id, preview.PreviewID, true); err == nil {
		t.Fatal("invalid output accepted")
	} else {
		var aiErr *AIError
		if !errors.As(err, &aiErr) || aiErr.Code != "rejected" || aiErr.Status != 502 {
			t.Fatalf("rejected err = %v", err)
		}
	}
	// Turning the feature off leaves accepted/manual paths usable.
	s.SetCVAssistProvider(nil, "")
	if _, err := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc)); err == nil {
		t.Fatal("preview allowed after disable")
	}
	draft, err := s.JobCVDraft(ctx, id, "master")
	if err != nil || !draft.Exists {
		t.Fatalf("manual draft after disable = %+v, %v", draft, err)
	}
}

func TestCVAssistOversizedPreview(t *testing.T) { // T10
	s, id, doc := aiSvc(t)
	ctx := context.Background()
	s.SetCVAssistProvider(&cvassist.FakeProvider{}, "")
	for i := 0; i < 5; i++ {
		doc.Sections[0].Items[0].Bullets = append(doc.Sections[0].Items[0].Bullets,
			strings.Repeat("x", 4000))
	}
	if _, err := s.SaveJobCVDraft(ctx, id, doc, 1); err != nil {
		t.Fatal(err)
	}
	req := aiPreviewReq(doc)
	req.Revision = 2
	preview, err := s.CVAssistPreviewFor(ctx, id, req)
	if err != nil {
		t.Fatal(err)
	}
	if !preview.Oversized || preview.PreviewID != "" {
		t.Fatalf("oversized preview = %+v", preview)
	}
}

func TestCVAssistCrossBoardAndProviderErrors(t *testing.T) { // T07 T08
	s, id, doc := aiSvc(t)
	ctx := context.Background()
	fake := &cvassist.FakeProvider{}
	s.SetCVAssistProvider(fake, "")
	preview, err := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc))
	if err != nil {
		t.Fatal(err)
	}
	// Another board (fresh service) cannot consume this preview.
	other, otherID, _ := aiSvc(t)
	otherFake := &cvassist.FakeProvider{}
	other.SetCVAssistProvider(otherFake, "")
	if _, err := other.CVAssistSuggest(ctx, otherID, preview.PreviewID, true); err == nil {
		t.Fatal("cross-board preview consumed")
	}
	if otherFake.Calls != 0 {
		t.Fatal("cross-board dispatch")
	}
	// Provider failure categories map to localized codes, no retry.
	for kind, want := range map[string]int{
		"timeout": 504, "rate_limited": 429, "auth": 503, "unavailable": 503, "rejected": 502,
	} {
		s2, id2, doc2 := aiSvc(t)
		f2 := &cvassist.FakeProvider{Err: &cvassist.ProviderError{Kind: kind, Status: 500}}
		s2.SetCVAssistProvider(f2, "")
		p2, err := s2.CVAssistPreviewFor(ctx, id2, aiPreviewReq(doc2))
		if err != nil {
			t.Fatal(err)
		}
		_, err = s2.CVAssistSuggest(ctx, id2, p2.PreviewID, true)
		var aiErr *AIError
		if !errors.As(err, &aiErr) || aiErr.Status != want {
			t.Errorf("kind %s: err=%v want status %d", kind, err, want)
		}
		if f2.Calls != 1 {
			t.Errorf("kind %s: calls=%d, want 1", kind, f2.Calls)
		}
	}
}

func TestCVAssistCommitAndVersionIsolation(t *testing.T) { // T11 T12
	s, id, doc := aiSvc(t)
	ctx := context.Background()
	fake := &cvassist.FakeProvider{}
	s.SetCVAssistProvider(fake, "")
	preview, err := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc))
	if err != nil {
		t.Fatal(err)
	}
	// Committing during an outstanding preview freezes the reviewed
	// draft; the preview then goes stale (current version changed).
	_, version, err := s.CommitCVDraft(ctx, id, 0, 1, "ai-commit-1")
	if err != nil || version != 1 {
		t.Fatalf("commit = v%d, %v", version, err)
	}
	if _, err := s.CVAssistSuggest(ctx, id, preview.PreviewID, true); err == nil {
		t.Fatal("preview dispatched after commit changed current version")
	}
	if fake.Calls != 0 {
		t.Fatal("stale-after-commit dispatch")
	}
	// Replay returns the original version, no new slot.
	_, version, err = s.CommitCVDraft(ctx, id, 0, 1, "ai-commit-1")
	if err != nil || version != 1 {
		t.Fatalf("replay = v%d, %v", version, err)
	}
	// Later draft edits never leak into the committed version (T12).
	edited := doc
	edited.Basics.Headline = "Later draft headline"
	if _, err := s.SaveJobCVDraft(ctx, id, edited, 1); err != nil {
		t.Fatal(err)
	}
	committed, info, err := s.CVVersionDocument(ctx, id, 1)
	if err != nil || !info.Current {
		t.Fatalf("version doc = %+v, %v", info, err)
	}
	if committed.Basics.Headline != "Automation Engineer" {
		t.Fatal("later draft leaked into committed version")
	}
}

func TestCVAssistBriefsUnchanged(t *testing.T) { // T14
	s, id, _ := aiSvc(t)
	ctx := context.Background()
	s.SetCVAssistProvider(&cvassist.FakeProvider{}, "")
	brief, err := s.CVBrief(ctx, id)
	if err != nil || brief.Kind != "cv" || !strings.Contains(brief.Instructions, "never invent") {
		t.Fatalf("brief = %+v, %v", brief, err)
	}
}

// Regression (e57691d owner review): inputs changed during the
// provider call return 409 with zero suggestions; an unsavable
// headline is never offered as applicable.
type freshnessProvider func(context.Context, cvassist.Request) (cvassist.Result, error)

func (p freshnessProvider) Suggest(ctx context.Context, req cvassist.Request) (cvassist.Result, error) {
	return p(ctx, req)
}

func TestCVAssistFreshnessAfterDispatch(t *testing.T) {
	for _, mode := range []string{"control", "job", "draft", "headline"} {
		t.Run(mode, func(t *testing.T) {
			s, id, doc := aiSvc(t)
			ctx := t.Context()
			s.SetCVAssistProvider(freshnessProvider(func(ctx context.Context, r cvassist.Request) (cvassist.Result, error) {
				if mode == "job" {
					j, e := s.GetJob(ctx, id)
					if e != nil {
						t.Fatal(e)
					}
					j.FullJD = "Completely different posting for a Go developer."
					if e = s.st.Update(ctx, j, time.Now()); e != nil {
						t.Fatal(e)
					}
					read, e := s.GetJob(ctx, id)
					if e != nil || read.FullJD != j.FullJD {
						t.Fatal("test setup failed")
					}
				}
				if mode == "draft" {
					doc.Basics.Summary = "A different edit from the second tab."
					if _, e := s.SaveJobCVDraft(ctx, id, doc, 1); e != nil {
						t.Fatal(e)
					}
				}
				out := cvassist.Result{SchemaVersion: 1, Requirements: []cvassist.Requirement{}, Questions: []cvassist.Question{}, Findings: []cvassist.Finding{}, Suggestions: []cvassist.Suggestion{}}
				target := ""
				ref := ""
				for k, b := range r.Projection.Targets {
					if b.Kind == cvassist.TargetHeadline {
						target = k
					}
				}
				for k, txt := range r.Projection.Evidence.CV {
					if txt == doc.Basics.Headline {
						ref = k
					}
				}
				if target == "" || ref == "" {
					t.Fatal("fixture needs a headline")
				}
				text := "Automation engineer"
				if mode == "headline" {
					text = strings.Repeat("automation ", 29)
				}
				out.Suggestions = append(out.Suggestions, cvassist.Suggestion{TargetRef: target, Replacement: text, Reason: "Shorter", CVRefs: []string{ref}, JobRefs: []string{}})
				return out, nil
			}), "")
			p, e := s.CVAssistPreviewFor(ctx, id, aiPreviewReq(doc))
			if e != nil {
				t.Fatal(e)
			}
			out, e := s.CVAssistSuggest(ctx, id, p.PreviewID, true)
			switch mode {
			case "control":
				if e != nil || len(out.Suggestions) != 1 {
					t.Fatalf("control failed %v", e)
				}
			case "job", "draft":
				var ai *AIError
				if !errors.As(e, &ai) || ai.Status != 409 || len(out.Suggestions) > 0 {
					t.Errorf("input changed during provider call, expected 409 without suggestions; got %v and %d suggestions", e, len(out.Suggestions))
				}
			case "headline":
				if len(out.Suggestions) > 0 {
					doc.Basics.Headline = out.Suggestions[0].Replacement
					if err := doc.Validate(); err != nil {
						t.Errorf("offered an invalid headline: %v", err)
					}
				}
			}
		})
	}
}
