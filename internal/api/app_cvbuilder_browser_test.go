//go:build browser

package api

import (
	"context"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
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
	ctx := context.Background()
	page, svc := settingsApp(t, []jobs.Job{{Title: "Go Engineer", Company: "Duck Co", Status: "saved",
		URL: "https://example.com/j/1"}}, 375, nil)
	page.MustEval(`() => {
		const b = [...document.querySelectorAll("button")].find(x => x.textContent.includes("CV của bạn"))
		if (b) b.click()
	}`)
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
