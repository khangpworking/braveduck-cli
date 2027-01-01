//go:build browser

package api

import (
	"fmt"
	"testing"
)

// Check the link's position before clicking anything that might scroll it into view.
func TestAppFavoriteAndOriginalPosting(t *testing.T) {
	t.Setenv("BRAVEDUCK_LANG", "en")
	for _, width := range []int{1280, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			st, _, url := appBoard(t, appJobs())
			p := appPage(t, url, width)
			if width < 760 {
				p.MustElementR("[data-job]", "Accountant").MustClick()
			}
			const detail = "section[aria-label='Accountant']"
			link := p.MustElementR(detail+" a", "See the original posting")
			if !link.MustEval(`()=>{const r=this.getBoundingClientRect();return r.top>=0 && r.bottom<innerHeight && r.left>=0 && r.right<=innerWidth && this.href==="https://www.topcv.vn/viec-lam/a/1.html" && this.relList.contains("noreferrer")}`).Bool() {
				t.Fatal("original link is absent from the first screen, unsafe or points elsewhere")
			}
			// The metadata footer keeps source, date and status but must not
			// repeat the title's original-posting link.
			if !p.MustEval(`() => {
				const detail = document.querySelector("section[aria-label='Accountant']")
				const footer = [...detail.querySelectorAll("p")].find(e => e.innerText.startsWith("Found on TopCV,"))
				const links = [...detail.querySelectorAll("a")]
				return !!footer && /Found on TopCV, .+ \u00b7 Saved$/.test(footer.innerText.trim())
					&& !footer.querySelector("a")
					&& !links.some(a => a.innerText.trim() === "See the posting")
					&& links.filter(a => a.innerText.trim() === "See the original posting").length === 1
			}`).Bool() {
				t.Fatal("metadata footer repeats the posting link, or source/date/status or the title link is missing")
			}
			p.MustElement(detail + " button[aria-label='Add to Favorites']").MustClick()
			p.MustElement(detail + " button[aria-label='Remove from Favorites']")
			p.MustReload().MustWaitLoad()
			p.MustElementR("button", "Favorites\\s*1").MustClick()
			p.MustWait(`()=>document.querySelectorAll('[data-job]').length===1 && document.querySelector('[data-job]').innerText.includes('Accountant')`)
			p.MustElement("[data-job]").MustEval(`()=>this.parentElement.querySelector('button[aria-label="Remove from Favorites"]').click()`)
			p.MustElementR("p", "No favorites yet")
			if jobStatus(t, st, "Accountant") != "saved" {
				t.Fatal("favorite action moved the job")
			}
		})
	}
}
