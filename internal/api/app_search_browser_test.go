//go:build browser

package api

import (
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
)

// Board search must find a job by words that exist only in its transcribed
// image text (the light list omits image_text, so this only passes with
// server-side ?q=), accent-insensitively, on Saved and on Favorites, while
// stage counts keep showing the unfiltered totals.
func TestAppSearchFindsOCRTextOnly(t *testing.T) {
	_, _, url := appBoard(t, []jobs.Job{
		{Title: "Facebook post", Company: "Duck Co", Status: "saved", Favorite: true,
			Images:    []string{"https://scontent.fna.fbcdn.net/poster.jpg"},
			ImageText: "Tuyển Kỹ sư tự động hoá\nLàm việc tại Đà Nẵng\nLương 20 triệu"},
		{Title: "Accountant", Company: "Hoa Sen", Status: "saved", Favorite: true},
		{Title: "Cashier", Company: "Mộc Lan", Status: "saved"},
	})
	page := appPage(t, url, 1280)
	body := func() string { return page.MustElement("body").MustText() }
	if !strings.Contains(body(), "Accountant") {
		t.Fatalf("board did not load all jobs:\n%s", body())
	}

	search := page.MustElement(`input[type="search"]`)
	search.MustInput("ky su da nang")
	// Debounce (250ms) + server round trip: the OCR-only job stays, the
	// others leave. Before the fix every row left, OCR job included.
	waitUntil(t, func() bool {
		b := body()
		return strings.Contains(b, "Facebook post") && !strings.Contains(b, "Accountant")
	}, "OCR-only search did not keep the image-text job")
	if strings.Contains(body(), "Cashier") {
		t.Fatalf("non-matching job still listed:\n%s", body())
	}
	// Counts are unfiltered: Saved still counts all three.
	waitUntil(t, func() bool { return strings.Contains(body(), "3") }, "stage count missing")

	// Same search on Favorites: two starred jobs, so the positive
	// assertion really waits for debounce + the server response — the
	// non-matching starred job must leave while the OCR-only one stays.
	// (appBoard renders English; selector as in app_favorites_browser_test.)
	search.MustSelectAllText().MustInput("")
	waitUntil(t, func() bool { return strings.Contains(body(), "Accountant") }, "clearing search did not restore the list")
	page.MustElementR("button", `Favorites\s*2`).MustClick()
	waitUntil(t, func() bool {
		b := body()
		return strings.Contains(b, "Facebook post") && strings.Contains(b, "Accountant") && !strings.Contains(b, "Cashier")
	}, "favorites view did not show both starred jobs")
	page.MustElement(`input[type="search"]`).MustInput("luong 20 trieu")
	waitUntil(t, func() bool {
		b := body()
		return strings.Contains(b, "Facebook post") && !strings.Contains(b, "Accountant")
	}, "favorites OCR-only search did not keep only the image-text job")
	// A word nowhere (caption or OCR) empties the list, no stale rows.
	page.MustElement(`input[type="search"]`).MustSelectAllText().MustInput("khongtontai")
	waitUntil(t, func() bool { return !strings.Contains(body(), "Facebook post") },
		"no-match search kept stale rows")
}
