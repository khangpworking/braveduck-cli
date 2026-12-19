package cvassist

import (
	"os"
	"testing"
)

func fixtureEvidence() Evidence {
	return Evidence{
		Job:    map[string]string{"J1": "Experience with n8n", "J2": "AWS preferred"},
		CV:     map[string]string{"C1": "Built 3 n8n workflows for marketing."},
		Target: map[string]string{"T1": "Built 3 n8n workflows for marketing."},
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

func TestUnsupportedMetricBlocked(t *testing.T) {
	r := Result{SchemaVersion: 1, Requirements: []Requirement{}, Questions: []Question{}, Findings: []Finding{},
		Suggestions: []Suggestion{{TargetRef: "T1", Replacement: "Built 3 n8n workflows, improving speed by 40%.", CVRefs: []string{"C1"}}}}
	if err := Validate(r, fixtureEvidence(), false); err == nil {
		t.Fatal("expected unsupported numeric claim to be blocked")
	}
}

func TestDiagnose(t *testing.T) {
	d := Diagnose(map[string][]string{"experience": {"Built APIs", "built  apis"}, "skills": {}})
	if len(d) != 2 {
		t.Fatalf("want 2 diagnostics, got %v", d)
	}
}
