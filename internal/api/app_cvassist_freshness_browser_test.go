//go:build browser

package api

import (
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
)

func TestAppCVAssistReviewFreshness(t *testing.T) {
	for _, mode := range []string{"unchanged", "jd", "master_seed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			st, s, url := appBoard(t, []jobs.Job{{Title: "Automation Engineer", Company: "Duck Co", Status: "saved", FullJD: "Experience with n8n", URL: "https://example.com/j/1"}})
			fake := &browserFakeProvider{}
			seedAssistMaster(t, s, fake)
			page := appPage(t, url, 1280)
			clickText(page, "button", "CV and email for this job")
			clickText(page, "button", "Tailor CV")
			page.MustElementR("[role=dialog] h2", "^Tailor CV$")
			page.MustEval(`()=>[...document.querySelectorAll("[role=dialog] button")].find(b=>b.textContent.trim()==="My master CV").click()`)
			win := winTitled(page, "Tailor CV")
			tap(win, "button", "^AI Tailor CV$")
			waitText(t, win, "Review exactly what will be sent")
			tap(win, "button", "Send for suggestions")
			waitText(t, win, "Apply selected")
			page.MustEval(`()=>document.querySelector('[role=dialog] article input[type=checkbox]').click()`)
			win.MustElementR("button", "Apply selected \\(1\\)")
			before, err := s.JobCVDraft(ctx, 1, "master")
			if err != nil || before.Exists {
				t.Fatalf("unexpected prior draft %v %v", before.Exists, err)
			}
			switch mode {
			case "jd":
				j, err := s.GetJob(ctx, 1)
				if err != nil {
					t.Fatal(err)
				}
				j.FullJD = "Position changed to a software testing role. QA experience required."
				if err = st.Update(ctx, j, time.Now()); err != nil {
					t.Fatal(err)
				}
				check, err := s.GetJob(ctx, 1)
				if err != nil || check.FullJD != j.FullJD {
					t.Fatal("JD change failed")
				}
			case "master_seed":
				m, err := s.MasterCV(ctx)
				if err != nil {
					t.Fatal(err)
				}
				m.Document.Basics.Summary = "Updated in another tab."
				if _, err = s.SaveMasterCV(ctx, m.Document, m.Revision); err != nil {
					t.Fatal(err)
				}
			}
			page.MustEval(`()=>{const b=[...document.querySelectorAll('[role=dialog] button')].find(b=>b.textContent.trim()==='Apply selected (1)');if(b&&!b.disabled)b.click()}`)
			if mode == "unchanged" {
				waitUntil(t, func() bool { d, _ := s.JobCVDraft(ctx, 1, "master"); return d.Exists }, "control did not autosave")
			} else {
				waitText(t, win, "The CV or job changed, or the review expired")
			}
			d, err := s.JobCVDraft(ctx, 1, "master")
			if err != nil {
				t.Fatal(err)
			}
			if mode == "unchanged" && (d.Revision != 1 || d.Document.Sections[0].Items[0].Bullets[0] != "Built 3 n8n workflows for the marketing team.") {
				t.Fatal("expected a single autosave of the selected bullet")
			}
			if mode != "unchanged" && d.Exists {
				t.Fatal("stale AI edit autosaved despite an input change after review was displayed")
			}
			if fake.calls != 1 {
				t.Errorf("wanted 1 model request, got %d", fake.calls)
			}
		})
	}
}
