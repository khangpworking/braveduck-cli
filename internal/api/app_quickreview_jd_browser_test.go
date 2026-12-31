//go:build browser

package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/go-rod/rod/lib/input"
	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
)

// QuickReview JD tabs: the dialog stays inside the viewport with its
// actions reachable however long the title and JD are, and opening it
// leaves focus on the heading so the review keys answer at once.
func TestAppQuickReviewJDTabsFitViewport(t *testing.T) {
	var jd strings.Builder
	for i := 1; i <= 38; i++ {
		fmt.Fprintf(&jd, "Requirement line %d with averyverylongunbrokenwordthatmustwrapinside\n", i)
	}
	long := "Senior AI Automation Engineer For Very Long Named Platform Team " + strings.Repeat("Extra ", 8)
	_, _, url := appBoard(t, []jobs.Job{
		{Title: long, Company: "Acme", Status: "saved", Score: 4.8, HasScore: true, ScoreLetter: "A",
			ScoreStatus: "scored", ScoreReasoning: "Strong fit", FullJD: jd.String(),
			AISummary: "- Build agents\n- Ship APIs", URL: "https://example.com/1"},
		{Title: "Second job", Company: "Beta", Status: "saved", FullJD: "Second JD", URL: "https://example.com/2"},
	})
	page := appPage(t, url, 375)
	page.MustSetViewport(375, 667, 1, true)
	clickText(page, "button", "Go through them one by one")
	page.MustElement("[data-review-job]")
	if got := page.MustEval(`() => document.activeElement?.getAttribute("role") || document.activeElement?.tagName`).String(); got == "tab" {
		t.Fatalf("initial focus is a tab, review keys would not answer")
	}
	clickText(page, "[role=tab]", "Original JD")
	page.MustElementR("[role=tabpanel]", "Requirement line 38")
	for _, vp := range [][2]int{{375, 667}, {390, 844}, {1280, 720}} {
		page.MustSetViewport(vp[0], vp[1], 1, vp[0] < 760)
		m := page.MustEval(`() => {
			const d = document.querySelector("[role=dialog]").getBoundingClientRect()
			const close = document.querySelector("[data-slot=dialog-close]").getBoundingClientRect()
			const acts = [...document.querySelectorAll("[role=dialog] button")].filter(b => /Later|Not a fit|Open to apply/.test(b.textContent)).map(b => b.getBoundingClientRect())
			const panel = document.querySelector("[data-review-job]")
			panel.scrollTop = 99999
			return [Math.round(d.top), Math.round(d.height), Math.round(d.bottom), Math.round(close.top), Math.round(close.bottom),
				acts.length, Math.round(Math.max(...acts.map(r => r.bottom))), panel.scrollHeight > panel.clientHeight, panel.scrollTop > 0].join("|")
		}`).String()
		t.Logf("viewport %dx%d dialog top|height|bottom|closeTop|closeBottom|actions|actionsBottom|panelScrolls|scrolled = %s", vp[0], vp[1], m)
		var top, height, bottom, closeTop, closeBottom, nActs, actsBottom int
		var scrolls, scrolled bool
		if _, err := fmt.Sscanf(m, "%d|%d|%d|%d|%d|%d|%d|%t|%t", &top, &height, &bottom, &closeTop, &closeBottom, &nActs, &actsBottom, &scrolls, &scrolled); err != nil {
			t.Fatalf("measure %q: %v", m, err)
		}
		if top < 0 || bottom > vp[1] || height > vp[1] {
			t.Errorf("%dx%d: dialog top=%d height=%d bottom=%d escapes viewport", vp[0], vp[1], top, height, bottom)
		}
		if closeTop < 0 || closeBottom > vp[1] || nActs != 3 || actsBottom > vp[1] {
			t.Errorf("%dx%d: close/actions unreachable close=%d-%d actions=%d bottom=%d", vp[0], vp[1], closeTop, closeBottom, nActs, actsBottom)
		}
		if !scrolls || !scrolled {
			t.Errorf("%dx%d: JD body does not scroll (scrolls=%v scrolled=%v)", vp[0], vp[1], scrolls, scrolled)
		}
	}
	// Tab navigation must not move jobs; review keys outside the tablist do.
	first := page.MustElement("[data-review-job]").MustAttribute("data-review-job")
	page.MustElementR("[role=tab]", "Original JD").MustEval(`() => this.focus()`)
	page.Keyboard.MustType(input.ArrowRight)
	page.MustWait(`() => document.querySelector("[role=dialog] [role=tab][aria-selected=true]")?.textContent.includes("Assessment")`)
	if got := page.MustElement("[data-review-job]").MustAttribute("data-review-job"); *got != *first {
		t.Fatalf("tab ArrowRight moved jobs %s -> %s", *first, *got)
	}
	// Regression: scrolled to the bottom of the JD, Later must not hand
	// the next job the old scroll position (its title was off-screen).
	page.MustSetViewport(375, 667, 1, true)
	clickText(page, "[role=tab]", "Original JD")
	page.MustElementR("[role=tabpanel]", "Requirement line 38")
	page.MustEval(`() => { const b = document.querySelector("[data-review-job]"); b.scrollTop = b.scrollHeight }`)
	clickText(page, "button", "Later")
	page.MustWait(`id => document.querySelector("[data-review-job]")?.dataset.reviewJob !== id`, *first)
	page.MustElementR("[role=dialog]", "Second job")
	m := page.MustEval(`() => {
		const b = document.querySelector("[data-review-job]")
		const title = b.querySelector("h3").getBoundingClientRect()
		const d = document.querySelector("[role=dialog]").getBoundingClientRect()
		const tab = document.querySelector("[role=dialog] [role=tab][aria-selected=true]").textContent
		return [b.scrollTop, Math.round(title.top), Math.round(d.top), tab].join("|")
	}`).String()
	t.Logf("after Later from JD bottom: bodyScrollTop|titleTop|dialogTop|tab = %s", m)
	parts := strings.Split(m, "|")
	if len(parts) != 4 {
		t.Fatalf("measure %q: want 4 fields", m)
	}
	var scrollTop, titleTop, dialogTop int
	if _, err := fmt.Sscanf(strings.Join(parts[:3], "|"), "%d|%d|%d", &scrollTop, &titleTop, &dialogTop); err != nil {
		t.Fatalf("measure %q: %v", m, err)
	}
	if scrollTop != 0 || titleTop < dialogTop {
		t.Errorf("next job inherits scroll: scrollTop=%d titleTop=%d dialogTop=%d", scrollTop, titleTop, dialogTop)
	}
	if tab := parts[3]; tab != "Original JD" {
		t.Errorf("selected tab not kept across jobs: %q", tab)
	}
}
