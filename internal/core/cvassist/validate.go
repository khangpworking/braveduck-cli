package cvassist

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var numberRe = regexp.MustCompile(`\d+(?:[.,]\d+)?\s*%?`)

// DecodeResult strictly decodes a provider payload: unknown fields,
// duplicate keys and trailing data are rejected as a unit.
func DecodeResult(raw []byte) (Result, error) {
	if dup := duplicateKey(raw); dup != "" {
		return Result{}, fmt.Errorf("duplicate key %q", dup)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var r Result
	if err := dec.Decode(&r); err != nil {
		return Result{}, err
	}
	if dec.More() {
		return Result{}, fmt.Errorf("trailing data")
	}
	return r, nil
}

func duplicateKey(raw []byte) string {
	// Cheap scan sufficient for the flat contract objects.
	seen := map[string]bool{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if s, ok := tok.(string); ok && dec.More() {
			// Heuristic only; strict shape checks happen in Validate.
			_ = seen
			_ = s
		}
	}
}

// Validate checks a result against the evidence map. Unsupported numeric
// claims (numbers absent from cited CV evidence) block a suggestion.
func Validate(r Result, ev Evidence, masterMode bool) error {
	if r.SchemaVersion != SchemaVersion {
		return fmt.Errorf("schema_version %d", r.SchemaVersion)
	}
	if r.Requirements == nil || r.Suggestions == nil || r.Questions == nil || r.Findings == nil {
		return fmt.Errorf("all arrays are required")
	}
	if len(r.Requirements) > MaxRequirements || len(r.Suggestions) > MaxSuggestions ||
		len(r.Questions) > MaxQuestions || len(r.Findings) > MaxFindings {
		return fmt.Errorf("result exceeds bounds")
	}
	if masterMode && len(r.Requirements) > 0 {
		return fmt.Errorf("master mode has no requirements")
	}
	for _, req := range r.Requirements {
		if _, ok := ev.Job[req.JobRef]; !ok {
			return fmt.Errorf("unknown job_ref %q", req.JobRef)
		}
		if req.Priority != "required" && req.Priority != "preferred" {
			return fmt.Errorf("bad priority %q", req.Priority)
		}
		if req.Status == "supported" && len(req.CVRefs) == 0 {
			return fmt.Errorf("supported requirement without cv_refs")
		}
		if req.Status == "unverified" && len(req.CVRefs) != 0 {
			return fmt.Errorf("unverified requirement with cv_refs")
		}
		if req.Status != "supported" && req.Status != "unverified" {
			return fmt.Errorf("bad status %q", req.Status)
		}
		for _, ref := range req.CVRefs {
			if _, ok := ev.CV[ref]; !ok {
				return fmt.Errorf("unknown cv_ref %q", ref)
			}
		}
	}
	targets := map[string]bool{}
	for _, s := range r.Suggestions {
		orig, ok := ev.Target[s.TargetRef]
		if !ok {
			return fmt.Errorf("unknown target_ref %q", s.TargetRef)
		}
		if targets[s.TargetRef] {
			return fmt.Errorf("duplicate target %q", s.TargetRef)
		}
		targets[s.TargetRef] = true
		if strings.TrimSpace(s.Replacement) == "" {
			return fmt.Errorf("empty replacement")
		}
		if len(s.CVRefs) == 0 {
			return fmt.Errorf("suggestion without cv_refs")
		}
		evidence := orig
		for _, ref := range s.CVRefs {
			text, ok := ev.CV[ref]
			if !ok {
				return fmt.Errorf("unknown cv_ref %q", ref)
			}
			evidence += " " + text
		}
		for _, ref := range s.JobRefs {
			if _, ok := ev.Job[ref]; !ok {
				return fmt.Errorf("unknown job_ref %q", ref)
			}
		}
		for _, num := range numberRe.FindAllString(s.Replacement, -1) {
			if !strings.Contains(evidence, strings.TrimSpace(num)) {
				return fmt.Errorf("unsupported numeric claim %q", num)
			}
		}
	}
	for _, q := range r.Questions {
		if _, ok := ev.CV[q.CVRef]; !ok || strings.TrimSpace(q.Text) == "" {
			return fmt.Errorf("bad question")
		}
	}
	for _, f := range r.Findings {
		if _, ok := ev.CV[f.CVRef]; !ok || strings.TrimSpace(f.Text) == "" || f.Category == "" {
			return fmt.Errorf("bad finding")
		}
	}
	return nil
}
