//go:build browser

package service

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/cvassist"
	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
)

// Real PDF integration for all three templates (T02): render through
// the one PDF path, extract the text back, and run the local PDF-text
// diagnostics. Multi-page Vietnamese synthetic content; no model call.
func TestCVAssistPDFTemplatesReal(t *testing.T) {
	s, _ := docSvc(t)
	ctx := context.Background()
	for _, template := range cvassist.Templates {
		t.Run(template, func(t *testing.T) {
			doc := cvdoc.Blank()
			doc.Presentation.Template = template
			doc.Basics.Name = "Nguyễn Văn Tổng Hợp"
			doc.Basics.Headline = "Kỹ sư tự động hoá"
			doc.Basics.Summary = "Xây dựng quy trình n8n cho đội vận hành, báo cáo hằng tuần và kiểm tra chất lượng dữ liệu."
			for i := 0; i < 12; i++ {
				doc.Sections[0].Items = append(doc.Sections[0].Items, cvdoc.Item{
					ID: fmt.Sprintf("exp-%d", i), Title: fmt.Sprintf("Kỹ sư %d", i),
					Subtitle: "Công ty Ví Dụ", Start: "2020", End: "2024", Visible: true,
					Summary: "Tự động hoá báo cáo và quy trình phê duyệt nội bộ cho nhiều đội.",
					Bullets: []string{
						fmt.Sprintf("Xây dựng %d quy trình n8n cho đội marketing khu vực %d.", i+1, i),
						"Giảm thao tác thủ công bằng kiểm tra tự động và cảnh báo sớm.",
					},
				})
			}
			pdf, err := s.RenderDocumentPDF(ctx, doc)
			if err != nil {
				t.Fatalf("render %s: %v", template, err)
			}
			if len(pdf) < 1000 || !strings.HasPrefix(string(pdf), "%PDF") {
				t.Fatalf("%s: not a real PDF (%d bytes)", template, len(pdf))
			}
			text, err := s.DocumentPDFText(ctx, doc)
			if err != nil {
				t.Fatalf("extract %s: %v", template, err)
			}
			diags, err := cvassist.DiagnosePDFText(doc, template, text)
			if err != nil {
				t.Fatal(err)
			}
			for _, d := range diags {
				if d.Code == cvassist.FindingMissingText {
					t.Errorf("%s: visible text missing from extracted PDF: %q", template, d.Text)
				}
			}
			if !strings.Contains(text, "Nguyễn") && !strings.Contains(text, "Nguyen") {
				t.Errorf("%s: extracted text lost the name: %.200q", template, text)
			}
		})
	}
}
