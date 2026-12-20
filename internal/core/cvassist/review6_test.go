package cvassist

import (
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
)

// Permanent regressions for the 6de1a7d owner review (six findings).
// The review's own check.sh/check-ui.sh overlays exercise the same
// cases; these keep them in the repo suite.

func review6Result() (Result, Evidence) {
	txt := "Built 3 workflows."
	ev := Evidence{CV: map[string]string{"C1": txt}, Target: map[string]string{"T1": txt},
		TargetItem: map[string]string{"T1": "A"}, CVItem: map[string]string{"C1": "A"}}
	r := Result{SchemaVersion: 1, Requirements: []Requirement{}, Questions: []Question{},
		Findings: []Finding{}, Suggestions: []Suggestion{{TargetRef: "T1",
			CVRefs: []string{"C1"}, JobRefs: []string{}, Reason: "Improve focus",
			Replacement: "Delivered 3 workflows."}}}
	return r, ev
}

func TestReview6MasterNilJobRefs(t *testing.T) {
	r, ev := review6Result()
	if err := Validate(r, ev, true); err != nil {
		t.Fatal("valid master case rejected", err)
	}
	r.Suggestions[0].JobRefs = nil
	if Validate(r, ev, true) == nil {
		t.Error("missing job_refs passed master validation")
	}
	if Validate(r, ev, false) == nil {
		t.Error("missing job_refs passed job validation")
	}
	// Only [] is valid for master, even when the alias exists.
	ev.Job = map[string]string{"J1": "AWS"}
	r.Suggestions[0].JobRefs = []string{"J1"}
	if Validate(r, ev, true) == nil {
		t.Error("master suggestion with a job ref accepted")
	}
}

func TestReview6BulletTarget(t *testing.T) {
	base := PreviewInput{Scope: ScopeMaster, Action: ActionImproveBullet, Source: SourceMaster,
		Language: LanguagePreserve, ContentFingerprint: Fingerprint("d")}
	bad := []*TargetBinding{
		{SectionID: "basics", TargetRef: "T1", BulletIndex: -1, OriginalFingerprint: Fingerprint("summary")},
		{SectionID: "experience", TargetRef: "T1", Kind: TargetSummary, ItemID: "A", BulletIndex: 0, OriginalFingerprint: Fingerprint("x")},
		{SectionID: "experience", TargetRef: "T1", Kind: TargetBullet, BulletIndex: 0, OriginalFingerprint: Fingerprint("x")},
		{SectionID: "experience", TargetRef: "T1", Kind: TargetBullet, ItemID: "A", BulletIndex: -1, OriginalFingerprint: Fingerprint("x")},
	}
	for i, b := range bad {
		in := base
		in.BulletTarget = b
		if ValidatePreviewInput(in) == nil {
			t.Errorf("bad bullet target %d accepted", i)
		}
	}
	good := base
	good.BulletTarget = &TargetBinding{SectionID: "experience", TargetRef: "T1", Kind: TargetBullet,
		ItemID: "A", BulletIndex: 0, OriginalFingerprint: Fingerprint("Built 3 workflows.")}
	if err := ValidatePreviewInput(good); err != nil {
		t.Errorf("valid bullet target rejected: %v", err)
	}

	// Resolution against the snapshot: visible bullet + fingerprint.
	doc := cvdoc.Blank()
	doc.Sections[0].Items = []cvdoc.Item{{ID: "A", Title: "Engineer", Visible: true,
		Bullets: []string{"Built 3 workflows.", "Built 3 workflows."}}}
	b := *good.BulletTarget
	if text, err := ResolveTarget(doc, b); err != nil || text != "Built 3 workflows." {
		t.Errorf("resolve visible bullet = %q, %v", text, err)
	}
	stale := b
	stale.OriginalFingerprint = Fingerprint("Edited since")
	if _, err := ResolveTarget(doc, stale); err == nil {
		t.Error("stale fingerprint resolved")
	}
	hidden := doc
	hidden.Sections = append([]cvdoc.Section{}, doc.Sections...)
	hidden.Sections[0].Items = []cvdoc.Item{{ID: "A", Visible: false, Bullets: []string{"Built 3 workflows."}}}
	if _, err := ResolveTarget(hidden, b); err == nil {
		t.Error("hidden item bullet resolved")
	}
	out := b
	out.BulletIndex = 5
	if _, err := ResolveTarget(doc, out); err == nil {
		t.Error("out-of-range bullet resolved")
	}
}

func TestReview6UnboundEvidence(t *testing.T) {
	// Missing CVItem entry for a fact cited by an item-bound target.
	r, ev := review6Result()
	ev.CV["C2"] = "Delivered 50 workflows."
	r.Suggestions[0].CVRefs = []string{"C2"}
	r.Suggestions[0].Replacement = "Delivered 50 workflows."
	if Validate(r, ev, false) == nil {
		t.Error("unbound fact credited to a specific employer")
	}
	// Mismatched source item.
	ev.CVItem["C2"] = "B"
	if Validate(r, ev, false) == nil {
		t.Error("cross-item fact credited to item A")
	}
	// Valid same-item provenance passes.
	ev.CVItem["C2"] = "A"
	if err := Validate(r, ev, false); err != nil {
		t.Errorf("valid same-item evidence rejected: %v", err)
	}
	// Explicit cross-item summary (target bound to "") may cite several
	// verified items, but a missing entry still fails.
	r, ev = review6Result()
	ev.TargetItem["T1"] = ""
	ev.CV["C2"] = "Delivered 50 workflows."
	ev.CVItem["C2"] = "B"
	r.Suggestions[0].CVRefs = []string{"C1", "C2"}
	r.Suggestions[0].Replacement = "Delivered 50 workflows."
	if err := Validate(r, ev, false); err != nil {
		t.Errorf("explicit cross-item summary rejected: %v", err)
	}
	delete(ev.CVItem, "C2")
	if Validate(r, ev, false) == nil {
		t.Error("cross-item summary with missing metadata accepted")
	}
	// Missing binding metadata entirely fails when bindings are required
	// (the production projection always requires them).
	r, ev = review6Result()
	ev.TargetItem = nil
	ev.CVItem = nil
	ev.RequireBindings = true
	if Validate(r, ev, false) == nil {
		t.Error("missing binding metadata accepted under RequireBindings")
	}
}

