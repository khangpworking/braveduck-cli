//go:build browser

package api

import (
	"context"
	"strings"
	"testing"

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
