package cvassist

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
)

// Projection is the exact outgoing evidence for one preview: alias maps
// for validation, the item list the user reviews, target bindings, and
// what was excluded. Only this projection may enter a provider request.
type Projection struct {
	Evidence     Evidence
	Items        []EvidenceItem
	Targets      map[string]TargetBinding
	Exclusions   []string
	CVCodePoints int
	JDCodePoints int
	Oversized    bool
}

// EvidenceItem is one line of the outgoing preview the user can keep
// or remove before sending.
type EvidenceItem struct {
	Ref   string `json:"ref"`
	Kind  string `json:"kind"` // cv | job | target
	Label string `json:"label"`
	Text  string `json:"text"`
}

// ProjectInput is everything projection needs. JD is the stored job
// text resolved server-side; it is never caller-supplied.
type ProjectInput struct {
	Doc          cvdoc.Document
	JD           string
	Action       Action
	Selection    []string // refs the user kept; nil means all
	BulletTarget *TargetBinding
}

var (
	emailRe = regexp.MustCompile(`[\w.+-]+@[\w-]+\.[\w.-]+`)
	urlRe   = regexp.MustCompile(`(?i)\b(?:https?://|www\.)\S+`)
	phoneRe = regexp.MustCompile(`(?:\+?\d[\d .()-]{7,}\d)`)
)

// Redact removes obvious contact strings from free text. It is a floor,
// not a guarantee: the preview shows the exact result and the user can
// remove any remaining excerpt before sending.
func Redact(text string) string {
	text = emailRe.ReplaceAllString(text, "[redacted]")
	text = urlRe.ReplaceAllString(text, "[redacted]")
	text = phoneRe.ReplaceAllStringFunc(text, func(m string) string {
		digits := 0
		for _, r := range m {
			if r >= '0' && r <= '9' {
				digits++
			}
		}
		if digits >= 9 {
			return "[redacted]"
		}
		return m
	})
	return text
}

// Project builds the evidence map from visible document content only.
// Hidden sections/items, contact fields, name, address, website, notes,
// other jobs and stored profile never enter it. Targets whose text
// redaction would alter are read-only (excluded), so protected
// substrings cannot be silently rewritten.
func Project(in ProjectInput) (Projection, error) {
	doc := in.Doc
	doc.Normalize()
	if err := doc.Validate(); err != nil {
		return Projection{}, err
	}
	p := Projection{
		Evidence: Evidence{
			Job: map[string]string{}, CV: map[string]string{},
			Target: map[string]string{}, CVItem: map[string]string{},
			TargetItem: map[string]string{}, RequireBindings: true,
		},
		Targets: map[string]TargetBinding{},
	}
	cSeq, tSeq := 0, 0
	addFact := func(label, text, itemID string) string {
		text = strings.TrimSpace(Redact(text))
		if text == "" {
			return ""
		}
		cSeq++
		ref := fmt.Sprintf("C%d", cSeq)
		p.Evidence.CV[ref] = text
		p.Evidence.CVItem[ref] = itemID
		p.Items = append(p.Items, EvidenceItem{Ref: ref, Kind: "cv", Label: label, Text: text})
		return ref
	}
	addTarget := func(kind TargetKind, sectionID, itemID string, bulletIndex int, label, text, targetItem string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		if Redact(text) != text {
			p.Exclusions = append(p.Exclusions,
				fmt.Sprintf("%s is read-only for AI suggestions because it contains contact details", label))
			return
		}
		tSeq++
		ref := fmt.Sprintf("T%d", tSeq)
		p.Evidence.Target[ref] = text
		p.Evidence.TargetItem[ref] = targetItem
		p.Targets[ref] = TargetBinding{
			TargetRef: ref, Kind: kind, SectionID: sectionID, ItemID: itemID,
			BulletIndex: bulletIndex, OriginalFingerprint: Fingerprint(text),
		}
		p.Items = append(p.Items, EvidenceItem{Ref: ref, Kind: "target", Label: label, Text: text})
	}

	bulletOnly := in.Action == ActionImproveBullet
	if bulletOnly {
		if in.BulletTarget == nil {
			return Projection{}, fmt.Errorf("improve_bullet requires a bullet target")
		}
		text, err := ResolveTarget(doc, *in.BulletTarget)
		if err != nil {
			return Projection{}, err
		}
		// Only the selected bullet and minimal context from its own item.
		for _, sec := range doc.Sections {
			if sec.ID != in.BulletTarget.SectionID || !sec.Visible {
				continue
			}
			for _, item := range sec.Items {
				if item.ID != in.BulletTarget.ItemID || !item.Visible {
					continue
				}
				addFact("Role", strings.TrimSpace(item.Title+" "+item.Subtitle), item.ID)
				addFact("Item summary", item.Summary, item.ID)
				for i, b := range item.Bullets {
					if i != in.BulletTarget.BulletIndex {
						addFact("Bullet", b, item.ID)
					}
				}
			}
		}
		addFact("Selected bullet", text, in.BulletTarget.ItemID)
		addTarget(TargetBullet, in.BulletTarget.SectionID, in.BulletTarget.ItemID,
			in.BulletTarget.BulletIndex, "Selected bullet (editable)", text, in.BulletTarget.ItemID)
	} else {
		addFact("Headline", doc.Basics.Headline, "")
		addFact("Summary", doc.Basics.Summary, "")
		addTarget(TargetHeadline, "basics", "", -1, "Headline (editable)", doc.Basics.Headline, "")
		addTarget(TargetSummary, "basics", "", -1, "Summary (editable)", doc.Basics.Summary, "")
		for _, sec := range doc.Sections {
			if !sec.Visible {
				continue
			}
			for _, item := range sec.Items {
				if !item.Visible {
					continue
				}
				label := sec.Title
				if label == "" {
					label = sec.Type
				}
				role := strings.TrimSpace(strings.Join(nonEmpty(item.Title, item.Subtitle,
					dateRange(item.Start, item.End)), " · "))
				addFact(label+" role", role, item.ID)
				addFact(label+" summary", item.Summary, item.ID)
				addTarget(TargetItemSummary, sec.ID, item.ID, -1,
					label+" summary (editable)", item.Summary, item.ID)
				for i, b := range item.Bullets {
					addFact(label+" bullet", b, item.ID)
					addTarget(TargetBullet, sec.ID, item.ID, i,
						label+" bullet (editable)", b, item.ID)
				}
			}
		}
		// Job excerpts: requirement lines only, capped. The JD is never
		// evidence the applicant has a skill.
		if strings.TrimSpace(in.JD) != "" {
			excerpts := jdExcerpts(in.JD)
			for i, ex := range excerpts {
				ref := fmt.Sprintf("J%d", i+1)
				text := strings.TrimSpace(Redact(ex))
				p.Evidence.Job[ref] = text
				p.Items = append(p.Items, EvidenceItem{Ref: ref, Kind: "job", Label: "Job requirement", Text: text})
			}
			if len(excerpts) == MaxRequirements {
				p.Exclusions = append(p.Exclusions, "Only the first 20 job requirement excerpts are included")
			}
		}
	}
	if len(p.Evidence.CV) == 0 || len(p.Targets) == 0 {
		return Projection{}, fmt.Errorf("nothing visible to review: add visible CV content first")
	}
	p.Exclusions = append(p.Exclusions,
		"Name, contact details, address, website, hidden sections/items, notes and other jobs are never sent")
	if in.Selection != nil {
		p = p.filtered(in.Selection)
	}
	for _, text := range p.Evidence.CV {
		p.CVCodePoints += utf8.RuneCountInString(text)
	}
	for _, text := range p.Evidence.Target {
		p.CVCodePoints += utf8.RuneCountInString(text)
	}
	for _, text := range p.Evidence.Job {
		p.JDCodePoints += utf8.RuneCountInString(text)
	}
	p.Oversized = p.CVCodePoints > MaxCVCodePoints || p.JDCodePoints > MaxJDCodePoints
	return p, nil
}

