//go:build browser

package api

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/service"
)

// Leftovers 2026-12-03: screen slips that could mislead or lose data.

// hijack sends requests whose URL matches pattern through handle, which
// may delay or answer them; the router stops with the test.
func hijack(t *testing.T, page *rod.Page, pattern string, handle func(*rod.Hijack)) {
	t.Helper()
	router := page.HijackRequests()
	router.MustAdd(pattern, handle)
	go router.Run()
	t.Cleanup(func() { _ = router.Stop() })
}

// A move in "Go through them" that does not save is not counted, and the
// end screen names the job.
func TestAppQuickReviewShowsAFailedMove(t *testing.T) {
	ctx := context.Background()
	_, svc, url := appBoard(t, appJobs())
	page := appPage(t, url, 1280)
	clickText(page, "button", "Go through them one by one")
	first := page.MustElement("[role=dialog] [data-review-job]")
	id, err := strconv.ParseInt(*first.MustAttribute("data-review-job"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	gone, err := svc.DeleteJob(ctx, id) // deleted elsewhere: the move will fail
	if err != nil {
		t.Fatal(err)
	}
	page.Keyboard.MustType('x')
	page.MustElementR("[role=dialog]", "2 of 3")
	page.Keyboard.MustType('l')
	page.MustElementR("[role=dialog]", "3 of 3")
	page.Keyboard.MustType('l')
	page.MustElement("[role=dialog] [data-review-done]")
	failed := page.MustElement("[role=dialog] [data-review-failed]")
	if !strings.Contains(failed.MustText(), gone.Title) {
		t.Fatalf("end screen names %q, want %q", failed.MustText(), gone.Title)
	}
	waitText(t, page.MustElement("[role=dialog] [data-review-done]"), "skipped 0")
}

// Closing Add a job while it is still reading the posting adds the job but
// leaves the selection on the job the user is looking at.
func TestAppAddJobClosedWhileReadingKeepsSelection(t *testing.T) {
	st, _, url := appBoard(t, appJobs())
	page := appPage(t, url, 1280)
	hijack(t, page, "*/api/jobs", func(h *rod.Hijack) {
		if h.Request.Method() == "POST" {
			time.Sleep(1500 * time.Millisecond)
		}
		h.ContinueRequest(&proto.FetchContinueRequest{})
	})
	clickText(page, "[data-job]", "Cashier")
	page.MustElement("section[aria-label='Cashier']")
	before := len(must(st.List(context.Background(), service.ListFilter{})))

	page.Keyboard.MustType('n')
	page.MustElement(`[role=dialog] textarea[aria-label="Link or text of the posting"]`).
		MustInput("Kế toán kho tại Bình Dương\nLương 12 triệu, làm giờ hành chính, có xe đưa đón.")
	tap(page, "[role=dialog] button", "^Add$")
	page.MustElementR("[role=dialog] button", "Reading the posting")
	page.Keyboard.MustType(input.Escape)
	page.MustWait(`() => !document.querySelector("[role=dialog]")`)

	waitUntil(t, func() bool { return len(must(st.List(context.Background(), service.ListFilter{}))) == before+1 }, "the job was not added")
	toastSays(page, "Added to Saved")
	time.Sleep(300 * time.Millisecond) // the success handler has run
	if !page.MustHas("section[aria-label='Cashier']") {
		t.Fatal("closing Add while it was reading still moved the selection to the new job")
	}
}

// A location fix that arrives after the user picked a place does not
// replace it; a blank maximum commute is not saved as "keep the old one".
func TestAppLocationLateFixAndBlankMax(t *testing.T) {
	ctx := context.Background()
	page, svc := settingsApp(t, appJobs(), 1280, func(svc *service.Service) { svc.SetGeocoder(boardFakeGeo{}) })
	// The browser's location answers only when the test says so.
	page.MustEval(`() => Object.defineProperty(navigator, "geolocation", { configurable: true, value: {
		getCurrentPosition: ok => { window.__fix = () => ok({ coords: { latitude: 10.7725, longitude: 106.698 } }) },
	} })`)
	openWin(t, page, "^Your location$", "Your location")
	tap(page, "[role=dialog] button", "Use my current location")
	page.MustWait(`() => typeof window.__fix === "function"`)

	page.MustElement(`[role=dialog] input[aria-label="Search an address"]`).MustInput("Landmark 81")
	tap(page, "[role=dialog] button", "^Search$")
	tap(page, "[role=dialog] [data-places] button", "Bình Thạnh")
	page.MustElementR("[role=dialog] [data-picked]", "Landmark 81")
	page.MustEval(`() => window.__fix()`)
	time.Sleep(200 * time.Millisecond)
	if txt := page.MustElement("[role=dialog] [data-picked]").MustText(); !strings.Contains(txt, "Landmark 81") {
		t.Fatalf("a late location fix replaced the picked place: %q", txt)
	}

	page.MustElement("[role=dialog] #max-km").MustSelectAllText().MustInput("")
	page.Keyboard.MustType(input.Backspace)
	tap(page, "[role=dialog] button", "^Save$")
	toastSays(page, "maximum commute from 1 to 500")
	time.Sleep(300 * time.Millisecond)
	if l := must(svc.GetLocation(ctx)); l.Set {
		t.Fatalf("saved with a blank maximum commute: %+v", l)
	}
}

// A profile being edited keeps its edits when a background refetch (after
// a live update) fails, instead of turning into "Couldn't load".
func TestAppProfileKeepsEditsWhenARefetchFails(t *testing.T) {
	ctx := context.Background()
	page, svc := settingsApp(t, []jobs.Job{{Title: "Accountant", Status: "saved"}}, 1280, nil)
	var failing atomic.Bool
	var failed atomic.Int32
	hijack(t, page, "*/api/profile*", func(h *rod.Hijack) {
		if failing.Load() && h.Request.Method() == "GET" {
			failed.Add(1)
			h.Response.SetHeader("Content-Type", "application/json").SetBody(`{"error":"the server hiccuped"}`)
			h.Response.Payload().ResponseCode = 500
			return
		}
		h.ContinueRequest(&proto.FetchContinueRequest{})
	})
	openWin(t, page, "^Your profile$", "Your profile")
	page.MustElement("[role=dialog] input[data-tags-input]").MustInput("Kế toán")
	page.Keyboard.MustType(input.Enter)
	winTitled(page, "Your profile").MustElementR("*", "Kế toán")

	failing.Store(true)
	list := must(svc.ListJobs(ctx, service.ListFilter{}))
	notes := "changed in another tab"
	if _, err := svc.UpdateJob(ctx, list[0].ID, service.Patch{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	// The board retries a failed fetch once (main.tsx), then shows the error.
	waitUntil(t, func() bool { return failed.Load() >= 4 }, "the profile was not fetched again, and retried, after the live update")
	time.Sleep(500 * time.Millisecond) // the failed answer has been shown, if it is shown
	win := winTitled(page, "Your profile")
	if strings.Contains(win.MustText(), "Couldn't load your profile") {
		t.Fatal("a failed background refetch replaced the profile editor and dropped its edits")
	}
	if !strings.Contains(win.MustText(), "Kế toán") {
		t.Fatal("the unsaved tag is gone")
	}
}
