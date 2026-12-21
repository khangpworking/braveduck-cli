package cvassist

import (
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
)

func syntheticDoc() cvdoc.Document {
	d := cvdoc.Blank()
	d.Basics.Name = "Synthetic Person"
	d.Basics.Headline = "Automation Engineer"
	d.Basics.Email = "person@example.com"
	d.Basics.Phone = "+84 900 000 000"
	d.Basics.Summary = "Builds n8n workflows. Contact person@example.com"
	d.Sections[0].Items = []cvdoc.Item{
		{ID: "exp-1", Title: "Engineer", Subtitle: "Example Co", Start: "2022", Current: true,
			Visible: true, Summary: "Automation work",
			Bullets: []string{"Built 3 n8n workflows for marketing.", "Call +84 900 111 222 for details"}},
		{ID: "exp-hidden", Title: "Secret", Subtitle: "Hidden Co", Visible: false,
			Bullets: []string{"Hidden sentinel bullet"}},
	}
	d.Sections[1].Visible = false
	d.Sections[1].Items = []cvdoc.Item{{ID: "edu-1", Title: "Hidden degree", Visible: true,
		Bullets: []string{"Hidden section sentinel"}}}
	return d
}

func TestProjectVisibleOnlyAndRedaction(t *testing.T) {
	p, err := Project(ProjectInput{Doc: syntheticDoc(), Action: ActionTailor,
		JD: "Experience with n8n\nAWS preferred\nSend CV to hr@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	joined := ""
	for _, item := range p.Items {
		joined += item.Text + "\n"
	}
	for _, banned := range []string{"Synthetic Person", "person@example.com",
		"+84 900 000 000", "Hidden sentinel", "Hidden section", "hr@example.com"} {
		if strings.Contains(joined, banned) {
			t.Errorf("projection leaks %q:\n%s", banned, joined)
		}
	}
	// Bullet containing a phone number is read-only, not a target.
	for _, b := range p.Targets {
		if strings.Contains(p.Evidence.Target[b.TargetRef], "900 111") {
			t.Error("contact bullet became an editable target")
		}
	}
	if !p.Evidence.RequireBindings {
		t.Error("projection must require bindings")
	}
	// Every target/cited fact binding metadata is present.
	for ref := range p.Evidence.Target {
		if _, ok := p.Evidence.TargetItem[ref]; !ok {
			t.Errorf("target %s missing binding", ref)
		}
	}
	for ref := range p.Evidence.CV {
		if _, ok := p.Evidence.CVItem[ref]; !ok {
			t.Errorf("fact %s missing binding", ref)
		}
	}
}

func TestProjectSelectionNarrowsAndRemovesTargetText(t *testing.T) {
	doc := syntheticDoc()
	full, err := Project(ProjectInput{Doc: doc, Action: ActionReview})
	if err != nil {
		t.Fatal(err)
	}
	var keep []string
	for _, item := range full.Items {
		if !strings.Contains(item.Text, "Built 3 n8n") {
			keep = append(keep, item.Ref)
		}
	}
	narrow, err := Project(ProjectInput{Doc: doc, Action: ActionReview, Selection: keep})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range narrow.Items {
		if strings.Contains(item.Text, "Built 3 n8n") {
			t.Errorf("removed text still outgoing as %s %s", item.Kind, item.Ref)
		}
	}
}

func TestProjectImproveBulletOnlyOwnItem(t *testing.T) {
	doc := syntheticDoc()
	doc.Sections[0].Items = append(doc.Sections[0].Items, cvdoc.Item{
		ID: "exp-2", Title: "Other", Subtitle: "Other Co", Visible: true,
		Bullets: []string{"Other employer sentinel"}})
	target := &TargetBinding{TargetRef: "T1", Kind: TargetBullet, SectionID: "experience",
		ItemID: "exp-1", BulletIndex: 0, OriginalFingerprint: Fingerprint("Built 3 n8n workflows for marketing.")}
	p, err := Project(ProjectInput{Doc: doc, Action: ActionImproveBullet, JD: "AWS", BulletTarget: target})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Targets) != 1 || len(p.Evidence.Job) != 0 {
		t.Fatalf("bullet projection targets=%d job=%d", len(p.Targets), len(p.Evidence.Job))
	}
	for _, item := range p.Items {
		if strings.Contains(item.Text, "Other employer") || strings.Contains(item.Text, "AWS") {
			t.Errorf("bullet projection leaks context: %q", item.Text)
		}
	}
}

func TestProjectOversizedNotTruncated(t *testing.T) {
	doc := syntheticDoc()
	for i := 0; i < 5; i++ {
		doc.Sections[0].Items[0].Bullets = append(doc.Sections[0].Items[0].Bullets,
			strings.Repeat("x", 4000))
	}
	p, err := Project(ProjectInput{Doc: doc, Action: ActionReview})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Oversized || p.CVCodePoints <= MaxCVCodePoints {
		t.Fatalf("oversized=%v points=%d", p.Oversized, p.CVCodePoints)
	}
	// Narrowing by selection brings it back under the bound.
	var keep []string
	for _, item := range p.Items {
		if len(item.Text) < 1000 {
			keep = append(keep, item.Ref)
		}
	}
	narrow, err := Project(ProjectInput{Doc: doc, Action: ActionReview, Selection: keep})
	if err != nil {
		t.Fatal(err)
	}
	if narrow.Oversized {
		t.Error("narrowed projection still oversized")
	}
}

func TestApplySuggestionsSnapshotSafety(t *testing.T) {
	doc := syntheticDoc()
	p, err := Project(ProjectInput{Doc: doc, Action: ActionReview})
	if err != nil {
		t.Fatal(err)
	}
	var bulletRef string
	for ref, b := range p.Targets {
		if b.Kind == TargetBullet && b.BulletIndex == 0 {
			bulletRef = ref
		}
	}
	next, err := ApplySuggestions(doc, p.Targets, []Suggestion{{
		TargetRef: bulletRef, Replacement: "Built 3 n8n workflows for the marketing team."}})
	if err != nil {
		t.Fatal(err)
	}
	if next.Sections[0].Items[0].Bullets[0] != "Built 3 n8n workflows for the marketing team." {
		t.Error("applied text wrong")
	}
	if doc.Sections[0].Items[0].Bullets[0] != "Built 3 n8n workflows for marketing." {
		t.Error("original document mutated")
	}
	// Stale snapshot rejects the batch.
	changed := doc
	changed.Sections = append([]cvdoc.Section{}, doc.Sections...)
	changed.Sections[0].Items = append([]cvdoc.Item{}, doc.Sections[0].Items...)
	changed.Sections[0].Items[0].Bullets = []string{"Edited elsewhere"}
	if _, err := ApplySuggestions(changed, p.Targets, []Suggestion{{
		TargetRef: bulletRef, Replacement: "Built 3 n8n workflows for the marketing team."}}); err == nil {
		t.Error("stale target applied")
	}
}
