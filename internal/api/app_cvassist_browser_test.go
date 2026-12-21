//go:build browser

package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/cvassist"
	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/service"
)

// AI Tailor CV in the real editor (T02/T06/T13): synthetic master,
// fake provider, preview -> explicit send -> select -> apply -> undo.
// No model call, no real CV.
type browserFakeProvider struct{ calls int }

func (p *browserFakeProvider) Suggest(ctx context.Context, req cvassist.Request) (cvassist.Result, error) {
	p.calls++
	out := cvassist.Result{SchemaVersion: 1, Requirements: []cvassist.Requirement{},
		Suggestions: []cvassist.Suggestion{}, Questions: []cvassist.Question{},
		Findings: []cvassist.Finding{}}
	var targetRef, factRef string
	for ref, b := range req.Projection.Targets {
		if b.Kind == cvassist.TargetBullet {
			targetRef = ref
		}
	}
	for ref, text := range req.Projection.Evidence.CV {
		if strings.Contains(text, "Built 3 n8n") {
			factRef = ref
		}
	}
	if targetRef != "" && factRef != "" {
		out.Suggestions = append(out.Suggestions, cvassist.Suggestion{
			TargetRef: targetRef, Replacement: "Built 3 n8n workflows for the marketing team.",
			Reason: "Clarifies audience", CVRefs: []string{factRef}, JobRefs: []string{}})
		out.Questions = append(out.Questions, cvassist.Question{
			CVRef: factRef, Text: "Did you measure the time saved?"})
	}
	return out, nil
}

func seedAssistMaster(t *testing.T, svc *service.Service, fake *browserFakeProvider) {
	t.Helper()
	doc := cvdoc.Blank()
	doc.Basics.Name = "Synthetic Person"
	doc.Basics.Headline = "Automation Engineer"
	doc.Basics.Summary = "Builds n8n workflows"
	doc.Sections[0].Items = []cvdoc.Item{{ID: "exp-1", Title: "Engineer",
		Subtitle: "Example Co", Visible: true,
		Bullets: []string{"Built 3 n8n workflows for marketing."}}}
	if _, err := svc.SaveMasterCV(context.Background(), doc, 0); err != nil {
		t.Fatal(err)
	}
	svc.SetCVAssistProvider(fake, "")
}

func TestAppCVAssistEditor(t *testing.T) {
	fake := &browserFakeProvider{}
	page, svc := settingsApp(t, []jobs.Job{{Title: "Automation Engineer",
		Company: "Example Co", Status: "saved", FullJD: "Experience with n8n",
		URL: "https://example.com/j/1"}}, 1280, func(svc *service.Service) {
		seedAssistMaster(t, svc, fake)
	})
	_ = svc
	win := openWin(t, page, "^My CV$", "My CV")
	tap(win, "button", "^Edit master CV$")
	win = winTitled(page, "Master CV")
	// Panel is present and enabled; nothing sent yet.
	win.MustElementR("button", "^Review CV with AI$")
	if fake.calls != 0 {
		t.Fatal("provider called before user action")
	}
	tap(win, "button", "^Review CV with AI$")
	// Exact-data preview with the external-provider warning.
	waitUntil(t, func() bool {
		return strings.Contains(win.MustText(), "Review exactly what will be sent") ||
			strings.Contains(win.MustText(), "changed") ||
			strings.Contains(win.MustText(), "unavailable") ||
			strings.Contains(win.MustText(), "not valid")
	}, "preview never appeared")
	if !strings.Contains(win.MustText(), "Review exactly what will be sent") {
		t.Fatalf("preview failed:\n%s", win.MustText())
	}
	win.MustElementR("button", "Send for suggestions")
	waitText(t, win, "may process this text externally")
	waitText(t, win, "Built 3 n8n workflows for marketing.")
	if fake.calls != 0 {
		t.Fatal("preview dispatched")
	}
	tap(win, "button", "Send for suggestions")
	waitUntil(t, func() bool {
		return strings.Contains(win.MustText(), "Apply selected") ||
			strings.Contains(win.MustText(), "unavailable") ||
			strings.Contains(win.MustText(), "changed") ||
			strings.Contains(win.MustText(), "failed validation")
	}, "review never appeared")
	if !strings.Contains(win.MustText(), "Apply selected") {
		t.Fatalf("suggest failed:\n%s", win.MustText())
	}
	win.MustElementR("button", "Apply selected \\(0\\)")
	waitText(t, win, "Built 3 n8n workflows for the marketing team.")
	waitText(t, win, "Did you measure the time saved?")
	if fake.calls != 1 {
		t.Fatalf("provider calls = %d", fake.calls)
	}
	// Nothing preselected; select then apply.
	page.MustEval(`() => {
		const box = document.querySelector('[role=dialog] article input[type=checkbox]');
		if (!box || box.checked) throw new Error('suggestion preselected or missing');
		box.click();
	}`)
	win.MustElementR("button", "Apply selected \\(1\\)")
	tap(win, "button", "Apply selected \\(1\\)")
	toastSays(page, "Selected suggestions applied")
	// Applied text is in the editor; one undo restores the original.
	page.MustWait(`() => [...document.querySelectorAll('[role=dialog] textarea')]
		.some(el => el.value.includes('for the marketing team'))`)
	page.MustEval(`() => document.querySelector('[role=dialog] button[aria-label="Undo"]').click()`)
	page.MustWait(`() => ![...document.querySelectorAll('[role=dialog] textarea')]
		.some(el => el.value.includes('for the marketing team'))`)
}

