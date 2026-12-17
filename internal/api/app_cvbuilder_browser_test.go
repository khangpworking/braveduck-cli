//go:build browser

package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/service"
)

// Create a master CV from scratch, tailor it to a job, save version 1.
func TestAppCVBuilder(t *testing.T) {
	ctx := context.Background()
	page, svc := settingsApp(t, []jobs.Job{{Title: "Go Engineer", Company: "Duck Co", Status: "saved",
		FullJD: "Go and Kubernetes", URL: "https://example.com/j/1"}}, 1280, nil)

	openWin(t, page, "^My CV$", "My CV")
	page.MustElementR("[role=dialog] [data-cv-status]", "Add your CV")
	page.MustEval(`() => [...document.querySelectorAll("[role=dialog] button")].find(b => b.textContent.trim() === "Create CV").click()`)
	page.MustElementR("[role=dialog] h2", "^Master CV$")
	name := page.MustElementR("[role=dialog] label", "Full name").MustElement("input")
	name.MustInput("Nguyễn Văn A")
	waitUntil(t, func() bool {
		st, err := svc.MasterCV(ctx)
		return err == nil && st.Exists && st.Document.Basics.Name == "Nguyễn Văn A"
	}, "master CV was not autosaved")
	page.MustEval(`() => [...document.querySelectorAll("[role=dialog] button")].find(b => b.textContent.trim() === "Close").click()`)
	page.MustWait(`() => ![...document.querySelectorAll("[role=dialog] h2")].some(h => h.textContent === "Master CV")`)

	clickText(page, "button", "CV and email for this job")
	clickText(page, "button", "Tailor CV")
	page.MustElementR("[role=dialog] h2", "^Tailor CV$")
	page.MustEval(`() => [...document.querySelectorAll("[role=dialog] button")].find(b => b.textContent.trim() === "My master CV").click()`)
	waitUntil(t, func() bool {
		el, err := page.ElementR("[role=dialog] label", "Full name")
		if err != nil {
			return false
		}
		in, err := el.Element("input")
		return err == nil && strings.Contains(in.MustProperty("value").String(), "Nguyễn")
	}, "job draft was not seeded from master")
	page.MustEval(`() => [...document.querySelectorAll("[role=dialog] button")].find(b => b.textContent.trim() === "Save version").click()`)
	toastSays(page, "Version 1 saved")
}

// Mobile width, Vietnamese UI: create a master CV at 375px with no
// horizontal overflow, and the autosave lands.
func TestAppCVBuilderMobileVietnamese(t *testing.T) {
	t.Setenv("BRAVEDUCK_LANG", "vi")
	ctx := context.Background()
	page, svc := settingsApp(t, []jobs.Job{{Title: "Go Engineer", Company: "Duck Co", Status: "saved",
		URL: "https://example.com/j/1"}}, 375, nil)
	tap(openSettings(page, "Cài đặt"), "button", "^CV của bạn$")
	winTitled(page, "CV của bạn")
	page.MustElementR("[role=dialog] button", "Tạo CV")
	page.MustEval(`() => [...document.querySelectorAll("[role=dialog] button")].find(b => b.textContent.trim() === "Tạo CV").click()`)
	page.MustElementR("[role=dialog] h2", "^CV gốc$")
	name := page.MustElementR("[role=dialog] label", "Họ và tên").MustElement("input")
	name.MustInput("Nguyễn Văn A")
	waitUntil(t, func() bool {
		st, err := svc.MasterCV(ctx)
		return err == nil && st.Exists && st.Document.Basics.Name == "Nguyễn Văn A"
	}, "mobile master CV was not autosaved")
	overflow := page.MustEval(`() => document.documentElement.scrollWidth - document.documentElement.clientWidth`).Int()
	if overflow > 1 {
		t.Fatalf("horizontal overflow at 375px: %dpx", overflow)
	}
}

// --- Review e10e9b4 regressions: Save version binds to click-time
// content, and a lost commit response never mislabels the draft. ---

// openBlankTailor opens the job copy editor starting from Blank and
// returns the page, service and the Full name input.
func openBlankTailor(t *testing.T) (*rod.Page, *service.Service, *rod.Element) {
	t.Helper()
	page, svc := settingsApp(t, []jobs.Job{{Title: "Go engineer", Company: "Duck Co", Status: "saved",
		URL: "https://example.com/job"}}, 1280, nil)
	page = page.Timeout(20 * time.Second)
	clickText(page, "button", "CV and email for this job")
	clickText(page, "button", "Tailor CV")
	page.MustElementR("[role=dialog] h2", "^Tailor CV$")
	tap(page, "[role=dialog] button", "^Blank$")
	name := page.MustElementR("[role=dialog] label", "Full name").MustElement("input")
	return page, svc, name
}

