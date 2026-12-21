package cvassist

import (
	"strings"
	"testing"
)

func TestDuplicateSuggestionWarning(t *testing.T) {
	ev := Evidence{
		CV:     map[string]string{"C1": "Built 3 n8n workflows for the marketing team."},
		Target: map[string]string{"T1": "Summary.", "T2": "Did workflows.", "T3": "Other."},
	}
	mk := func(ref, repl string) Suggestion {
		return Suggestion{TargetRef: ref, Replacement: repl, Reason: "r", CVRefs: []string{"C1"}, JobRefs: []string{}}
	}
	r := Result{SchemaVersion: SchemaVersion, Requirements: []Requirement{}, Questions: []Question{}, Findings: []Finding{},
		Suggestions: []Suggestion{
			mk("T1", "Built 3 n8n workflows for the marketing team."),
			mk("T2", "built  3 n8n workflows for the marketing team"),
			mk("T3", "Built n8n workflows."),
		}}
	part, err := PartitionResult(r, ev, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(part.Applicable) != 3 {
		t.Fatalf("applicable=%d", len(part.Applicable))
	}
	if len(part.Warnings) != 1 || part.Warnings[0].Category != FindingRepeatedBullet ||
		!strings.Contains(part.Warnings[0].Text, "Duplicate suggestion") {
		t.Fatalf("warnings=%+v", part.Warnings)
	}
	// Distinct replacements: no warning.
	r.Suggestions[1].Replacement = "Automated marketing workflows with n8n."
	part, err = PartitionResult(r, ev, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(part.Warnings) != 0 {
		t.Fatalf("warnings=%+v", part.Warnings)
	}
}