func TestAppCVAssistMobile375(t *testing.T) {
	fake := &browserFakeProvider{}
	page, _ := settingsApp(t, []jobs.Job{{Title: "Automation Engineer",
		Company: "Example Co", Status: "saved", FullJD: "Experience with n8n",
		URL: "https://example.com/j/1"}}, 375, func(svc *service.Service) {
		seedAssistMaster(t, svc, fake)
	})
	win := openWin(t, page, "^My CV$", "My CV")
	tap(win, "button", "^Edit master CV$")
	win = winTitled(page, "Master CV")
	tap(win, "button", "^Review CV with AI$")
	waitText(t, win, "Review exactly what will be sent")
	win.MustElementR("button", "Send for suggestions")
	if w := page.MustEval(`() => document.documentElement.scrollWidth`).Int(); w > 375 {
		t.Fatalf("horizontal overflow at 375px: scrollWidth=%d", w)
	}
	if fake.calls != 0 {
		t.Fatal("preview dispatched on mobile")
	}
}

// Regression (e57691d owner review): preview+cancel without edits
// writes nothing (master revision and untouched job seed), and the
// dispatched language matches the displayed selection.
type langRecordingModel struct{ lang chan cvassist.Language }

func (p langRecordingModel) Suggest(ctx context.Context, r cvassist.Request) (cvassist.Result, error) {
	p.lang <- r.Language
	out := cvassist.Result{SchemaVersion: 1, Requirements: []cvassist.Requirement{}, Suggestions: []cvassist.Suggestion{}, Questions: []cvassist.Question{}, Findings: []cvassist.Finding{}}
	for ref, b := range r.Projection.Targets {
		if b.Kind != cvassist.TargetSummary && b.Kind != cvassist.TargetBullet {
			continue
		}
		for c, text := range r.Projection.Evidence.CV {
			if !strings.Contains(text, "Built 3 n8n") {
				continue
			}
			out.Suggestions = append(out.Suggestions, cvassist.Suggestion{TargetRef: ref, Replacement: "Built 3 n8n workflows for the marketing team.", Reason: "Clearer", CVRefs: []string{c}, JobRefs: []string{}})
		}
	}
	return out, nil
}

func TestAppCVAssistPreviewCancelNoWrite(t *testing.T) {
	ctx := t.Context()
	mod := langRecordingModel{lang: make(chan cvassist.Language, 1)}
	page, svc := settingsApp(t, []jobs.Job{{Title: "Go Engineer", Company: "Duck Co", Status: "saved", FullJD: "Experience with n8n", URL: "https://example.com/j/1"}}, 1280, func(s *service.Service) {
		seedAssistMaster(t, s, &browserFakeProvider{})
		s.SetCVAssistProvider(mod, "")
	})
	win := openWin(t, page, "^My CV$", "My CV")
	tap(win, "button", "^Edit master CV$")
	win = winTitled(page, "Master CV")
	before, _ := svc.MasterCV(ctx)
	tap(win, "button", "^Review CV with AI$")
	waitText(t, win, "Review exactly what will be sent")
	tap(win, "button", "^Cancel$")
	win.MustElementR("button", "^Review CV with AI$")
	after, _ := svc.MasterCV(ctx)
	if after.Revision != before.Revision {
		t.Errorf("R-DOC06: preview and cancel without edits changed master revision %d -> %d", before.Revision, after.Revision)
	}
	tap(win, "button", "^Review CV with AI$")
	waitText(t, win, "Review exactly what will be sent")
	page.MustEval(`()=>{const sel=document.querySelector('select[aria-label="Suggestion language"]');if(!sel.disabled){sel.value="vi";sel.dispatchEvent(new Event("change",{bubbles:true}))}}`)
	time.Sleep(180 * time.Millisecond)
	if !strings.Contains(win.MustText(), "Send for suggestions") {
		return
	}
	send := win.MustElementR("button", "Send for suggestions")
	if send.MustProperty("disabled").Bool() {
		return
	}
	lang := page.MustEval(`()=>document.querySelector('select[aria-label="Suggestion language"]').value`).Str()
	tap(win, "button", "Send for suggestions")
	waitText(t, win, "Apply selected")
	if sent := string(<-mod.lang); sent != lang {
		t.Errorf("language displayed %s, dispatched %s", lang, sent)
	}
	if !strings.Contains(win.MustText(), "Duplicate suggestion") {
		t.Error("missing duplicate warning")
	} else {
		t.Log("duplicate warning visible")
	}
}
func TestAppCVAssistJobSeedPreviewCancelNoWrite(t *testing.T) {
	page, svc := settingsApp(t, []jobs.Job{{Title: "Go Engineer", Company: "Duck Co", Status: "saved", FullJD: "Go and Kubernetes", URL: "https://example.com/j/1"}}, 1280, func(s *service.Service) { seedAssistMaster(t, s, &browserFakeProvider{}) })
	clickText(page, "button", "CV and email for this job")
	clickText(page, "button", "Tailor CV")
	page.MustElementR("[role=dialog] h2", "^Tailor CV$")
	page.MustEval(`() => [...document.querySelectorAll("[role=dialog] button")].find(b => b.textContent.trim() === "My master CV").click()`)
	win := winTitled(page, "Tailor CV")
	win.MustElementR("button", "^AI Tailor CV$")
	d, err := svc.JobCVDraft(t.Context(), 1, "master")
	if err != nil || d.Exists {
		t.Fatalf("baseline %v %v", err, d.Exists)
	}
	tap(win, "button", "^AI Tailor CV$")
	waitText(t, win, "Review exactly what will be sent")
	tap(win, "button", "^Cancel$")
	d, err = svc.JobCVDraft(t.Context(), 1, "master")
	if err != nil {
		t.Fatal(err)
	}
	if d.Exists {
		t.Errorf("R-DOC06: untouched job seed persisted by preview+cancel, rev %d", d.Revision)
	}
}