// delayDraftPut holds the first successful draft PUT response (the server
// has saved; the browser has not seen it) until window.release() runs.
func delayDraftPut(page *rod.Page) {
	page.MustEval(`()=>{
 const real=window.fetch.bind(window)
 window.calls=[]
 let used=false
 window.fetch=async (u,o)=>{
   const res=await real(u,o)
   if(String(u).endsWith('/cv/commit')) window.calls.push(res.status)
   if(!used && String(u).endsWith('/cv/draft') && o?.method==='PUT' && res.ok){
     used=true
     await new Promise(resolve=>{window.release=resolve})
   }
   return res
 }
 }`)
}

func draftState(t *testing.T, svc *service.Service) service.CVDocState {
	t.Helper()
	draft, err := svc.JobCVDraft(context.Background(), 1, "blank")
	if err != nil {
		t.Fatal(err)
	}
	return draft
}

func warningShown(page *rod.Page) bool {
	return page.MustEval(`()=>document.body.innerText.includes("The draft differs from the committed version")`).Bool()
}

// Editing after clicking Save version, while the draft flush is still in
// flight, must not silently freeze the newer edits: the commit is
// cancelled, the newest edits stay autosaved as a draft, and an explicit
// second Save version (after re-review) freezes them.
func TestAppCVSaveVersionEditDuringSaveCancels(t *testing.T) {
	page, svc, name := openBlankTailor(t)
	delayDraftPut(page)
	name.MustInput("Alpha")
	tap(page, "[role=dialog] button", "^Save version$")
	page.MustWait(`()=>!!window.release`)
	name.MustSelectAllText().MustInput("Beta")
	page.MustWait(`()=>document.body.innerText.includes("Unsaved changes")`)
	page.MustEval(`()=>window.release()`)
	toastSays(page, "no version was saved")
	draft := draftState(t, svc)
	if draft.Document.Basics.Name != "Beta" || draft.CurrentVersion != 0 {
		t.Fatalf("after edit-during-save draft=%q current=v%d, want Beta draft and no version",
			draft.Document.Basics.Name, draft.CurrentVersion)
	}
	if warningShown(page) {
		t.Fatal("difference warning shown with no committed version")
	}
	// Explicit new save intent after re-review freezes Beta as v1.
	tap(page, "[role=dialog] button", "^Save version$")
	toastSays(page, "Version 1 saved")
	draft = draftState(t, svc)
	version, _, err := svc.CVVersionDocument(context.Background(), 1, 1)
	if err != nil || version.Basics.Name != "Beta" || draft.CurrentVersion != 1 {
		t.Fatalf("explicit re-save v1=%q current=v%d err=%v", version.Basics.Name, draft.CurrentVersion, err)
	}
	if warningShown(page) {
		t.Fatal("difference warning shown when draft equals v1")
	}
}

// Undo while Save version is waiting cancels the commit the same way.
func TestAppCVSaveVersionUndoDuringSaveCancels(t *testing.T) {
	page, svc, name := openBlankTailor(t)
	delayDraftPut(page)
	name.MustInput("Alpha")
	tap(page, "[role=dialog] button", "^Save version$")
	page.MustWait(`()=>!!window.release`)
	page.MustElement(`[aria-label="Undo"]`).MustClick()
	page.MustWait(`()=>document.body.innerText.includes("Unsaved changes")`)
	page.MustEval(`()=>window.release()`)
	toastSays(page, "no version was saved")
	draft := draftState(t, svc)
	if draft.CurrentVersion != 0 || draft.Document.Basics.Name == "Alpha" {
		t.Fatalf("after undo-during-save draft=%q current=v%d, want undone draft and no version",
			draft.Document.Basics.Name, draft.CurrentVersion)
	}
}

// Restoring an old version into the draft while Save version is waiting
// cancels the commit: the restored content stays a draft and no new
// version is created from it without a fresh explicit save.
func TestAppCVSaveVersionRestoreDuringSaveCancels(t *testing.T) {
	page, svc, name := openBlankTailor(t)
	name.MustInput("Alpha")
	tap(page, "[role=dialog] button", "^Save version$")
	toastSays(page, "Version 1 saved")
	name.MustSelectAllText().MustInput("Beta")
	waitUntil(t, func() bool {
		d, err := svc.JobCVDraft(context.Background(), 1, "blank")
		return err == nil && d.Document.Basics.Name == "Beta"
	}, "Beta draft was not autosaved")
	delayDraftPut(page)
	tap(page, "[role=dialog] button", "^Save version$")
	page.MustWait(`()=>!!window.release`)
	tap(page, "[role=dialog] button", "^Restore to draft$")
	page.MustWait(`()=>document.body.innerText.includes("Unsaved changes")`)
	page.MustEval(`()=>window.release()`)
	toastSays(page, "no version was saved")
	draft := draftState(t, svc)
	if draft.CurrentVersion != 1 || draft.Document.Basics.Name != "Alpha" {
		t.Fatalf("after restore-during-save draft=%q current=v%d, want restored Alpha draft, still v1",
			draft.Document.Basics.Name, draft.CurrentVersion)
	}
	if warningShown(page) {
		t.Fatal("difference warning shown when restored draft equals v1")
	}
}

