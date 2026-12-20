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
	_, err := partition(r, ev, masterMode, true)
	return err
}

// Partitioned is a structurally valid result after claim checks:
// applicable suggestions, clarification questions (including suggestions
// routed there for unsupported claims) and requirements whose status was
// verified or downgraded to unverified for human review.
type Partitioned struct {
	Applicable   []Suggestion
	Questions    []Question
	Requirements []Requirement
	// Warnings are deterministic local findings about the result itself
	// (for example identical summary and bullet suggestions). They never
	// block applying; the reviewer decides which copy to keep.
	Warnings []Finding
}

// PartitionSuggestions splits a structurally valid result into
// applicable suggestions and clarification questions. A suggestion whose
// claim is not supported by cited CV evidence is not applicable: it is
// routed to a question the user can answer with a verified fact, never
// offered as a one-click edit. Structural problems reject the unit.
func PartitionSuggestions(r Result, ev Evidence, masterMode bool) (applicable []Suggestion, questions []Question, err error) {
	part, err := partition(r, ev, masterMode, false)
	return part.Applicable, part.Questions, err
}

// PartitionResult is PartitionSuggestions plus the verified/downgraded
// requirement list. A requirement the model marked supported without
// concrete cited evidence is downgraded to unverified (never silently
// kept), and a clarification question is added for human review. This
// is a deterministic grounding floor, not general semantic verification:
// token overlap cannot prove a skill, and its absence only proves the
// cited text does not mention the concrete term.
func PartitionResult(r Result, ev Evidence, masterMode bool) (Partitioned, error) {
	return partition(r, ev, masterMode, false)
}

