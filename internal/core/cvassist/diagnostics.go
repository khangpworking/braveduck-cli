package cvassist

import (
	"fmt"
	"strings"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
	"golang.org/x/text/unicode/norm"
)

// Diagnostic is a deterministic local check result. No network, no model.
type Diagnostic struct {
	Code FindingCategory
	Text string
}

func normalizeText(s string) string {
	s = norm.NFC.String(strings.ToLower(s))
	return strings.Join(strings.Fields(s), " ")
}

// Diagnose flags empty visible sections and repeated bullets locally.
// It only sees bullet strings; prefer DiagnoseDocument, which knows
// about titles, summaries and visibility.
func Diagnose(sections map[string][]string) []Diagnostic {
	var out []Diagnostic
	seen := map[string]bool{}
	for name, bullets := range sections {
		visible := 0
		for _, b := range bullets {
			normText := normalizeText(b)
			if normText == "" {
				continue
			}
			visible++
			if seen[normText] {
				out = append(out, Diagnostic{FindingRepeatedBullet, b})
			}
			seen[normText] = true
		}
		if visible == 0 {
			out = append(out, Diagnostic{FindingEmptySection, name})
		}
	}
	return out
}

// DiagnoseDocument is the document-aware local check. A visible section
// whose items carry a title or summary but no bullets is not empty;
// hidden sections and hidden items never produce findings and their
// bullets do not count as repeats of visible ones.
func DiagnoseDocument(doc cvdoc.Document) []Diagnostic {
	var out []Diagnostic
	seen := map[string]bool{}
	for _, sec := range doc.Sections {
		if !sec.Visible {
			continue
		}
		visibleContent := false
		for _, item := range sec.Items {
			if !item.Visible {
				continue
			}
			if strings.TrimSpace(item.Title) != "" || strings.TrimSpace(item.Subtitle) != "" ||
				strings.TrimSpace(item.Summary) != "" {
				visibleContent = true
			}
			for _, b := range item.Bullets {
				normText := normalizeText(b)
				if normText == "" {
					continue
				}
				visibleContent = true
				if seen[normText] {
					out = append(out, Diagnostic{FindingRepeatedBullet, b})
				}
				seen[normText] = true
			}
		}
		if !visibleContent {
			name := sec.Title
			if name == "" {
				name = sec.ID
			}
			out = append(out, Diagnostic{FindingEmptySection, name})
		}
	}
	return out
}

// Templates are the three existing A4 templates. The PDF text check is
// template-agnostic because it inspects extracted text, but callers run
// it once per template render so a layout that drops text is caught.
var Templates = []string{"classic", "compact", "columns"}

// DiagnosePDFText checks that visible document text survives in text
// extracted from the rendered PDF. Comparison normalizes Unicode (NFC),
// case and whitespace, so line wraps and column order do not matter;
// each visible line must appear as a contiguous normalized phrase.
// Missing lines are flagged for review: extraction can be uncertain,
// and this never claims another system will parse the PDF. No PDF is
// sent to any model.
func DiagnosePDFText(doc cvdoc.Document, template, extracted string) ([]Diagnostic, error) {
	known := false
	for _, t := range Templates {
		known = known || t == template
	}
	if !known {
		return nil, fmt.Errorf("unknown template %q", template)
	}
	haystack := " " + normalizeText(extracted) + " "
	var out []Diagnostic
	check := func(line string) {
		needle := normalizeText(line)
		if needle == "" {
			return
		}
		if !strings.Contains(haystack, needle) {
			out = append(out, Diagnostic{FindingMissingText, line})
		}
	}
	check(doc.Basics.Name)
	check(doc.Basics.Headline)
	check(doc.Basics.Summary)
	for _, sec := range doc.Sections {
		if !sec.Visible {
			continue
		}
		hasVisibleItem := false
		for _, item := range sec.Items {
			if item.Visible {
				hasVisibleItem = true
			}
		}
		if hasVisibleItem {
			check(sec.Title)
		}
		for _, item := range sec.Items {
			if !item.Visible {
				continue
			}
			check(item.Title)
			check(item.Summary)
			for _, b := range item.Bullets {
				check(b)
			}
		}
	}
	return out, nil
}