// A commit whose response is lost, then retried after further edits,
// returns the original version: the UI must say it was already saved,
// keep the newest edits as a draft, and show the difference warning
// against the server snapshot. Only a further explicit Save version
// creates the next version.
func TestAppCVSaveVersionLostResponseRetry(t *testing.T) {
	page, svc, name := openBlankTailor(t)
	page.MustEval(`()=>{
 const real=window.fetch.bind(window)
 window.calls=[]
 let used=false
 window.fetch=async (u,o)=>{
   const res=await real(u,o)
   if(String(u).endsWith('/cv/commit')) {
      window.calls.push(res.status)
      if(!used && res.ok){used=true;window.dropped=true;throw new TypeError('simulated response loss')}
   }
   return res
 }
 }`)
	name.MustInput("Alpha")
	tap(page, "[role=dialog] button", "^Save version$")
	page.MustWait(`()=>window.dropped===true`)
	name.MustSelectAllText().MustInput("Beta")
	page.MustWait(`()=>document.body.innerText.includes("Unsaved changes")`)
	tap(page, "[role=dialog] button", "^Save version$")
	page.MustWait(`()=>window.calls.length===2`)
	toastSays(page, "already saved")
	page.MustWait(`()=>document.body.innerText.includes("The draft differs from the committed version")`)
	draft := draftState(t, svc)
	version, _, err := svc.CVVersionDocument(context.Background(), 1, draft.CurrentVersion)
	if err != nil || draft.CurrentVersion != 1 || version.Basics.Name != "Alpha" ||
		draft.Document.Basics.Name != "Beta" {
		t.Fatalf("after lost-response retry draft=%q current=v%d(%q) err=%v, want Beta draft over v1 Alpha",
			draft.Document.Basics.Name, draft.CurrentVersion, version.Basics.Name, err)
	}
	// Explicit new save intent creates v2 with Beta and clears the warning.
	tap(page, "[role=dialog] button", "^Save version$")
	waitUntil(t, func() bool {
		d, err := svc.JobCVDraft(context.Background(), 1, "blank")
		return err == nil && d.CurrentVersion == 2
	}, "explicit save after replay did not create v2")
	page.MustWait(`()=>!document.body.innerText.includes("The draft differs from the committed version")`)
	version, _, err = svc.CVVersionDocument(context.Background(), 1, 2)
	if err != nil || version.Basics.Name != "Beta" {
		t.Fatalf("v2=%q err=%v, want Beta", version.Basics.Name, err)
	}
}

// A missing legacy file must not silently substitute the master. Keep
// the source picker usable so the user can choose it explicitly.
func TestAppCVCurrentMissingAfterRestore(t *testing.T) {
	ctx := context.Background()
	page, svc := settingsApp(t, []jobs.Job{{Title: "Go engineer", Company: "Duck Co", Status: "saved", URL: "https://example.com/job"}}, 1280, func(svc *service.Service) {
		m, err := svc.MasterCV(ctx)
		if err != nil {
			t.Fatal(err)
		}
		m.Document.Basics.Name = "Master only"
		if _, err := svc.SaveMasterCV(ctx, m.Document, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SubmitCV(ctx, 1, "# Tailored CV\n\nPreviously reviewed experience and qualifications for the role."); err != nil {
			t.Fatal(err)
		}
		svc.SetDataDir(t.TempDir())
	})
	page = page.Timeout(15 * time.Second)
	clickText(page, "button", "CV and email for this job")
	clickText(page, "button", "Tailor CV")
	page.MustElementR("[role=dialog] h2", "^Tailor CV$")
	tap(page, "[role=dialog] button", "^Current version$")
	toastSays(page, "Could not load the current CV")
	if d := draftState(t, svc); d.Exists || d.CurrentVersion != 1 {
		t.Fatal("failed read changed the draft or version")
	}
	tap(page, "[role=dialog] button", "^My master CV$")
	name := page.MustElementR("[role=dialog] label", "Full name").MustElement("input")
	if got := name.MustProperty("value").String(); got != "Master only" {
		t.Fatalf("explicit master selection returned %q", got)
	}
}
