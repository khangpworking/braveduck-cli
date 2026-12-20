package cvassist

import (
	"os"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
)

func fixtureEvidence() Evidence {
	return Evidence{
		Job:    map[string]string{"J1": "Experience with n8n", "J2": "AWS preferred"},
		CV:     map[string]string{"C1": "Built 3 n8n workflows for marketing."},
		Target: map[string]string{"T1": "Built 3 n8n workflows for marketing."},
	}
}

func validResult() Result {
	return Result{
		SchemaVersion: 1,
		Requirements:  []Requirement{},
		Questions:     []Question{},
		Findings:      []Finding{},
		Suggestions: []Suggestion{{
			TargetRef:   "T1",
			Replacement: "Built 3 n8n workflows for the marketing team.",
			Reason:      "Clarifies who used the workflows.",
			CVRefs:      []string{"C1"},
			JobRefs:     []string{"J1"},
		}},
	}
}

func TestSyntheticFixtureValid(t *testing.T) {
	raw, err := os.ReadFile("testdata/tailor-valid.json")
	if err != nil {
		t.Fatal(err)
	}
	r, err := DecodeResult(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := Validate(r, fixtureEvidence(), false); err != nil {
		t.Fatal(err)
	}
}

// The nine owner-review regressions, retained verbatim as scenarios.
func TestOwnerReviewRegressions(t *testing.T) {
	raw, err := os.ReadFile("testdata/tailor-valid.json")
	if err != nil {
		t.Fatal(err)
	}
	original := string(raw)
	cases := []struct {
		name, old, new string
		master         bool
	}{
		{"duplicateRoot", `"schema_version": 1`, `"schema_version": 99, "schema_version": 1`, false},
		{"duplicateNested", `"target_ref": "T1"`, `"target_ref":"T9","target_ref":"T1"`, false},
		{"trailingDelimiter", "\n}", "\n}]", false},
		{"missingReason", `"reason": "Clarifies who used the workflows.",`, "", false},
		{"missingJobRefs", `, "job_refs": ["J1"]`, "", false},
		{"metricFromProductName", "Built 3 n8n workflows", "Built 8 n8n workflows", false},
		{"skillOnlyInJD", "Built 3 n8n workflows", "Built 3 n8n workflows on AWS", false},
		{"masterWithJobRefs", original[strings.Index(original, `"requirements"`):strings.Index(original, `"suggestions"`)], `"requirements":[],`, true},
		{"invalidFindingCategory", `"findings": []`, `"findings": [{"category":"__unknown__","cv_ref":"C1","text":"example"}]`, false},
	}
	ev := fixtureEvidence()
	decode := func(input string, master bool) error {
		r, e := DecodeResult([]byte(input))
		if e != nil {
			return e
		}
		return Validate(r, ev, master)
	}
	if err := decode(original, false); err != nil {
		t.Fatal("original must pass", err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Count(original, tc.old) != 1 {
				t.Fatal("fixture changed, revisit test")
			}
			if err := decode(strings.Replace(original, tc.old, tc.new, 1), tc.master); err == nil {
				t.Error("invalid result accepted")
			}
		})
	}
}

func TestDecodeExactAndEscapedKeys(t *testing.T) {
	raw, _ := os.ReadFile("testdata/tailor-valid.json")
	original := string(raw)
	// Escaped spelling of the same key still duplicates.
	escaped := strings.Replace(original, `"schema_version": 1`,
		`"schema_version": 1, "schema_versio\u006e": 1`, 1)
	if _, err := DecodeResult([]byte(escaped)); err == nil {
		t.Error("escaped duplicate key accepted")
	}
	// Case-variant field name is not the exact field.
	cased := strings.Replace(original, `"schema_version"`, `"Schema_Version"`, 1)
	if _, err := DecodeResult([]byte(cased)); err == nil {
		t.Error("case-variant field accepted")
	}
	// Duplicate inside an array element object.
	dupElem := strings.Replace(original, `"job_ref": "J1"`, `"job_ref": "J1", "job_ref": "J2"`, 1)
	if _, err := DecodeResult([]byte(dupElem)); err == nil {
		t.Error("duplicate key in array element accepted")
	}
	// Same key in distinct sibling objects is fine (fixture already has
	// cv_refs in requirements and suggestions); trailing whitespace too.
	if _, err := DecodeResult([]byte(original + " \n\t")); err != nil {
		t.Errorf("sibling keys / trailing whitespace rejected: %v", err)
	}
	// A second root value is trailing data.
	if _, err := DecodeResult([]byte(original + "{}")); err == nil {
		t.Error("second root value accepted")
	}
}

