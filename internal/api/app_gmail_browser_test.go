//go:build browser

package api

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/khangpworking/braveduck-cli/internal/service"
)

// Only Gmail requests are intercepted. Draft edits must go into the test DB.
func TestAppGmailConfirmation(t *testing.T) {
	t.Setenv("BRAVEDUCK_LANG", "en")
	st, svc, url := appBoard(t, appJobs())
	d := service.Draft{To: "old@example.org", Subject: "Engineer", Body: "My application for the engineer role."}
	if _, err := svc.SubmitDraft(context.Background(), 1, d); err != nil {
		t.Fatal(err)
	}
	page := appPage(t, url, 1280)
	var sends atomic.Int32
	hijack(t, page, "*/api/*gmail*", func(h *rod.Hijack) {
		h.Response.SetHeader("Content-Type", "application/json")
		switch h.Request.URL().Path {
		case "/api/gmail/status":
			h.Response.SetBody(`{"configured":true,"connected":true}`)
		case "/api/jobs/1/gmail-preview":
			h.Response.SetBody(`{"job_id":1,"to":"new@example.org","subject":"Engineer","body":"My application for the engineer role.","cv":{"name":"Resume.pdf","size":128,"source":"base","sha256":"pdf"},"preview_key":"frozen","content_hash":"hash","connected":true}`)
		case "/api/jobs/1/gmail-send":
			var req service.GmailSendRequest
			if err := json.Unmarshal([]byte(h.Request.Body()), &req); err != nil || !req.Confirmed || req.PreviewKey != "frozen" || req.ContentHash != "hash" || req.CVSource != "base" {
				t.Error("send was not bound to review")
			}
			sends.Add(1)
			h.Response.SetBody(`{"message_id":"mock-receipt","sent_at":"2026-12-31T10:00:00Z"}`)
		default:
			t.Error("unexpected Gmail endpoint")
		}
	})
	clickText(page, "button", "CV and email for this job")
	page.MustElementR("label", "^To").MustElement("input").MustSelectAllText().MustInput("new@example.org")
	clickText(page, "button", "Save changes and preview")
	waitUntil(t, func() bool { return strings.Contains(getJob(t, st, 1).DraftEmail, "new@example.org") }, "recipient was not saved")
	clickText(page, "button", "Review and send via Gmail")
	const dialog = "[role=alertdialog]"
	page.MustElementR(dialog, "new@example.org")
	page.MustElementR(dialog, "Resume.pdf")
	clickText(page, dialog+" button", "Not yet")
	page.MustWait(`()=>!document.querySelector("[role=alertdialog]")`)
	if sends.Load() != 0 {
		t.Fatal("sent before confirmation")
	}
	clickText(page, "button", "Review and send via Gmail")
	clickText(page, dialog+" button", "Send this email now")
	waitUntil(t, func() bool { return sends.Load() == 1 }, "no confirmed send")
	page.MustElementR("p", "Sent via Gmail at")
	time.Sleep(100 * time.Millisecond)
	if sends.Load() != 1 {
		t.Fatal("duplicate send")
	}
}
