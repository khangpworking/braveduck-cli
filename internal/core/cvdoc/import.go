package cvdoc

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// ImportText turns existing CV text (extracted from an upload, or Markdown)
// into a draft document for review. It is deliberately conservative:
// headings become sections, bullets become bullets, and anything it cannot
// classify is preserved verbatim in a custom section. It never invents
// qualifications and does not promise perfect reconstruction.
func ImportText(text string) Document {
	doc := Blank()
	doc.Sections = nil
	var cur *Section
	seq := 0
	nextID := func(prefix string) string { seq++; return fmt.Sprintf("%s-%d", prefix, seq) }
	ensure := func() *Section {
		if cur == nil {
			doc.Sections = append(doc.Sections, Section{
				ID: nextID("section"), Type: "custom", Title: "Imported text", Visible: true, Items: []Item{},
			})
			cur = &doc.Sections[len(doc.Sections)-1]
		}
		return cur
	}
	addItem := func(title string) *Item {
		s := ensure()
		s.Items = append(s.Items, Item{ID: nextID("item"), Title: title, Visible: true, Bullets: []string{}})
		return &s.Items[len(s.Items)-1]
	}
	var item *Item
	var para []string
	flushPara := func() {
		if len(para) == 0 {
			return
		}
		text := strings.Join(para, " ")
		para = nil
		if item == nil {
			item = addItem("")
		}
		if item.Summary != "" {
			item.Summary += "\n"
		}
		item.Summary += text
	}
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "":
			flushPara()
		case strings.HasPrefix(line, "# ") && doc.Basics.Name == "":
			flushPara()
			doc.Basics.Name = strings.TrimSpace(strings.TrimPrefix(line, "# "))
		case strings.HasPrefix(line, "## "):
			flushPara()
			title := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			doc.Sections = append(doc.Sections, Section{
				ID: nextID("section"), Type: GuessSectionType(title), Title: title, Visible: true, Items: []Item{},
			})
			cur = &doc.Sections[len(doc.Sections)-1]
			item = nil
		case strings.HasPrefix(line, "### "):
			flushPara()
			item = addItem(strings.TrimSpace(strings.TrimPrefix(line, "### ")))
		case strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "• "):
			flushPara()
			if item == nil {
				item = addItem("")
			}
			item.Bullets = append(item.Bullets, strings.TrimSpace(line[strings.Index(line, " ")+1:]))
		default:
			para = append(para, line)
		}
	}
	flushPara()
	if len(doc.Sections) == 0 {
		doc.Sections = Blank().Sections
	}
	doc.Normalize()
	return doc
}

var sectionTypeHints = []struct {
	typ   string
	words []string
}{
	{"experience", []string{"experience", "kinh nghiệm", "work", "employment", "làm việc"}},
	{"education", []string{"education", "học vấn", "đào tạo"}},
	{"skills", []string{"skills", "kỹ năng", "competenc"}},
	{"projects", []string{"projects", "dự án"}},
	{"certifications", []string{"certificat", "chứng chỉ"}},
	{"languages", []string{"languages", "ngoại ngữ", "ngôn ngữ"}},
}

// GuessSectionType maps a heading to a section type, defaulting to custom.
func GuessSectionType(title string) string {
	lt := strings.ToLower(title)
	for _, h := range sectionTypeHints {
		for _, w := range h.words {
			if strings.Contains(lt, w) {
				return h.typ
			}
		}
	}
	return "custom"
}

// KeywordCheck is a local text comparison against a job description. It is
// a check, not a guarantee of hiring-system acceptance.
type KeywordCheck struct {
	Matched []string `json:"matched"`
	Missing []string `json:"missing"`
}

var wordRE = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}+#./-]*`)

// fold lower-cases and strips Vietnamese diacritics for comparison, so
// "kinh nghiệm" in a CV matches "kinh nghiem" in a posting and vice versa.
func fold(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if base, ok := diacriticBase[r]; ok {
			b.WriteRune(base)
		} else if unicode.Is(unicode.Mn, r) {
			continue
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var diacriticBase = map[rune]rune{}

func init() {
	groups := map[rune]string{
		'a': "àáảãạăằắẳẵặâầấẩẫậäå",
		'e': "èéẻẽẹêềếểễệë",
		'i': "ìíỉĩịï",
		'o': "òóỏõọôồốổỗộơờớởỡợö",
		'u': "ùúủũụưừứửữựü",
		'y': "ỳýỷỹỵ",
		'd': "đ",
		'n': "ñ",
		'c': "ç",
	}
	for base, chars := range groups {
		for _, r := range chars {
			diacriticBase[r] = base
		}
	}
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "you": true, "your": true,
	"are": true, "will": true, "this": true, "that": true, "have": true, "from": true,
	"our": true, "all": true, "can": true, "who": true, "job": true, "work": true,
	"va": true, "cua": true, "cho": true, "cac": true, "trong": true, "voi": true,
	"duoc": true, "mot": true, "nhung": true, "khi": true, "theo": true, "tai": true,
	"nam": true, "kinh": true, "nghiem": true, "yeu": true, "cau": true,
}

// Keywords extracts candidate terms (single words and bigrams, by
// frequency) from a job description and splits them by presence in the CV.
func Keywords(cvText, jobText string) KeywordCheck {
	cv := fold(cvText)
	freq := map[string]int{}
	var order []string
	words := wordRE.FindAllString(fold(jobText), -1)
	keep := func(w string) bool {
		return len([]rune(w)) >= 3 && !stopWords[w]
	}
	for i, w := range words {
		if keep(w) {
			if freq[w] == 0 {
				order = append(order, w)
			}
			freq[w]++
		}
		if i+1 < len(words) && keep(w) && keep(words[i+1]) {
			bi := w + " " + words[i+1]
			if freq[bi] == 0 {
				order = append(order, bi)
			}
			freq[bi]++
		}
	}
	// Rank: repeated terms first, bigrams preferred at equal frequency.
	for i := 0; i < len(order); i++ {
		for j := i + 1; j < len(order); j++ {
			a, b := order[i], order[j]
			if freq[b] > freq[a] || (freq[b] == freq[a] && strings.Contains(b, " ") && !strings.Contains(a, " ")) {
				order[i], order[j] = b, a
			}
		}
	}
	out := KeywordCheck{Matched: []string{}, Missing: []string{}}
	seen := map[string]bool{}
	for _, term := range order {
		if len(out.Matched)+len(out.Missing) >= 40 {
			break
		}
		// Skip a single word already covered by a listed bigram.
		covered := false
		for s := range seen {
			if strings.Contains(s, " ") && (strings.HasPrefix(s, term+" ") || strings.HasSuffix(s, " "+term)) {
				covered = true
			}
		}
		if covered && !strings.Contains(cv, term) {
			continue
		}
		seen[term] = true
		if strings.Contains(cv, term) {
			out.Matched = append(out.Matched, term)
		} else {
			out.Missing = append(out.Missing, term)
		}
	}
	return out
}