func TestMissingVersusEmptyArrays(t *testing.T) {
	ev := fixtureEvidence()
	r := validResult()
	r.Suggestions[0].JobRefs = []string{} // present but empty: allowed
	if err := Validate(r, ev, false); err != nil {
		t.Errorf("empty job_refs rejected: %v", err)
	}
	r.Suggestions[0].JobRefs = nil // missing/null: rejected
	if err := Validate(r, ev, false); err == nil {
		t.Error("missing job_refs accepted")
	}
	r = validResult()
	r.Suggestions[0].Reason = "   "
	if err := Validate(r, ev, false); err == nil {
		t.Error("blank reason accepted")
	}
	r = validResult()
	r.Suggestions[0].Reason = strings.Repeat("x", MaxReasonRunes+1)
	if err := Validate(r, ev, false); err == nil {
		t.Error("overlong reason accepted")
	}
	r = validResult()
	r.Requirements = []Requirement{{JobRef: "J1", Priority: "required", Status: "unverified", CVRefs: nil}}
	if err := Validate(r, ev, false); err == nil {
		t.Error("requirement with missing cv_refs accepted")
	}
}

func TestUnsupportedMetricBlocked(t *testing.T) {
	// Otherwise-valid suggestion (reason + job_refs present) so this
	// exercises numeric validation, not shape validation.
	r := validResult()
	r.Suggestions[0].Replacement = "Built 3 n8n workflows, improving speed by 40%."
	if err := Validate(r, fixtureEvidence(), false); err == nil {
		t.Fatal("expected unsupported numeric claim to be blocked")
	}
}

func TestQuantityUnitsAndScope(t *testing.T) {
	ev := Evidence{
		Job:    map[string]string{"J1": "n8n"},
		CV:     map[string]string{"C1": "Cut report time by 40 across 3 workflows; latency 1.5s."},
		Target: map[string]string{"T1": "Cut report time by 40 across 3 workflows; latency 1.5s."},
	}
	mk := func(repl string) Result {
		r := validResult()
		r.Suggestions[0].Replacement = repl
		return r
	}
	bad := []string{
		"Cut report time by 40% across 3 workflows.",             // 40 is not 40%
		"Cut report time by 40 across 30 workflows.",             // 3 is not 30
		"Cut report time by 40 across 3 workflows; latency 15s.", // decimal shift
		"Built 8 n8n workflows.",                                 // digit from product name
	}
	for _, repl := range bad {
		if err := Validate(mk(repl), ev, false); err == nil {
			t.Errorf("unsupported quantity accepted: %q", repl)
		}
	}
	good := []string{
		"Cut report time by 40 across 3 workflows.",
		"Latency 1.50s across 3 workflows.", // decimal formatting only
	}
	for _, repl := range good {
		if err := Validate(mk(repl), ev, false); err != nil {
			t.Errorf("supported quantity rejected %q: %v", repl, err)
		}
	}
}

