//go:build browser

package service

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
	"github.com/khangpworking/braveduck-cli/internal/core/cvfile"
	"github.com/ledongthuc/pdf"
)

// A long Vietnamese CV must paginate in every template, keep its text
// layer readable (ATS), and the assisted-apply PDF must be the committed
// version's PDF — the same rendering path as web and CLI.
func TestTemplatesMultiPagePDFAndApply(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()

	doc := cvdoc.Blank()
	doc.Basics.Name = "Nguyễn Văn A"
	doc.Basics.Headline = "Kỹ sư phần mềm"
	doc.Basics.Email = "a@example.com"
	doc.Basics.Summary = strings.Repeat("Kinh nghiệm xây dựng hệ thống Go, SQLite và tự động hoá quy trình. ", 8)
	for i := range 14 {
		doc.Sections[0].Items = append(doc.Sections[0].Items, cvdoc.Item{
			ID: fmt.Sprintf("exp-%d", i), Title: fmt.Sprintf("Kỹ sư %d", i),
			Subtitle: "Công ty Vịt Vàng", Start: "2018", End: "2026", Visible: true,
			Bullets: []string{
				"Thiết kế API và cơ sở dữ liệu cho hệ thống tuyển dụng",
				"Giảm 60% thời gian báo cáo bằng tự động hoá",
				"Viết kiểm thử và tài liệu tiếng Việt đầy đủ dấu",
			},
		})
	}
	doc.Sections[2].Items = []cvdoc.Item{{ID: "sk-1", Title: "Go, SQLite, Kubernetes", Visible: true}}

	for _, tmpl := range []string{"classic", "compact", "columns"} {
		doc.Presentation.Template = tmpl
		pdfBytes, err := s.RenderDocumentPDF(ctx, doc)
		if err != nil {
			t.Fatalf("%s render: %v", tmpl, err)
		}
		r, err := pdf.NewReader(bytes.NewReader(pdfBytes), int64(len(pdfBytes)))
		if err != nil {
			t.Fatalf("%s pdf parse: %v", tmpl, err)
		}
		if r.NumPage() < 2 {
			t.Fatalf("%s: %d pages, want multi-page", tmpl, r.NumPage())
		}
		text, err := cvfile.Text(ctx, cvfile.PDF, pdfBytes)
		if err != nil {
			t.Fatalf("%s extract: %v", tmpl, err)
		}
		for _, want := range []string{"Nguyễn Văn A", "Kỹ sư 13", "tiếng Việt đầy đủ dấu"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s extracted text missing %q", tmpl, want)
			}
		}
		t.Logf("%s: %d pages, %d bytes, extracted %d chars", tmpl, r.NumPage(), len(pdfBytes), len([]rune(text)))
	}

	// Commit, then web/CLI (JobCVPDF) and assisted apply (applyCV) agree.
	doc.Presentation.Template = "classic"
	if _, err := s.SaveJobCVDraft(ctx, id, doc, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CommitCVDraft(ctx, id, 0, 1, "req-pdf"); err != nil {
		t.Fatal(err)
	}
	webPDF, j, err := s.JobCVPDF(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	applyPath, err := s.applyCV(ctx, j)
	if err != nil {
		t.Fatal(err)
	}
	applyPDF, err := os.ReadFile(applyPath)
	if err != nil {
		t.Fatal(err)
	}
	webText, err := cvfile.Text(ctx, cvfile.PDF, webPDF)
	if err != nil {
		t.Fatal(err)
	}
	applyText, err := cvfile.Text(ctx, cvfile.PDF, applyPDF)
	if err != nil {
		t.Fatal(err)
	}
	if webText != applyText {
		t.Fatal("assisted-apply PDF text differs from web/CLI PDF text")
	}
	// The ATS view extracts from the exported PDF itself.
	ats, err := s.DocumentPDFText(ctx, doc)
	if err != nil || !strings.Contains(ats, "Nguyễn Văn A") {
		t.Fatalf("DocumentPDFText = %q, %v", ats[:min(80, len(ats))], err)
	}
}

// Real-PDF version of the apply regression: the job was read at v1, v2 was
// committed afterwards, and the assisted-apply PDF (real Chromium render)
// named v1 must contain v1's text, extracted back out of the PDF.
func TestApplyCVRealPDFRendersReadVersion(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	if _, err := s.SaveJobCVDraft(ctx, id, builderDoc("First Candidate"), 0); err != nil {
		t.Fatal(err)
	}
	j, _, err := s.CommitCVDraft(ctx, id, 0, 1, "real-pdf-first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveJobCVDraft(ctx, id, builderDoc("Second Candidate"), 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CommitCVDraft(ctx, id, 1, 2, "real-pdf-second"); err != nil {
		t.Fatal(err)
	}
	path, err := s.applyCV(ctx, j)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("job-%d-v1.pdf", id); !strings.HasSuffix(path, want) {
		t.Fatalf("apply CV path = %q, want .../%s", path, want)
	}
	pdfBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF")) {
		t.Fatalf("apply CV is not a real PDF (%d bytes)", len(pdfBytes))
	}
	text, err := cvfile.Text(ctx, cvfile.PDF, pdfBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "First Candidate") || strings.Contains(text, "Second Candidate") {
		t.Errorf("v1 selected, but real apply PDF text is not v1: %.200q", text)
	}
}