func TestReview6MoneyClaim(t *testing.T) {
	mk := func(evidence, replacement string) (Result, Evidence) {
		r, ev := review6Result()
		ev.CV["C1"] = evidence
		ev.Target["T1"] = evidence
		r.Suggestions[0].Replacement = replacement
		return r, ev
	}
	bad := [][2]string{
		{"Built 3 workflows.", "Saved $3 million."},           // count -> money
		{"Built 3 workflows.", "Saved 3 million USD."},        // same, spelled out
		{"Xây dựng 3 quy trình.", "Tiết kiệm 3 triệu đồng."},  // VI count -> money
		{"Managed a $3 million budget.", "Saved $3 million."}, // context change
		{"Saved $3 thousand.", "Saved $3 million."},           // multiplier change
		{"Saved 3 million EUR.", "Saved $3 million."},         // currency change
		{"Tiết kiệm 3 triệu đồng.", "Tiết kiệm 3 tỷ đồng."},   // VI multiplier
		{"Built 3 workflows.", "Tiết kiệm $3 million."},       // mixed language
	}
	for _, c := range bad {
		r, ev := mk(c[0], c[1])
		applicable, questions, err := PartitionSuggestions(r, ev, false)
		if err == nil && len(applicable) > 0 {
			t.Errorf("unverified money claim applicable: %q -> %q", c[0], c[1])
		}
		if err == nil && len(questions) == 0 {
			t.Errorf("unverified money claim not routed to clarification: %q -> %q", c[0], c[1])
		}
		if Validate(r, ev, false) == nil {
			t.Errorf("unverified money claim passed strict validation: %q -> %q", c[0], c[1])
		}
	}
	good := [][2]string{
		{"Saved $3 million annually.", "Saved 3 million USD annually."},
		{"Saved $3 million annually.", "Saved $3 million."},
		{"Tiết kiệm 3 triệu đồng mỗi năm.", "Tiết kiệm 3 triệu đồng."},
		{"Built 3 workflows.", "Delivered 3 workflows."},
	}
	for _, c := range good {
		r, ev := mk(c[0], c[1])
		if err := Validate(r, ev, false); err != nil {
			t.Errorf("supported claim rejected %q -> %q: %v", c[0], c[1], err)
		}
	}
}

func TestReview6RequirementEvidence(t *testing.T) {
	r, ev := review6Result()
	ev.Job = map[string]string{"J1": "AWS"}
	r.Requirements = []Requirement{{JobRef: "J1", Priority: "required", Status: "supported", CVRefs: []string{"C1"}}}
	if Validate(r, ev, false) == nil {
		t.Error("AWS marked supported solely by 'Built 3 workflows.'")
	}
	part, err := PartitionResult(r, ev, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(part.Requirements) != 1 || part.Requirements[0].Status != "unverified" ||
		len(part.Requirements[0].CVRefs) != 0 {
		t.Errorf("false requirement not downgraded: %+v", part.Requirements)
	}
	if len(part.Questions) == 0 || !strings.Contains(part.Questions[0].Text, "AWS") {
		t.Errorf("downgrade produced no human-review question: %+v", part.Questions)
	}
	// Grounded requirement stays supported.
	ev.CV["C1"] = "Built 3 workflows on AWS."
	ev.Target["T1"] = ev.CV["C1"]
	if err := Validate(r, ev, false); err != nil {
		t.Errorf("grounded AWS requirement rejected: %v", err)
	}
	// Uncertain (no concrete term) is downgraded for human review,
	// never kept as supported and never claimed as verified.
	r, ev = review6Result()
	ev.Job = map[string]string{"J1": "Strong teamwork and communication"}
	r.Requirements = []Requirement{{JobRef: "J1", Priority: "preferred", Status: "supported", CVRefs: []string{"C1"}}}
	part, err = PartitionResult(r, ev, false)
	if err != nil {
		t.Fatal(err)
	}
	if part.Requirements[0].Status != "unverified" {
		t.Errorf("uncertain requirement kept supported: %+v", part.Requirements)
	}
}

func TestLeadershipClaimNeedsEvidence(t *testing.T) { // T04
	r, ev := review6Result()
	ev.CV["C1"] = "Supported automation work and improved speed by 40% at Example Co."
	ev.Target["T1"] = ev.CV["C1"]
	r.Suggestions[0].Replacement = "Led a team and improved speed by 40%."
	if Validate(r, ev, false) == nil {
		t.Error("leadership assertion accepted from 'supported' evidence")
	}
	// Metric transfer from another item is already blocked by binding;
	// same-item supported metric passes.
	r.Suggestions[0].Replacement = "Supported automation work, improving speed by 40%."
	if err := Validate(r, ev, false); err != nil {
		t.Errorf("supported same-item claim rejected: %v", err)
	}
	// Vietnamese leadership likewise.
	ev.CV["C1"] = "Hỗ trợ xây dựng quy trình tự động."
	ev.Target["T1"] = ev.CV["C1"]
	r.Suggestions[0].Replacement = "Lãnh đạo đội xây dựng quy trình tự động."
	if Validate(r, ev, false) == nil {
		t.Error("VI leadership assertion accepted without evidence")
	}
}