func TestSkillEvidenceAndPartition(t *testing.T) {
	r := validResult()
	r.Suggestions[0].Replacement = "Built 3 n8n workflows on AWS for the marketing team."
	if err := Validate(r, fixtureEvidence(), false); err == nil {
		t.Fatal("AWS claim with JD-only evidence accepted")
	}
	applicable, questions, err := PartitionSuggestions(r, fixtureEvidence(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(applicable) != 0 || len(questions) != 1 { // routed to clarification
		t.Fatalf("want 0 applicable + clarification question, got %d/%d", len(applicable), len(questions))
	}
	// Legitimate product name already in CV evidence passes.
	r.Suggestions[0].Replacement = "Built 3 n8n workflows for the marketing team."
	if err := Validate(r, fixtureEvidence(), false); err != nil {
		t.Errorf("supported n8n edit rejected: %v", err)
	}
}

func TestSourceBindingBlocksTransfer(t *testing.T) {
	ev := fixtureEvidence()
	ev.CV["C2"] = "Improved speed by 40% at another employer."
	ev.CVItem = map[string]string{"C1": "exp-1", "C2": "exp-2"}
	ev.TargetItem = map[string]string{"T1": "exp-1"}
	r := validResult()
	r.Suggestions[0].Replacement = "Built 3 n8n workflows, improving speed by 40%."
	r.Suggestions[0].CVRefs = []string{"C1", "C2"}
	if err := Validate(r, ev, false); err == nil {
		t.Fatal("metric transferred from a different employer")
	}
}

func TestVietnamesePositiveControl(t *testing.T) {
	ev := Evidence{
		Job:    map[string]string{"J1": "Kinh nghiệm n8n"},
		CV:     map[string]string{"C1": "Xây dựng 3 quy trình n8n cho đội marketing."},
		Target: map[string]string{"T1": "Xây dựng 3 quy trình n8n cho đội marketing."},
	}
	r := validResult()
	r.Suggestions[0].Replacement = "Xây dựng 3 quy trình n8n cho đội marketing, giảm việc thủ công."
	r.Suggestions[0].Reason = "Làm rõ phạm vi công việc."
	if err := Validate(r, ev, false); err != nil {
		t.Errorf("Vietnamese supported edit rejected: %v", err)
	}
}

func TestMasterModeRejectsJobRefs(t *testing.T) {
	r := validResult() // carries job_refs J1, alias map contains J1
	if err := Validate(r, fixtureEvidence(), true); err == nil {
		t.Fatal("master suggestion with job_refs accepted")
	}
	r.Suggestions[0].JobRefs = []string{}
	if err := Validate(r, fixtureEvidence(), true); err != nil {
		t.Errorf("master suggestion without job refs rejected: %v", err)
	}
}

func TestFindingCategoryEnum(t *testing.T) {
	r := validResult()
	r.Findings = []Finding{{Category: FindingFormatting, CVRef: "C1", Text: "Bullet is long."}}
	if err := Validate(r, fixtureEvidence(), false); err != nil {
		t.Errorf("known category rejected: %v", err)
	}
	r.Findings[0].Category = "whatever"
	if err := Validate(r, fixtureEvidence(), false); err == nil {
		t.Error("unknown category accepted")
	}
}

func TestPreviewAndSuggestInputs(t *testing.T) {
	job := PreviewInput{Action: ActionTailor, Language: LanguagePreserve, Scope: ScopeJob,
		Source: SourceMaster, JobID: 12, ContentFingerprint: Fingerprint("doc")}
	if err := ValidatePreviewInput(job); err != nil {
		t.Errorf("valid job preview rejected: %v", err)
	}
	master := PreviewInput{Action: ActionReview, Language: LanguageVietnamese, Scope: ScopeMaster,
		Source: SourceMaster, ContentFingerprint: Fingerprint("doc")}
	if err := ValidatePreviewInput(master); err != nil {
		t.Errorf("valid master preview rejected: %v", err)
	}
	bad := []PreviewInput{
		{Action: ActionTailor, Language: LanguagePreserve, Scope: ScopeMaster, Source: SourceMaster, ContentFingerprint: "x"},
		{Action: ActionReview, Language: LanguagePreserve, Scope: ScopeMaster, Source: SourceMaster, JobID: 3, ContentFingerprint: "x"},
		{Action: ActionTailor, Language: LanguagePreserve, Scope: ScopeJob, Source: SourceMaster, ContentFingerprint: "x"},
		{Action: ActionImproveBullet, Language: LanguageEnglish, Scope: ScopeJob, Source: SourceJobDraft, JobID: 1, ContentFingerprint: "x"},
		{Action: "chat", Language: LanguagePreserve, Scope: ScopeJob, Source: SourceMaster, JobID: 1, ContentFingerprint: "x"},
	}
	for i, in := range bad {
		if err := ValidatePreviewInput(in); err == nil {
			t.Errorf("bad preview %d accepted", i)
		}
	}
	bullet := job
	bullet.Action = ActionImproveBullet
	bullet.BulletTarget = &TargetBinding{TargetRef: "T1", SectionID: "experience",
		ItemID: "exp-1", BulletIndex: 0, OriginalFingerprint: Fingerprint("Built 3 n8n workflows")}
	if err := ValidatePreviewInput(bullet); err != nil {
		t.Errorf("valid bullet preview rejected: %v", err)
	}
	if err := ValidateSuggestInput(SuggestInput{PreviewID: "p1", Confirmed: true}); err != nil {
		t.Errorf("confirmed suggest rejected: %v", err)
	}
	if err := ValidateSuggestInput(SuggestInput{PreviewID: "p1"}); err == nil {
		t.Error("unconfirmed suggest accepted")
	}
}

func TestDiagnose(t *testing.T) {
	d := Diagnose(map[string][]string{"experience": {"Built APIs", "built  apis"}, "skills": {}})
	if len(d) != 2 {
		t.Fatalf("want 2 diagnostics, got %v", d)
	}
}

func TestDiagnoseDocumentVisibility(t *testing.T) {
	doc := cvdoc.Blank()
	// Visible section, item with title+summary but no bullets: not empty.
	doc.Sections[0].Items = []cvdoc.Item{{ID: "exp-1", Title: "Engineer",
		Summary: "Built automation.", Visible: true}}
	// Hidden section with no content: ignored. Education stays visible+empty.
	doc.Sections[2].Visible = false
	// Hidden item repeating a visible bullet: not a repeat.
	doc.Sections[0].Items[0].Bullets = []string{"Built APIs"}
	doc.Sections[0].Items = append(doc.Sections[0].Items,
		cvdoc.Item{ID: "exp-2", Title: "Old", Visible: false, Bullets: []string{"built apis"}})
	d := DiagnoseDocument(doc)
	for _, diag := range d {
		if diag.Code == FindingRepeatedBullet {
			t.Errorf("hidden bullet counted as repeat: %v", d)
		}
		if diag.Code == FindingEmptySection && diag.Text == "Experience" {
			t.Errorf("section with title/summary flagged empty: %v", d)
		}
		if diag.Code == FindingEmptySection && diag.Text == "Skills" {
			t.Errorf("hidden section flagged empty: %v", d)
		}
	}
	foundEducation := false
	for _, diag := range d {
		foundEducation = foundEducation || (diag.Code == FindingEmptySection && diag.Text == "Education")
	}
	if !foundEducation {
		t.Errorf("visible empty Education not flagged: %v", d)
	}
}

func TestDiagnosePDFTextTemplates(t *testing.T) {
	doc := cvdoc.Blank()
	doc.Basics.Name = "Nguyễn Văn A"
	doc.Basics.Headline = "Kỹ sư phần mềm"
	doc.Sections[0].Items = []cvdoc.Item{{ID: "exp-1", Title: "Kỹ sư", Visible: true,
		Bullets: []string{"Xây dựng 3 quy trình n8n cho đội marketing"}}}
	extracted := "NGUYỄN VĂN A\nKỹ sư phần mềm\nExperience\nKỹ sư\nXây dựng 3 quy trình\nn8n cho đội marketing"
	for _, tmpl := range Templates {
		d, err := DiagnosePDFText(doc, tmpl, extracted)
		if err != nil {
			t.Fatalf("%s: %v", tmpl, err)
		}
		if len(d) != 0 {
			t.Errorf("%s: wrapped Vietnamese text flagged missing: %v", tmpl, d)
		}
	}
	d, err := DiagnosePDFText(doc, "classic", "Nguyễn Văn A only")
	if err != nil || len(d) == 0 {
		t.Errorf("missing extracted text not flagged: %v %v", d, err)
	}
	if _, err := DiagnosePDFText(doc, "unknown", extracted); err == nil {
		t.Error("unknown template accepted")
	}
}
