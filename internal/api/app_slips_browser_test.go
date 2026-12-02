//go:build browser

package api

import (
	"context"
	"slices"
	"testing"

	"github.com/go-rod/rod/lib/input"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/service"
)

// The four screen slips the owner asked fixed on 2026-12-02 (Q21).

// Notes typed just before switching to another job are saved, not dropped.
func TestAppNotesSavedWhenLeavingAtOnce(t *testing.T) {
	st, url, ids := actionsBoard(t, []jobs.Job{
		{Title: "Accountant", Company: "Hoa Sen", Status: "saved"},
		{Title: "Cashier", Status: "saved"},
	})
	page := appPage(t, url, 1280)
	clickText(page, "[data-job]", "Accountant")
	page.MustElement("section[aria-label='Accountant']")
	clickText(page, "button", "My notes")
	page.MustElement(`textarea[aria-label="My notes"]`).MustInput("Call Ms Lan on Monday")
	clickText(page, "[data-job]", "Cashier") // well within half a second
	page.MustElement("section[aria-label='Cashier']")
	waitUntil(t, func() bool { return getJob(t, st, ids[0]).Notes == "Call Ms Lan on Monday" }, "the last notes were dropped on leaving the job")
}

// Edit details keeps what is typed when the board refreshes under it.
func TestAppEditDetailsKeepsTypingOnRefresh(t *testing.T) {
	_, svc, url := appBoard(t, []jobs.Job{{Title: "Accountant", Company: "Hoa Sen", Status: "saved"}})
	page := appPage(t, url, 1280)
	clickText(page, "[data-job]", "Accountant")
	page.MustElement("section[aria-label='Accountant']")
	openMoreMenu(page)
	clickText(page, "[role=menu][data-state=open] [role=menuitem]", "Edit details")
	title := page.MustElementR("label", "^Title").MustElement("input")
	title.MustSelectAllText().MustInput("Chief accountant")

	list, _ := svc.ListJobs(context.Background(), service.ListFilter{})
	notes := "changed in another tab"
	if _, err := svc.UpdateJob(context.Background(), list[0].ID, service.Patch{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	// The refresh has arrived once the notes' "Saved as you type" hint is gone.
	page.MustWait(`() => !document.querySelector("section[aria-label='Accountant']").textContent.includes("Saved as you type")`)
	if got := title.MustProperty("value").Str(); got != "Chief accountant" {
		t.Fatalf("Edit details refilled while open: title %q", got)
	}
}

// Closing the profile, or opening Location from it, asks before dropping
// unsaved edits; with nothing unsaved it just closes.
func TestAppProfileAsksBeforeDroppingEdits(t *testing.T) {
	ctx := context.Background()
	page, svc := settingsApp(t, appJobs(), 1280, nil)
	openWin(t, page, "^Your profile$", "Your profile")
	tap(page, "[role=dialog] button", "^Close$")
	page.MustWait(`() => !document.querySelector("[role=dialog]") && !document.querySelector("[role=alertdialog]")`)

	openWin(t, page, "^Your profile$", "Your profile")
	page.MustElement("[role=dialog] input[data-tags-input]").MustInput("Kế toán")
	page.Keyboard.MustType(input.Enter)
	tap(page, "[role=dialog] button", "^Close$")
	page.MustElementR("[role=alertdialog]", "Drop your unsaved changes")
	tap(page, "[role=alertdialog] button", "^Cancel$")
	page.MustWait(`() => !document.querySelector("[role=alertdialog]")`)
	winTitled(page, "Your profile").MustElementR("*", "Kế toán")

	tap(page, "[role=dialog] button", "set your location")
	page.MustElementR("[role=alertdialog]", "Drop your unsaved changes")
	tap(page, "[role=alertdialog] button", "^Drop changes$")
	winTitled(page, "Your location")
	if f, _, _ := svc.ProfileFormNow(ctx); slices.Contains(f.Roles, "Kế toán") {
		t.Fatal("dropped edits were saved")
	}
}

// Holding X in "Go through them" closes one job, not job after job.
func TestAppQuickReviewIgnoresAHeldKey(t *testing.T) {
	st, _, url := appBoard(t, appJobs())
	page := appPage(t, url, 1280)
	clickText(page, "button", "Go through them one by one")
	page.MustElementR("[role=dialog]", "1 of 3")
	page.Keyboard.MustType('x')
	page.MustElementR("[role=dialog]", "2 of 3")
	page.MustEval(`() => { for (let i = 0; i < 5; i++) dispatchEvent(new KeyboardEvent("keydown", { key: "x", repeat: true })) }`)
	page.MustElementR("[role=dialog]", "2 of 3")
	waitUntil(t, func() bool {
		n := 0
		for _, title := range []string{"Accountant", "Cashier", "Unrated clerk"} {
			if jobStatus(t, st, title) == "closed" {
				n++
			}
		}
		return n == 1
	}, "not exactly one job closed")
	if page.MustHasR("[role=dialog]", "3 of 3") {
		t.Fatal("the held key moved on")
	}
}
