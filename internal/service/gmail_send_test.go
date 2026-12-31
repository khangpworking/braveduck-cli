package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGmailSendPreviewReceiptAndIdempotency(t *testing.T) {
	s, _ := gmailSvc(t)
	f := newFakeGoogle(t)
	ctx := context.Background()
	if _, err := s.ConnectGmail(ctx, driveCallback(t, f, nil), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	j, err := s.AddJob(ctx, NewJob{Title: "Go Engineer", Company: "Duck Co", JD: "Go role"})
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := os.ReadFile(filepath.Join("..", "core", "cvfile", "testdata", "cv-vi.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UploadCV(ctx, "Nguyen-Truong-Phuc-Khang.pdf", pdf, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitDraft(ctx, j.ID, Draft{To: "hr@duck.vn", Subject: "Ứng tuyển Go Engineer", Body: "Kính gửi Duck Co, tôi ứng tuyển vị trí Go Engineer."}); err != nil {
		t.Fatal(err)
	}
	p, err := s.GmailPreviewFor(ctx, j.ID, "base")
	if err != nil {
		t.Fatal(err)
	}
	req := GmailSendRequest{Confirmed: true, PreviewKey: p.PreviewKey, ContentHash: p.ContentHash, CVSource: p.CV.Source}
	rec, err := s.SendGmailPreview(ctx, j.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	if rec.MessageID != "fake-message-1" || f.sendCount != 1 {
		t.Fatalf("receipt=%+v sends=%d", rec, f.sendCount)
	}
	msg, err := mail.ReadMessage(bytes.NewReader(f.sentRaw))
	if err != nil {
		t.Fatal(err)
	}
	to, err := msg.Header.AddressList("To")
	if err != nil || len(to) != 1 || to[0].Address != p.To || msg.Header.Get("Bcc") != "" || msg.Header.Get("Cc") != "" {
		t.Fatal("wrong recipient")
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != p.Subject {
		t.Fatal("wrong subject")
	}
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	parts := multipart.NewReader(msg.Body, params["boundary"])
	for i, want := range [][]byte{[]byte(p.Body), pdf} {
		part, err := parts.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, part))
		if err != nil || !bytes.Equal(got, want) || (i == 1 && part.FileName() != p.CV.Name) {
			t.Fatalf("MIME part %d differs from review", i)
		}
	}
	if _, err := parts.NextPart(); err != io.EOF {
		t.Fatal("extra attachment")
	}
	rec2, err := s.SendGmailPreview(ctx, j.ID, req)
	if err != nil || rec2 != rec {
		t.Fatalf("idempotent retry receipt=%+v err=%v want=%+v", rec2, err, rec)
	}
	if f.sendCount != 1 {
		t.Fatalf("idempotent retry sent %d messages", f.sendCount)
	}
	got, err := s.GetJob(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DraftStatus != DraftSent || got.Status != "applied" {
		t.Fatalf("job after send: status=%q draft=%q", got.Status, got.DraftStatus)
	}
}

func TestGmailSendRejectsChangedDraftAndHeaderInjection(t *testing.T) {
	s, _ := gmailSvc(t)
	f := newFakeGoogle(t)
	ctx := context.Background()
	if _, err := s.ConnectGmail(ctx, driveCallback(t, f, nil), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	j, err := s.AddJob(ctx, NewJob{Title: "Go Engineer", Company: "Duck Co", JD: "Go role"})
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := os.ReadFile(filepath.Join("..", "core", "cvfile", "testdata", "cv-vi.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UploadCV(ctx, "cv.pdf", pdf, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitDraft(ctx, j.ID, Draft{To: "hr@duck.vn", Subject: "Original", Body: "This is a sufficiently long application body."}); err != nil {
		t.Fatal(err)
	}
	p, err := s.GmailPreviewFor(ctx, j.ID, "base")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitDraft(ctx, j.ID, Draft{To: "hr@duck.vn", Subject: "Changed", Body: "This is a different sufficiently long body."}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SendGmailPreview(ctx, j.ID, GmailSendRequest{Confirmed: true, PreviewKey: p.PreviewKey, ContentHash: p.ContentHash, CVSource: "base"}); !errors.Is(err, ErrGmailStale) {
		t.Fatalf("changed draft send error=%v, want conflict", err)
	}
	if f.sendCount != 0 {
		t.Fatal("changed draft was sent")
	}
	if _, err := s.SubmitDraft(ctx, j.ID, Draft{To: "hr@duck.vn", Subject: "bad\r\nBcc: evil@example.com", Body: "This body is long enough for validation."}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("header injection accepted: %v", err)
	}
}

func reviewedMail(t *testing.T) (*Service, *fakeGoogle, GmailPreview, GmailSendRequest) {
	t.Helper()
	s, _ := gmailSvc(t)
	f := newFakeGoogle(t)
	ctx := context.Background()
	if _, err := s.ConnectGmail(ctx, driveCallback(t, f, nil), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	j, err := s.AddJob(ctx, NewJob{Title: "Engineer", JD: "Engineer role"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SubmitDraft(ctx, j.ID, Draft{To: "hr@example.org", Subject: "Ứng tuyển", Body: "This is my application for the engineer role."}); err != nil {
		t.Fatal(err)
	}
	pdf, err := os.ReadFile("../core/cvfile/testdata/cv-vi.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.UploadCV(ctx, "resume.pdf", pdf, true); err != nil {
		t.Fatal(err)
	}
	p, err := s.GmailPreviewFor(ctx, j.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	return s, f, p, GmailSendRequest{Confirmed: true, PreviewKey: p.PreviewKey, ContentHash: p.ContentHash, CVSource: "base"}
}

func fakeDelivery(t *testing.T, fn http.HandlerFunc) {
	t.Helper()
	ts := httptest.NewServer(fn)
	t.Cleanup(ts.Close)
	old := gmailSendURL
	gmailSendURL = ts.URL
	t.Cleanup(func() { gmailSendURL = old })
}

func TestGmailApprovalBoundaries(t *testing.T) {
	ctx := context.Background()
	for _, scenario := range []string{"unconfirmed", "forged", "wrongJob", "expired", "sender", "cv", "closed", "nonowner", "hash", "source"} {
		t.Run(scenario, func(t *testing.T) {
			s, f, p, req := reviewedMail(t)
			id := p.JobID
			switch scenario {
			case "unconfirmed":
				req.Confirmed = false
			case "forged":
				req.PreviewKey = strings.Repeat("x", 43)
			case "wrongJob":
				id++
			case "expired":
				now := s.now()
				s.now = func() time.Time { return now.Add(11 * time.Minute) }
			case "sender":
				if _, err := s.ConnectGmail(ctx, driveCallback(t, f, nil), 10*time.Second); err != nil {
					t.Fatal(err)
				}
			case "cv":
				cv, _, _ := s.BaseCV(ctx)
				if err := os.WriteFile(cv.Path, []byte("%PDF-modified"), 0600); err != nil {
					t.Fatal(err)
				}
			case "closed":
				closed := "closed"
				if err := s.st.Patch(ctx, id, Patch{Status: &closed}, s.now()); err != nil {
					t.Fatal(err)
				}
			case "nonowner":
				s.SetHosted(HostedInfo{User: "other"})
				if _, _, err := s.GmailReviewPDF(id, p.PreviewKey); err == nil {
					t.Fatal("other account read PDF")
				}
			case "hash":
				req.ContentHash = "incorrect"
			case "source":
				req.CVSource = "tailored"
			}
			if _, err := s.SendGmailPreview(ctx, id, req); err == nil || f.sendCount != 0 {
				t.Fatal("invalid send approval accepted")
			}
		})
	}
}

func TestGmailTwoTabsAndDoubleClick(t *testing.T) {
	ctx := context.Background()
	s, _, p, req := reviewedMail(t)
	other, err := s.GmailPreviewFor(ctx, p.JobID, "base")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	fakeDelivery(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		io.WriteString(w, `{"id":"one"}`)
	})
	done := make(chan error, 1)
	go func() { _, err := s.SendGmailPreview(ctx, p.JobID, req); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("send failed %v", err)
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("no request")
	}
	for _, key := range []string{req.PreviewKey, other.PreviewKey} {
		again := req
		again.PreviewKey = key
		if _, err := s.SendGmailPreview(ctx, p.JobID, again); !errors.Is(err, ErrGmailUnknown) {
			t.Errorf("parallel request: %v", err)
		}
	}
	j, _ := s.GetJob(ctx, p.JobID)
	if j.DraftStatus != DraftReady || j.Status != "saved" {
		t.Error("moved before Gmail receipt")
	}
	close(release)
	if err := <-done; err != nil || calls.Load() != 1 {
		t.Fatalf("delivery %v count %d", err, calls.Load())
	}
}

func TestGmailFailureOutcomes(t *testing.T) {
	ctx := context.Background()
	for _, code := range []int{400, 403, 500, 200, 0} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			s, _, p, req := reviewedMail(t)
			var calls atomic.Int32
			fakeDelivery(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if code == 0 {
					panic(http.ErrAbortHandler)
				}
				w.WriteHeader(code)
				io.WriteString(w, `{"error":"sensitive detail"}`)
			})
			_, err := s.SendGmailPreview(ctx, p.JobID, req)
			if err == nil || strings.Contains(err.Error(), "sensitive detail") {
				t.Fatal("error missing or unsafe")
			}
			unknown := code == 0 || code == 500 || code == 200
			if errors.Is(err, ErrGmailUnknown) != unknown {
				t.Fatalf("incorrect classification %v", err)
			}
			j, _ := s.GetJob(ctx, p.JobID)
			if j.DraftStatus != DraftReady || j.Status != "saved" {
				t.Fatal("job changed without receipt")
			}
			next, err := s.GmailPreviewFor(ctx, p.JobID, "base")
			if err != nil || next.Blocked != unknown {
				t.Fatal("unsafe next preview", err)
			}
			if !unknown {
				if _, err := s.SendGmailPreview(ctx, p.JobID, req); !errors.Is(err, ErrGmailStale) || calls.Load() != 1 {
					t.Fatal("reused rejected confirmation")
				}
			}
			if unknown {
				_, _ = s.SendGmailPreview(ctx, p.JobID, req)
				req.PreviewKey = next.PreviewKey
				_, _ = s.SendGmailPreview(ctx, p.JobID, req)
				if calls.Load() != 1 {
					t.Fatal("ambiguous delivery retried")
				}
			}
		})
	}
}

func TestGmailReviewKeepsRenderedPDF(t *testing.T) {
	s, f, p, _ := reviewedMail(t)
	orig := renderCVPDF
	var renders int
	renderCVPDF = func(context.Context, string) ([]byte, error) {
		renders++
		return []byte(fmt.Sprintf("%%PDF-render%d", renders)), nil
	}
	t.Cleanup(func() { renderCVPDF = orig })
	ctx := context.Background()
	if _, err := s.UploadCV(ctx, "applicant.md", []byte(cvMD), true); err != nil {
		t.Fatal(err)
	}
	p, err := s.GmailPreviewFor(ctx, p.JobID, "base")
	if err != nil {
		t.Fatal(err)
	}
	pdf, name, err := s.GmailReviewPDF(p.JobID, p.PreviewKey)
	if err != nil || name != "applicant.pdf" || string(pdf) != "%PDF-render1" {
		t.Fatal("wrong PDF preview", err)
	}
	_, err = s.SendGmailPreview(ctx, p.JobID, GmailSendRequest{Confirmed: true, PreviewKey: p.PreviewKey, ContentHash: p.ContentHash, CVSource: "base"})
	if err != nil || renders != 1 || f.sendCount != 1 {
		t.Fatal("PDF regenerated or send failed", err)
	}
}

func TestGmailClientFile(t *testing.T) {
	s, dir := gmailSvc(t)
	t.Setenv(GmailClientIDEnv, "")
	t.Setenv(GmailClientSecretEnv, "")
	path := filepath.Join(dir, "desktop.json")
	t.Setenv("BRAVEDUCK_GMAIL_CLIENT_FILE", path)
	for _, key := range []string{"web", "installed"} {
		if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"%s":{"client_id":"test-client-id","client_secret":"test-client-secret"}}`, key)), 0600); err != nil {
			t.Fatal(err)
		}
		status, err := s.GmailStatus(context.Background())
		if err != nil || status.Configured != (key == "installed") || status.Connected {
			t.Fatal("wrong OAuth file state", key, err)
		}
	}
}

func TestGmailReceiptDoesNotMarkAnotherDraft(t *testing.T) {
	s, _, p, req := reviewedMail(t)
	ctx := context.Background()
	fakeDelivery(t, func(w http.ResponseWriter, r *http.Request) {
		if _, err := s.SubmitDraft(ctx, p.JobID, Draft{To: "other@example.org", Subject: "Edited", Body: "This is a replacement draft, still unsent."}); err != nil {
			t.Error(err)
		}
		io.WriteString(w, `{"id":"original-message"}`)
	})
	receipt, err := s.SendGmailPreview(ctx, p.JobID, req)
	if err != nil || !receipt.JobChanged || receipt.MessageID != "original-message" {
		t.Fatal("missing receipt or warning", err)
	}
	d, j, err := s.currentDraft(ctx, p.JobID)
	if err != nil || d.Subject != "Edited" || j.DraftStatus != DraftReady || j.Status != "saved" {
		t.Fatal("new draft overwritten", err)
	}
}