func partition(r Result, ev Evidence, masterMode, strict bool) (Partitioned, error) {
	if r.SchemaVersion != SchemaVersion {
		return Partitioned{}, fmt.Errorf("schema_version %d", r.SchemaVersion)
	}
	if r.Requirements == nil || r.Suggestions == nil || r.Questions == nil || r.Findings == nil {
		return Partitioned{}, fmt.Errorf("all arrays are required")
	}
	if len(r.Requirements) > MaxRequirements || len(r.Suggestions) > MaxSuggestions ||
		len(r.Questions) > MaxQuestions || len(r.Findings) > MaxFindings {
		return Partitioned{}, fmt.Errorf("result exceeds bounds")
	}
	if masterMode && len(r.Requirements) > 0 {
		return Partitioned{}, fmt.Errorf("master mode has no requirements")
	}
	questions := append([]Question{}, r.Questions...)
	requirements := make([]Requirement, 0, len(r.Requirements))
	for _, req := range r.Requirements {
		excerpt, ok := ev.Job[req.JobRef]
		if !ok {
			return Partitioned{}, fmt.Errorf("unknown job_ref %q", req.JobRef)
		}
		if req.Priority != "required" && req.Priority != "preferred" {
			return Partitioned{}, fmt.Errorf("bad priority %q", req.Priority)
		}
		if err := checkRefs("cv_refs", req.CVRefs, ev.CV); err != nil {
			return Partitioned{}, err
		}
		switch req.Status {
		case "supported":
			if len(req.CVRefs) == 0 {
				return Partitioned{}, fmt.Errorf("supported requirement without cv_refs")
			}
			// Concrete required skills must actually appear in the cited
			// CV text: "AWS" supported only by "Built 3 workflows" is a
			// false match. With no concrete term to check, the match is
			// uncertain and belongs to human review, not "supported".
			if missing := ungroundedRequirement(excerpt, req.CVRefs, ev); missing != "" {
				if strict {
					return Partitioned{}, fmt.Errorf("requirement %q marked supported without concrete evidence (%s)", req.JobRef, missing)
				}
				questions = append(questions, Question{
					CVRef: req.CVRefs[0],
					Text:  fmt.Sprintf("The job asks for %q, but the cited CV text does not concretely show it (%s). Can you point to verified experience, or should this stay unverified?", excerpt, missing),
				})
				req.Status = "unverified"
				req.CVRefs = []string{}
			}
		case "unverified":
			if len(req.CVRefs) != 0 {
				return Partitioned{}, fmt.Errorf("unverified requirement with cv_refs")
			}
		default:
			return Partitioned{}, fmt.Errorf("bad status %q", req.Status)
		}
		requirements = append(requirements, req)
	}
	var applicable []Suggestion
	targets := map[string]bool{}
	for _, s := range r.Suggestions {
		orig, ok := ev.Target[s.TargetRef]
		if !ok {
			return Partitioned{}, fmt.Errorf("unknown target_ref %q", s.TargetRef)
		}
		if targets[s.TargetRef] {
			return Partitioned{}, fmt.Errorf("duplicate target %q", s.TargetRef)
		}
		targets[s.TargetRef] = true
		if err := boundedText("replacement", s.Replacement, MaxReplacementRunes); err != nil {
			return Partitioned{}, err
		}
		if err := boundedText("reason", s.Reason, MaxReasonRunes); err != nil {
			return Partitioned{}, err
		}
		if err := checkRefs("cv_refs", s.CVRefs, ev.CV); err != nil {
			return Partitioned{}, err
		}
		if len(s.CVRefs) == 0 {
			return Partitioned{}, fmt.Errorf("suggestion without cv_refs")
		}
		// job_refs is always required as an array, master included:
		// missing/null must not bypass the master check. In master mode
		// only [] is valid, even if the alias exists in the map.
		if err := checkRefs("job_refs", s.JobRefs, ev.Job); err != nil {
			return Partitioned{}, err
		}
		if masterMode && len(s.JobRefs) > 0 {
			return Partitioned{}, fmt.Errorf("master mode suggestion must not reference a job")
		}
		// Source binding: a target bound to item A may cite only facts
		// with a verified source entry for A. A cited fact with no
		// CVItem entry is unbound metadata and fails, so results cannot
		// transfer between employers/projects. A target explicitly
		// bound to "" is the permitted cross-item summary: any verified
		// source item may be cited, but the entry must exist.
		if item, bound := ev.TargetItem[s.TargetRef]; bound {
			for _, ref := range s.CVRefs {
				src, ok := ev.CVItem[ref]
				if !ok {
					return Partitioned{}, fmt.Errorf("cv_ref %q has no verified source binding for target %q", ref, s.TargetRef)
				}
				if item != "" && src != item {
					return Partitioned{}, fmt.Errorf("cv_ref %q is from a different item than target %q", ref, s.TargetRef)
				}
			}
		} else if ev.RequireBindings {
			return Partitioned{}, fmt.Errorf("target %q has no source binding metadata", s.TargetRef)
		}
		evidence := orig
		for _, ref := range s.CVRefs {
			evidence += " " + ev.CV[ref]
		}
		if claim := unsupportedClaim(s.Replacement, evidence); claim != "" {
			if strict {
				return Partitioned{}, fmt.Errorf("unsupported claim %q", claim)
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
			return Partitioned{}, fmt.Errorf("unknown cv_ref %q", q.CVRef)
		}
		if err := boundedText("question text", q.Text, MaxQuestionRunes); err != nil {
			return Partitioned{}, err
		}
	}
	for _, f := range r.Findings {
		if !f.Category.Valid() {
			return Partitioned{}, fmt.Errorf("unknown finding category %q", f.Category)
		}
		if _, ok := ev.CV[f.CVRef]; !ok {
			return Partitioned{}, fmt.Errorf("unknown cv_ref %q", f.CVRef)
		}
		if err := boundedText("finding text", f.Text, MaxFindingRunes); err != nil {
			return Partitioned{}, err
		}
	}
	// Duplicate-content warning: identical replacement text proposed for
	// two different targets (seen live: summary and bullet suggestions
	// word-for-word identical). Warn so the reviewer keeps only one copy;
	// suggestions stay applicable and unselected by default.
	var warnings []Finding
	seenReplacement := map[string]string{}
	for _, s := range applicable {
		norm := strings.TrimRight(normalizeText(s.Replacement), " .!?")
		if norm == "" {
			continue
		}
		if first, dup := seenReplacement[norm]; dup {
			warnings = append(warnings, Finding{
				Category: FindingRepeatedBullet,
				CVRef:    s.CVRefs[0],
				Text:     fmt.Sprintf("Duplicate suggestion: targets %s and %s propose identical text. Accepting both would repeat the same content (for example in summary and a bullet); keep only one.", first, s.TargetRef),
			})
		} else {
			seenReplacement[norm] = s.TargetRef
		}
	}
	if applicable == nil {
		applicable = []Suggestion{}
	}
	if questions == nil {
		questions = []Question{}
	}
	return Partitioned{Applicable: applicable, Questions: questions, Requirements: requirements, Warnings: warnings}, nil
}

// ungroundedRequirement returns why a "supported" requirement is not
// concretely grounded in its cited CV text, or "" when every concrete
// term in the job excerpt appears in the cited text. It deliberately
// does not claim semantic verification: a requirement with no concrete
// term (for example "teamwork") is uncertain and reported as such.
func ungroundedRequirement(excerpt string, cvRefs []string, ev Evidence) string {
	// A capitalized introductory phrase after a field label is not a
	// skill. Preserve the case of every other word, including products
	// outside the lexicon that follow the colon directly.
	if label, body, ok := strings.Cut(excerpt, ":"); ok {
		switch strings.ToLower(strings.TrimSpace(label)) {
		case "required", "preferred", "requirements", "must have", "nice to have", "bắt buộc", "ưu tiên", "yêu cầu":
			body = strings.TrimSpace(body)
			for _, prefix := range []string{"Experience ", "Kinh nghiệm "} {
				if strings.HasPrefix(body, prefix) {
					excerpt = label + ": " + strings.ToLower(prefix) + body[len(prefix):]
					break
				}
			}
		}
	}
	terms := claimTokens(excerpt)
	if len(terms) == 0 {
		return "no concrete term to verify"
	}
	cited := map[string]bool{}
	for _, ref := range cvRefs {
		for _, w := range wordRe.FindAllString(ev.CV[ref], -1) {
			cited[strings.ToLower(strings.Trim(w, ".-"))] = true
		}
	}
	for _, term := range terms {
		if !cited[term] {
			return fmt.Sprintf("%q not in cited CV text", term)
		}
	}
	return ""
}

// quantity is one whole numeric quantity with everything that makes it
// specific: unit/scope marker, currency, multiplier and money context.
// "40" and "40%" differ; "3 workflows" never supports "$3 million" (the
// currency, multiplier and saving context are all new); digits inside
// tool names (the 8 in n8n) are not quantities at all.
type quantity struct {
	value      string // normalized decimal, no trailing zeros
	unit       string // "%", a following unit word, or ""
	currency   string // normalized: usd, eur, gbp, vnd, or ""
	multiplier string // thousand, million, billion, or ""
	context    string // money context category, or ""
	raw        string
}

var quantityRe = regexp.MustCompile(`\d+(?:[.,]\d+)?`)

// unitWords are scope markers that make a quantity specific. A bare
// number only matches a bare number or the same unit in evidence.
var unitWords = map[string]bool{
	"%": true, "x": true, "ms": true, "s": true, "min": true, "h": true,
	"users": true, "customers": true, "requests": true, "workflows": true,
	"projects": true, "people": true, "engineers": true, "members": true,
	"days": true, "weeks": true, "months": true, "years": true,
	"gb": true, "mb": true, "tb": true,
	"người": true, "dự": true, "tháng": true, "năm": true, "tuần": true, "ngày": true,
}

// currencyWords normalize currency words/symbols to one code, so "$3
// million" and "3 million USD" are the same claim but "3 million EUR"
// is not. A count is never a currency amount.
var currencyWords = map[string]string{
	"$": "usd", "usd": "usd", "dollar": "usd", "dollars": "usd",
	"€": "eur", "eur": "eur", "euro": "eur", "euros": "eur",
	"£": "gbp", "gbp": "gbp",
	"₫": "vnd", "đ": "vnd", "vnd": "vnd", "đồng": "vnd",
}

// multiplierWords normalize scale words EN/VI. The multiplier is part
// of the claim: "3" never supports "3 million" or "3 triệu".
var multiplierWords = map[string]string{
	"thousand": "thousand", "nghìn": "thousand", "ngàn": "thousand",
	"million": "million", "triệu": "million",
	"billion": "billion", "tỷ": "billion", "tỉ": "billion",
}

// moneyContextWords categorize what a money amount is about, from the
// words before it in the same sentence. A budget amount is not a
// saving; "saved $3 million" needs saving evidence, not any $3 million.
var moneyContextWords = map[string]string{
	"saved": "saving", "save": "saving", "saving": "saving", "savings": "saving",
	"reduced": "saving", "reduce": "saving", "cut": "saving", "lowered": "saving",
	"tiết": "saving", "giảm": "saving",
	"revenue": "revenue", "earned": "revenue", "sales": "revenue",
	"doanh": "revenue", "thu": "revenue",
	"budget": "cost", "cost": "cost", "costs": "cost", "spent": "cost",
	"chi": "cost", "phí": "cost", "ngân": "cost", "sách": "cost",
	"salary": "pay", "lương": "pay",
}

func moneyContext(text string, start int) string {
	sentence := text[:start]
	if i := strings.LastIndexAny(sentence, ".!?\n"); i >= 0 {
		sentence = sentence[i+1:]
	}
	words := wordRe.FindAllString(strings.ToLower(sentence), -1)
	// Nearest preceding category wins.
	for i := len(words) - 1; i >= 0; i-- {
		if cat, ok := moneyContextWords[words[i]]; ok {
			return cat
		}
	}
	return ""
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
				if len(word) == 0 || (!unitWords[strings.ToLower(word[0])] &&
					currencyWords[strings.ToLower(word[0])] == "" &&
					multiplierWords[strings.ToLower(word[0])] == "") {
					continue
				}
			}
		}
		raw := text[start:end]
		q := quantity{value: normalizeNumber(raw), raw: raw}
		// Currency symbol/word immediately before: "$3", "USD 3".
		before := strings.TrimRight(text[:start], " ")
		if before != "" {
			if r, _ := utf8.DecodeLastRuneInString(before); currencyWords[string(r)] != "" {
				q.currency = currencyWords[string(r)]
			} else if fields := wordRe.FindAllString(before, -1); len(fields) > 0 {
				if c := currencyWords[strings.ToLower(fields[len(fields)-1])]; c != "" {
					q.currency = c
				}
			}
		}
		// Following words: [multiplier] [currency] or [unit], in any
		// order the writer chose ("3 million USD", "3 triệu đồng",
		// "3 USD million" is not idiomatic but still binds together).
		rest := strings.TrimLeft(text[end:], " ")
		if strings.HasPrefix(rest, "%") {
			q.unit = "%"
		} else {
			fields := strings.FieldsFunc(rest, func(r rune) bool {
				return !unicode.IsLetter(r) && r != '%'
			})
			for i, f := range fields {
				if i >= 3 {
					break
				}
				lower := strings.ToLower(f)
				switch {
				case q.multiplier == "" && multiplierWords[lower] != "":
					q.multiplier = multiplierWords[lower]
				case q.currency == "" && currencyWords[lower] != "":
					q.currency = currencyWords[lower]
				case q.unit == "" && unitWords[lower]:
					q.unit = lower
				default:
					// First unrelated word ends the quantity phrase,
					// unless nothing bound yet and it is that word.
					if q.multiplier == "" && q.currency == "" && q.unit == "" {
						// bare number; stop scanning
					}
					i = len(fields) // break outer via flag below
					fields = nil
				}
				if fields == nil {
					break
				}
			}
			// Currency symbol right after the number: "3$".
			if q.currency == "" && rest != "" {
				if r, _ := utf8.DecodeRuneInString(rest); currencyWords[string(r)] != "" {
					q.currency = currencyWords[string(r)]
				}
			}
		}
		if q.currency != "" {
			q.context = moneyContext(text, start)
		}
		out = append(out, q)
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
		key := quantity{value: q.value, unit: q.unit, currency: q.currency,
			multiplier: q.multiplier, context: q.context}
		supported[key] = true
		// A money amount restated without its context word ("$3
		// million" for "saved $3 million") is the same amount; the
		// reverse is not: generic evidence never supports a saving,
		// revenue or cost claim.
		if q.currency != "" && q.context != "" {
			key.context = ""
			supported[key] = true
		}
		// Evidence "3 workflows" also supports a bare "3" restatement,
		// but evidence "40" never supports "40%", and a count never
		// supports a currency/multiplier amount.
		if q.unit != "" && q.unit != "%" && q.currency == "" && q.multiplier == "" {
			supported[quantity{value: q.value}] = true
		}
	}
	for _, q := range quantities(replacement) {
		key := quantity{value: q.value, unit: q.unit, currency: q.currency,
			multiplier: q.multiplier, context: q.context}
		if !supported[key] {
			claim := q.raw
			if q.currency != "" {
				claim += " " + q.currency
			}
			if q.multiplier != "" {
				claim += " " + q.multiplier
			}
			if q.unit != "" {
				claim += q.unit
			}
			if q.context != "" {
				claim += " (" + q.context + ")"
			}
			return strings.TrimSpace(claim)
		}
	}
	// Leadership/ownership assertions need leadership evidence: a CV
	// that says "supported" never supports "led a team" (T04).
	if claim := leadershipClaim(replacement, evidence); claim != "" {
		return claim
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
		// Currency words are quantity syntax, already checked above:
		// "3 million USD" restating a saved amount is not a new
		// skill claim.
		if currencyWords[tok] != "" {
			continue
		}
		if !evidenceTokens[tok] {
			return tok
		}
	}
	return ""
}

// leadershipWords are ownership assertions that must be evidenced, not
// inferred from participation. EN and VI forms.
var leadershipWords = map[string]bool{
	"led": true, "lead": true, "leading": true, "managed": true,
	"manage": true, "directed": true, "owned": true, "headed": true,
	"supervised": true, "mentored": true,
	"lãnh": true, "quản": true,
}

func leadershipClaim(replacement, evidence string) string {
	evidenceWords := map[string]bool{}
	for _, w := range wordRe.FindAllString(strings.ToLower(evidence), -1) {
		evidenceWords[w] = true
	}
	for _, w := range wordRe.FindAllString(strings.ToLower(replacement), -1) {
		if leadershipWords[w] && !evidenceWords[w] {
			return w
		}
	}
	return ""
}
