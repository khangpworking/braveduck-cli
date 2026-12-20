package cvassist

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// DecodeResult strictly decodes a provider payload: exact field names,
// unique keys per object (including objects in arrays and escaped keys),
// unknown fields and any trailing data after the single root value are
// rejected as a unit. The same key in distinct sibling objects is fine.
func DecodeResult(raw []byte) (Result, error) {
	if err := checkObjectKeys(raw); err != nil {
		return Result{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var r Result
	if err := dec.Decode(&r); err != nil {
		return Result{}, err
	}
	// Require EOF after optional whitespace: an extra delimiter such as
	// a trailing ] or a second value is trailing data.
	if rest := bytes.TrimSpace(raw[dec.InputOffset():]); len(rest) > 0 {
		return Result{}, fmt.Errorf("trailing data after result")
	}
	return r, nil
}

// allowedKeys maps a JSON path pattern to the exact field names allowed
// in objects at that path. Array elements use "[]".
var allowedKeys = map[string]map[string]bool{
	"":               {"schema_version": true, "requirements": true, "suggestions": true, "questions": true, "findings": true},
	"requirements[]": {"job_ref": true, "priority": true, "status": true, "cv_refs": true},
	"suggestions[]":  {"target_ref": true, "replacement": true, "reason": true, "cv_refs": true, "job_refs": true},
	"questions[]":    {"cv_ref": true, "text": true},
	"findings[]":     {"category": true, "cv_ref": true, "text": true},
}

// checkObjectKeys walks the token stream once, enforcing unique keys
// per object and exact (case-sensitive) field names. Decoder tokens
// return unescaped key strings, so "schema_version" written with a
// \u escape still collides with the plain spelling.
func checkObjectKeys(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var walk func(path string) error
	walk = func(path string) error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		delim, ok := tok.(json.Delim)
		if !ok {
			return nil // scalar value
		}
		switch delim {
		case '{':
			allowed, known := allowedKeys[path]
			seen := map[string]bool{}
			for dec.More() {
				ktok, err := dec.Token()
				if err != nil {
					return err
				}
				key, ok := ktok.(string)
				if !ok {
					return fmt.Errorf("object key is not a string")
				}
				if seen[key] {
					return fmt.Errorf("duplicate key %q", key)
				}
				seen[key] = true
				if known && !allowed[key] {
					return fmt.Errorf("unknown field %q", key)
				}
				child := key
				if path != "" {
					child = path + "." + key
				}
				// Array fields: elements live under key+"[]".
				if err := walk(child); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil { // closing }
				return err
			}
			return nil
		case '[':
			elemPath := path + "[]"
			// requirements -> requirements[]; nested arrays keep path.
			if strings.HasSuffix(path, "[]") {
				elemPath = path
			}
			for dec.More() {
				if err := walk(elemPath); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil { // closing ]
				return err
			}
			return nil
		default:
			return fmt.Errorf("unexpected delimiter %q", delim)
		}
	}
	if err := walk(""); err != nil {
		if err == io.EOF {
			return fmt.Errorf("empty result")
		}
		return err
	}
	return nil
}

func boundedText(name, v string, max int) error {
	if strings.TrimSpace(v) == "" {
		return fmt.Errorf("%s is required", name)
	}
	if utf8.RuneCountInString(v) > max {
		return fmt.Errorf("%s is over %d characters", name, max)
	}
	if strings.ContainsRune(v, '\x00') {
		return fmt.Errorf("%s contains a NUL byte", name)
	}
	return nil
}

func checkRefs(name string, refs []string, known map[string]string) error {
	if refs == nil {
		return fmt.Errorf("%s is required (use [] when empty)", name)
	}
	if len(refs) > MaxRefsPerField {
		return fmt.Errorf("%s has too many refs", name)
	}
	seen := map[string]bool{}
	for _, ref := range refs {
		if _, ok := known[ref]; !ok {
			return fmt.Errorf("unknown %s %q", name, ref)
		}
		if seen[ref] {
			return fmt.Errorf("duplicate %s %q", name, ref)
		}
		seen[ref] = true
	}
	return nil
}

// Validate checks a result against the evidence map. Unsupported claims
// (numbers, tools or skills absent from cited CV evidence) block the
// suggestion. Job references are requirements only and never count as
// evidence. In master mode every job reference is rejected, regardless
// of what the caller's alias map contains.
func Validate(r Result, ev Evidence, masterMode bool) error {
	_, _, err := partition(r, ev, masterMode, true)
	return err
}

// PartitionSuggestions splits a structurally valid result into
// applicable suggestions and clarification questions. A suggestion whose
// claim is not supported by cited CV evidence is not applicable: it is
// routed to a question the user can answer with a verified fact, never
// offered as a one-click edit. Structural problems reject the unit.
func PartitionSuggestions(r Result, ev Evidence, masterMode bool) (applicable []Suggestion, questions []Question, err error) {
	return partition(r, ev, masterMode, false)
}

func partition(r Result, ev Evidence, masterMode, strict bool) ([]Suggestion, []Question, error) {
	if r.SchemaVersion != SchemaVersion {
		return nil, nil, fmt.Errorf("schema_version %d", r.SchemaVersion)
	}
	if r.Requirements == nil || r.Suggestions == nil || r.Questions == nil || r.Findings == nil {
		return nil, nil, fmt.Errorf("all arrays are required")
	}
	if len(r.Requirements) > MaxRequirements || len(r.Suggestions) > MaxSuggestions ||
		len(r.Questions) > MaxQuestions || len(r.Findings) > MaxFindings {
		return nil, nil, fmt.Errorf("result exceeds bounds")
	}
	if masterMode && len(r.Requirements) > 0 {
		return nil, nil, fmt.Errorf("master mode has no requirements")
	}
	for _, req := range r.Requirements {
		if _, ok := ev.Job[req.JobRef]; !ok {
			return nil, nil, fmt.Errorf("unknown job_ref %q", req.JobRef)
		}
		if req.Priority != "required" && req.Priority != "preferred" {
			return nil, nil, fmt.Errorf("bad priority %q", req.Priority)
		}
		if err := checkRefs("cv_refs", req.CVRefs, ev.CV); err != nil {
			return nil, nil, err
		}
		switch req.Status {
		case "supported":
			if len(req.CVRefs) == 0 {
				return nil, nil, fmt.Errorf("supported requirement without cv_refs")
			}
		case "unverified":
			if len(req.CVRefs) != 0 {
				return nil, nil, fmt.Errorf("unverified requirement with cv_refs")
			}
		default:
			return nil, nil, fmt.Errorf("bad status %q", req.Status)
		}
	}
	var applicable []Suggestion
	questions := append([]Question{}, r.Questions...)
	targets := map[string]bool{}
	for _, s := range r.Suggestions {
		orig, ok := ev.Target[s.TargetRef]
		if !ok {
			return nil, nil, fmt.Errorf("unknown target_ref %q", s.TargetRef)
		}
		if targets[s.TargetRef] {
			return nil, nil, fmt.Errorf("duplicate target %q", s.TargetRef)
		}
		targets[s.TargetRef] = true
		if err := boundedText("replacement", s.Replacement, MaxReplacementRunes); err != nil {
			return nil, nil, err
		}
		if err := boundedText("reason", s.Reason, MaxReasonRunes); err != nil {
			return nil, nil, err
		}
		if err := checkRefs("cv_refs", s.CVRefs, ev.CV); err != nil {
			return nil, nil, err
		}
		if len(s.CVRefs) == 0 {
			return nil, nil, fmt.Errorf("suggestion without cv_refs")
		}
		if err := checkRefs("job_refs", s.JobRefs, ev.Job); err != nil {
			// In master mode reject job refs even if the alias exists;
			// checkRefs already rejects unknown ones.
			if !masterMode {
				return nil, nil, err
			}
		}
		if masterMode && len(s.JobRefs) > 0 {
			return nil, nil, fmt.Errorf("master mode suggestion must not reference a job")
		}
		// Source binding: cited evidence must come from the target's own
		// item when bindings are known, so results cannot transfer
		// between employers/projects. Profile-level targets (item "")
		// may combine facts from several entries.
		if item, bound := ev.TargetItem[s.TargetRef]; bound && item != "" {
			for _, ref := range s.CVRefs {
				if src, ok := ev.CVItem[ref]; ok && src != item {
					return nil, nil, fmt.Errorf("cv_ref %q is from a different item than target %q", ref, s.TargetRef)
				}
			}
		}
		evidence := orig
		for _, ref := range s.CVRefs {
			evidence += " " + ev.CV[ref]
		}
		if claim := unsupportedClaim(s.Replacement, evidence); claim != "" {
			if strict {
				return nil, nil, fmt.Errorf("unsupported claim %q", claim)
			}
			questions = append(questions, Question{
				CVRef: s.CVRefs[0],
				Text:  fmt.Sprintf("Can you verify %q with a fact from your own experience? It is not in the cited CV evidence.", claim),
			})
			continue
		}
		applicable = append(applicable, s)
	}
	for _, q := range r.Questions {
		if _, ok := ev.CV[q.CVRef]; !ok {
			return nil, nil, fmt.Errorf("unknown cv_ref %q", q.CVRef)
		}
		if err := boundedText("question text", q.Text, MaxQuestionRunes); err != nil {
			return nil, nil, err
		}
	}
	for _, f := range r.Findings {
		if !f.Category.Valid() {
			return nil, nil, fmt.Errorf("unknown finding category %q", f.Category)
		}
		if _, ok := ev.CV[f.CVRef]; !ok {
			return nil, nil, fmt.Errorf("unknown cv_ref %q", f.CVRef)
		}
		if err := boundedText("finding text", f.Text, MaxFindingRunes); err != nil {
			return nil, nil, err
		}
	}
	return applicable, questions, nil
}

// quantity is one whole numeric quantity with its unit/scope marker.
// "40" and "40%" are different quantities; "3" and "30" are different;
// digits inside tool names (the 8 in n8n) are not quantities at all.
type quantity struct {
	value string // normalized decimal, no trailing zeros
	unit  string // "%", a following unit word, or ""
	raw   string
}

var quantityRe = regexp.MustCompile(`\d+(?:[.,]\d+)?`)

// unitWords are scope markers that make a quantity specific. A bare
// number only matches a bare number or the same unit in evidence.
var unitWords = map[string]bool{
	"%": true, "x": true, "ms": true, "s": true, "min": true, "h": true,
	"users": true, "customers": true, "requests": true, "workflows": true,
	"projects": true, "people": true, "engineers": true, "members": true,
	"days": true, "weeks": true, "months": true, "years": true,
	"usd": true, "vnd": true, "eur": true, "gb": true, "mb": true, "tb": true,
	"người": true, "dự": true, "tháng": true, "năm": true, "tuần": true, "ngày": true,
}

func quantities(text string) []quantity {
	var out []quantity
	for _, loc := range quantityRe.FindAllStringIndex(text, -1) {
		start, end := loc[0], loc[1]
		// Exclude digits glued to letters: n8n, EC2, B2B, v2.
		if start > 0 {
			if r, _ := utf8.DecodeLastRuneInString(text[:start]); unicode.IsLetter(r) {
				continue
			}
		}
		if end < len(text) {
			if r, _ := utf8.DecodeRuneInString(text[end:]); unicode.IsLetter(r) && r != '%' {
				// "40ms" keeps unit ms; "8n" style glue is a name.
				rest := text[end:]
				word := strings.FieldsFunc(rest, func(r rune) bool { return !unicode.IsLetter(r) })
				if len(word) == 0 || !unitWords[strings.ToLower(word[0])] {
					continue
				}
			}
		}
		raw := text[start:end]
		unit := ""
		rest := strings.TrimLeft(text[end:], " ")
		if strings.HasPrefix(rest, "%") {
			unit = "%"
		} else if fields := strings.FieldsFunc(rest, func(r rune) bool {
			return !unicode.IsLetter(r) && r != '%'
		}); len(fields) > 0 && unitWords[strings.ToLower(fields[0])] {
			unit = strings.ToLower(fields[0])
		}
		out = append(out, quantity{value: normalizeNumber(raw), unit: unit, raw: raw})
	}
	return out
}

func normalizeNumber(raw string) string {
	s := strings.Replace(raw, ",", ".", 1)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return s
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// techLexicon catches well-known tools/skills even in lowercase. It is a
// deterministic floor, not a complete skill detector: acronyms,
// CamelCase and mid-sentence proper nouns are caught generically below.
var techLexicon = map[string]bool{
	"aws": true, "azure": true, "gcp": true, "kubernetes": true, "docker": true,
	"terraform": true, "ansible": true, "jenkins": true, "python": true,
	"golang": true, "java": true, "javascript": true, "typescript": true,
	"react": true, "angular": true, "vue": true, "node": true, "sql": true,
	"postgresql": true, "mysql": true, "mongodb": true, "redis": true,
	"kafka": true, "spark": true, "hadoop": true, "linux": true,
	"n8n": true, "zapier": true, "salesforce": true, "sap": true,
	"figma": true, "photoshop": true, "excel": true, "tableau": true,
	"powerbi": true, "snowflake": true, "airflow": true, "graphql": true,
	"rust": true, "kotlin": true, "swift": true, "php": true, "ruby": true,
	"django": true, "flask": true, "spring": true, "laravel": true,
	"tensorflow": true, "pytorch": true, "scrum": true, "agile": true,
}

var wordRe = regexp.MustCompile(`[\p{L}][\p{L}\p{N}+#.-]*`)

// claimTokens returns tool/skill-like tokens: acronyms, CamelCase,
// letter+digit names (n8n), lexicon terms and mid-sentence proper
// nouns. Ordinary lowercase words and sentence-initial capitals pass.
func claimTokens(text string) []string {
	var out []string
	locs := wordRe.FindAllStringIndex(text, -1)
	for i, loc := range locs {
		tok := strings.Trim(text[loc[0]:loc[1]], ".-")
		if tok == "" {
			continue
		}
		lower := strings.ToLower(tok)
		sentenceStart := i == 0 || strings.ContainsAny(text[:loc[0]], ".!?\n") &&
			strings.TrimSpace(text[strings.LastIndexAny(text[:loc[0]], ".!?\n")+1:loc[0]]) == ""
		switch {
		case techLexicon[lower]:
			out = append(out, lower)
		case isAcronym(tok):
			out = append(out, lower)
		case hasLetterAndDigit(tok):
			out = append(out, lower)
		case isCamelCase(tok):
			out = append(out, lower)
		case !sentenceStart && startsUpper(tok):
			out = append(out, lower)
		}
	}
	return out
}

func isAcronym(tok string) bool {
	letters := 0
	for _, r := range tok {
		if unicode.IsLetter(r) {
			letters++
			if !unicode.IsUpper(r) {
				return false
			}
		}
	}
	return letters >= 2
}

func hasLetterAndDigit(tok string) bool {
	letter, digit := false, false
	for _, r := range tok {
		letter = letter || unicode.IsLetter(r)
		digit = digit || unicode.IsDigit(r)
	}
	return letter && digit
}

func isCamelCase(tok string) bool {
	seenLower := false
	for _, r := range tok {
		if unicode.IsLower(r) {
			seenLower = true
		}
		if seenLower && unicode.IsUpper(r) {
			return true
		}
	}
	return false
}

func startsUpper(tok string) bool {
	r, _ := utf8.DecodeRuneInString(tok)
	return unicode.IsUpper(r)
}

// unsupportedClaim returns the first quantity or tool/skill token in the
// replacement that cited CV evidence does not support, or "".
func unsupportedClaim(replacement, evidence string) string {
	supported := map[quantity]bool{}
	for _, q := range quantities(evidence) {
		supported[quantity{value: q.value, unit: q.unit}] = true
		// Evidence "3 workflows" also supports a bare "3" restatement,
		// but evidence "40" never supports "40%".
		if q.unit != "" && q.unit != "%" {
			supported[quantity{value: q.value}] = true
		}
	}
	for _, q := range quantities(replacement) {
		if !supported[quantity{value: q.value, unit: q.unit}] {
			return strings.TrimSpace(q.raw + q.unit)
		}
	}
	evidenceTokens := map[string]bool{}
	for _, tok := range claimTokens(evidence) {
		evidenceTokens[tok] = true
	}
	// Also accept any evidence word verbatim (e.g. a tool written in
	// lowercase in the CV but capitalized in the suggestion).
	for _, w := range wordRe.FindAllString(evidence, -1) {
		evidenceTokens[strings.ToLower(strings.Trim(w, ".-"))] = true
	}
	for _, tok := range claimTokens(replacement) {
		if !evidenceTokens[tok] {
			return tok
		}
	}
	return ""
}