func nonEmpty(values ...string) []string {
	var out []string
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}

func dateRange(start, end string) string {
	switch {
	case start != "" && end != "":
		return start + "–" + end
	case start != "":
		return start + "–"
	default:
		return end
	}
}

// jdExcerpts splits a job description into requirement-sized excerpts:
// non-empty lines, deduplicated, each capped, at most MaxRequirements.
func jdExcerpts(jd string) []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(jd, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "-*•· \t"))
		if utf8.RuneCountInString(line) < 3 || seen[strings.ToLower(line)] {
			continue
		}
		seen[strings.ToLower(line)] = true
		if utf8.RuneCountInString(line) > 500 {
			line = string([]rune(line)[:500])
		}
		out = append(out, line)
		if len(out) >= MaxRequirements {
			break
		}
	}
	if len(out) == 0 && strings.TrimSpace(jd) != "" {
		text := strings.TrimSpace(jd)
		if utf8.RuneCountInString(text) > 500 {
			text = string([]rune(text)[:500])
		}
		out = append(out, text)
	}
	return out
}

// filtered keeps only the refs the user kept, preserving ref numbering
// so the preview binding stays stable. Removing a fact also removes a
// target with identical text, so removed text cannot leave as a target.
func (p Projection) filtered(selection []string) Projection {
	keep := map[string]bool{}
	for _, ref := range selection {
		keep[ref] = true
	}
	removedText := map[string]bool{}
	for ref, text := range p.Evidence.CV {
		if !keep[ref] {
			removedText[text] = true
		}
	}
	out := Projection{
		Evidence: Evidence{
			Job: map[string]string{}, CV: map[string]string{},
			Target: map[string]string{}, CVItem: map[string]string{},
			TargetItem: map[string]string{}, RequireBindings: true,
		},
		Targets:    map[string]TargetBinding{},
		Exclusions: append([]string{}, p.Exclusions...),
	}
	for _, item := range p.Items {
		if !keep[item.Ref] {
			continue
		}
		if item.Kind == "target" && removedText[item.Text] {
			out.Exclusions = append(out.Exclusions,
				fmt.Sprintf("%s was removed with its evidence", item.Label))
			continue
		}
		out.Items = append(out.Items, item)
		switch item.Kind {
		case "cv":
			out.Evidence.CV[item.Ref] = p.Evidence.CV[item.Ref]
			out.Evidence.CVItem[item.Ref] = p.Evidence.CVItem[item.Ref]
		case "job":
			out.Evidence.Job[item.Ref] = p.Evidence.Job[item.Ref]
		case "target":
			out.Evidence.Target[item.Ref] = p.Evidence.Target[item.Ref]
			out.Evidence.TargetItem[item.Ref] = p.Evidence.TargetItem[item.Ref]
			out.Targets[item.Ref] = p.Targets[item.Ref]
		}
	}
	return out
}
