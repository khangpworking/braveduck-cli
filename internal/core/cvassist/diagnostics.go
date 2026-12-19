package cvassist

import "strings"

// Diagnostic is a deterministic local check result. No network, no model.
type Diagnostic struct {
	Code string
	Text string
}

// Diagnose flags empty visible sections and repeated bullets locally.
func Diagnose(sections map[string][]string) []Diagnostic {
	var out []Diagnostic
	seen := map[string]bool{}
	for name, bullets := range sections {
		visible := 0
		for _, b := range bullets {
			norm := strings.Join(strings.Fields(strings.ToLower(b)), " ")
			if norm == "" {
				continue
			}
			visible++
			if seen[norm] {
				out = append(out, Diagnostic{"repeated_bullet", b})
			}
			seen[norm] = true
		}
		if visible == 0 {
			out = append(out, Diagnostic{"empty_section", name})
		}
	}
	return out
}
