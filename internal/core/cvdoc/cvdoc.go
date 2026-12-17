// Package cvdoc is the structured CV document: one validated schema with
// stable item IDs, ordered sections and allowlisted presentation settings,
// plus its Markdown and print-HTML renderings. It is pure logic — no I/O.
//
// The schema is original to braveduck. Reactive Resume (MIT) was inspected
// as a reference for section shapes, but its packages are private workspace
// modules, so nothing is copied; see openspec/changes/cv-builder.
package cvdoc

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

// SchemaVersion is the only structured-document version this build reads.
const SchemaVersion = 1

// RendererRevision is frozen into committed snapshots so a reviewed PDF can
// be reproduced (or its difference explained) later.
const RendererRevision = "cvdoc-2"

// Bounds. The document JSON is also capped by the HTTP payload limit.
const (
	MaxSections     = 30
	MaxItems        = 200 // per section
	MaxBullets      = 50  // per item
	MaxFieldRunes   = 4000
	MaxSummaryRunes = 8000
	MaxDocRunes     = 100_000
)

// Basics is the contact header.
type Basics struct {
	Name     string `json:"name"`
	Headline string `json:"headline"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	Location string `json:"location"`
	Website  string `json:"website"`
	Summary  string `json:"summary"`
}

// Item is one entry in a section (a job, a degree, a skill group, …).
type Item struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Subtitle string   `json:"subtitle"`
	Location string   `json:"location"`
	Start    string   `json:"start"` // free-form "2021-03" / "Mar 2021"; may be empty
	End      string   `json:"end"`
	Current  bool     `json:"current"`
	URL      string   `json:"url"`
	Summary  string   `json:"summary"`
	Bullets  []string `json:"bullets"`
	Visible  bool     `json:"visible"`
}

// Section is an ordered, optionally hidden group of items.
type Section struct {
	ID      string `json:"id"`
	Type    string `json:"type"` // experience|education|skills|projects|certifications|languages|custom
	Title   string `json:"title"`
	Visible bool   `json:"visible"`
	Items   []Item `json:"items"`
}

// Presentation holds the allowlisted layout settings. No raw CSS, ever.
type Presentation struct {
	Template string  `json:"template"`  // classic|compact|columns
	Font     string  `json:"font"`      // sans|serif|mono
	FontSize float64 `json:"font_size"` // pt, 9–13
	Spacing  float64 `json:"spacing"`   // line-height factor, 1.1–1.8
	Margin   float64 `json:"margin"`    // mm, 10–25
	Accent   string  `json:"accent"`    // #rrggbb
}

// Document is one structured CV.
type Document struct {
	SchemaVersion int          `json:"schema_version"`
	Basics        Basics       `json:"basics"`
	Sections      []Section    `json:"sections"`
	Presentation  Presentation `json:"presentation"`
}

var (
	sectionTypes = map[string]bool{
		"experience": true, "education": true, "skills": true, "projects": true,
		"certifications": true, "languages": true, "custom": true,
	}
	templates = map[string]bool{"classic": true, "compact": true, "columns": true}
	fonts     = map[string]bool{"sans": true, "serif": true, "mono": true}
	accentRE  = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	idRE      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// DefaultPresentation is what a new document starts with.
func DefaultPresentation() Presentation {
	return Presentation{Template: "classic", Font: "sans", FontSize: 10.5, Spacing: 1.45, Margin: 16, Accent: "#1f5fa8"}
}

// Blank returns an empty document with the standard sections.
func Blank() Document {
	mk := func(id, typ, title string) Section {
		return Section{ID: id, Type: typ, Title: title, Visible: true, Items: []Item{}}
	}
	return Document{
		SchemaVersion: SchemaVersion,
		Sections: []Section{
			mk("experience", "experience", "Experience"),
			mk("education", "education", "Education"),
			mk("skills", "skills", "Skills"),
			mk("projects", "projects", "Projects"),
			mk("certifications", "certifications", "Certifications"),
			mk("languages", "languages", "Languages"),
		},
		Presentation: DefaultPresentation(),
	}
}

func checkField(name, v string, max int) error {
	if utf8.RuneCountInString(v) > max {
		return fmt.Errorf("%s is over %d characters", name, max)
	}
	if strings.ContainsRune(v, '\x00') {
		return fmt.Errorf("%s contains a NUL byte", name)
	}
	return nil
}

func safeURL(u string) bool {
	if u == "" {
		return true
	}
	lu := strings.ToLower(u)
	return strings.HasPrefix(lu, "https://") || strings.HasPrefix(lu, "http://") || strings.HasPrefix(lu, "mailto:")
}

// Validate rejects anything outside the schema bounds. It never mutates.
func (d Document) Validate() error {
	if d.SchemaVersion != SchemaVersion {
		return fmt.Errorf("unsupported CV schema version %d (this braveduck reads version %d)", d.SchemaVersion, SchemaVersion)
	}
	b := d.Basics
	for _, f := range []struct {
		name, v string
		max     int
	}{
		{"name", b.Name, 200}, {"headline", b.Headline, 300}, {"email", b.Email, 200},
		{"phone", b.Phone, 60}, {"location", b.Location, 200}, {"website", b.Website, 500},
		{"summary", b.Summary, MaxSummaryRunes},
	} {
		if err := checkField(f.name, f.v, f.max); err != nil {
			return err
		}
	}
	if !safeURL(b.Website) {
		return fmt.Errorf("website must start with http://, https:// or mailto:")
	}
	if len(d.Sections) > MaxSections {
		return fmt.Errorf("at most %d sections", MaxSections)
	}
	seen := map[string]bool{}
	total := utf8.RuneCountInString(b.Name + b.Summary)
	for _, s := range d.Sections {
		if !idRE.MatchString(s.ID) || seen[s.ID] {
			return fmt.Errorf("section id %q is missing, invalid or duplicated", s.ID)
		}
		seen[s.ID] = true
		if !sectionTypes[s.Type] {
			return fmt.Errorf("unknown section type %q", s.Type)
		}
		if err := checkField("section title", s.Title, 200); err != nil {
			return err
		}
		if len(s.Items) > MaxItems {
			return fmt.Errorf("section %q has over %d items", s.Title, MaxItems)
		}
		for _, it := range s.Items {
			if !idRE.MatchString(it.ID) || seen[it.ID] {
				return fmt.Errorf("item id %q is missing, invalid or duplicated", it.ID)
			}
			seen[it.ID] = true
			for _, f := range []struct {
				name, v string
				max     int
			}{
				{"title", it.Title, 300}, {"subtitle", it.Subtitle, 300},
				{"location", it.Location, 200}, {"start", it.Start, 40}, {"end", it.End, 40},
				{"url", it.URL, 500}, {"summary", it.Summary, MaxSummaryRunes},
			} {
				if err := checkField(f.name, f.v, f.max); err != nil {
					return err
				}
				total += utf8.RuneCountInString(f.v)
			}
			if !safeURL(it.URL) {
				return fmt.Errorf("item link must start with http://, https:// or mailto:")
			}
			if len(it.Bullets) > MaxBullets {
				return fmt.Errorf("an item has over %d bullets", MaxBullets)
			}
			for _, bl := range it.Bullets {
				if err := checkField("bullet", bl, MaxFieldRunes); err != nil {
					return err
				}
				total += utf8.RuneCountInString(bl)
			}
		}
	}
	if total > MaxDocRunes {
		return fmt.Errorf("the CV is over %d characters", MaxDocRunes)
	}
	p := d.Presentation
	if !templates[p.Template] {
		return fmt.Errorf("unknown template %q", p.Template)
	}
	if !fonts[p.Font] {
		return fmt.Errorf("unknown font %q", p.Font)
	}
	if p.FontSize < 9 || p.FontSize > 13 || p.Spacing < 1.1 || p.Spacing > 1.8 || p.Margin < 10 || p.Margin > 25 {
		return fmt.Errorf("font size, spacing or margin is out of range")
	}
	if !accentRE.MatchString(p.Accent) {
		return fmt.Errorf("accent must be a #rrggbb colour")
	}
	return nil
}

// Normalize fills nil slices so JSON round-trips are stable.
func (d *Document) Normalize() {
	if d.Sections == nil {
		d.Sections = []Section{}
	}
	for i := range d.Sections {
		if d.Sections[i].Items == nil {
			d.Sections[i].Items = []Item{}
		}
		for j := range d.Sections[i].Items {
			if d.Sections[i].Items[j].Bullets == nil {
				d.Sections[i].Items[j].Bullets = []string{}
			}
		}
	}
}

func dateRange(it Item) string {
	switch {
	case it.Start != "" && it.Current:
		return it.Start + " – Present"
	case it.Start != "" && it.End != "":
		return it.Start + " – " + it.End
	case it.Start != "":
		return it.Start
	case it.Current:
		return "Present"
	default:
		return it.End
	}
}

func contactLine(b Basics) []string {
	var out []string
	for _, v := range []string{b.Email, b.Phone, b.Location, b.Website} {
		if strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}

// Markdown renders the document as readable Markdown (the compatibility
// companion stored beside every structured version).
func (d Document) Markdown() string {
	var b strings.Builder
	name := strings.TrimSpace(d.Basics.Name)
	if name == "" {
		name = "CV"
	}
	b.WriteString("# " + name + "\n\n")
	if h := strings.TrimSpace(d.Basics.Headline); h != "" {
		b.WriteString("**" + h + "**\n\n")
	}
	if c := contactLine(d.Basics); len(c) > 0 {
		b.WriteString(strings.Join(c, " · ") + "\n\n")
	}
	if s := strings.TrimSpace(d.Basics.Summary); s != "" {
		b.WriteString(s + "\n\n")
	}
	for _, s := range d.Sections {
		if !s.Visible {
			continue
		}
		var items []Item
		for _, it := range s.Items {
			if it.Visible {
				items = append(items, it)
			}
		}
		if len(items) == 0 {
			continue
		}
		b.WriteString("## " + s.Title + "\n\n")
		for _, it := range items {
			head := strings.TrimSpace(it.Title)
			if it.Subtitle != "" {
				if head != "" {
					head += " — "
				}
				head += it.Subtitle
			}
			if head != "" {
				b.WriteString("### " + head + "\n\n")
			}
			var meta []string
			if dr := dateRange(it); dr != "" {
				meta = append(meta, dr)
			}
			if it.Location != "" {
				meta = append(meta, it.Location)
			}
			if it.URL != "" {
				meta = append(meta, it.URL)
			}
			if len(meta) > 0 {
				b.WriteString(strings.Join(meta, " · ") + "\n\n")
			}
			if sum := strings.TrimSpace(it.Summary); sum != "" {
				b.WriteString(sum + "\n\n")
			}
			for _, bl := range it.Bullets {
				if strings.TrimSpace(bl) != "" {
					b.WriteString("- " + strings.TrimSpace(bl) + "\n")
				}
			}
			b.WriteString("\n")
		}
	}
	return strings.TrimSpace(b.String()) + "\n"
}

// PlainText is the document's text in reading order (keyword checks, and
// what a text extractor should see).
func (d Document) PlainText() string {
	var parts []string
	b := d.Basics
	parts = append(parts, b.Name, b.Headline, strings.Join(contactLine(b), " "), b.Summary)
	for _, s := range d.Sections {
		if !s.Visible {
			continue
		}
		parts = append(parts, s.Title)
		for _, it := range s.Items {
			if !it.Visible {
				continue
			}
			parts = append(parts, it.Title, it.Subtitle, it.Location, dateRange(it), it.Summary)
			parts = append(parts, it.Bullets...)
		}
	}
	return strings.Join(parts, "\n")
}

// fontStacks lead with the bundled Noto subsets (fonts.go); system fonts
// are only a fallback for glyphs outside the subset.
var fontStacks = map[string]string{
	"sans":  "'BraveDuck Noto Sans','DejaVu Sans','Noto Sans',Arial,sans-serif",
	"serif": "'BraveDuck Noto Serif','DejaVu Serif','Noto Serif',Georgia,serif",
	"mono":  "'BraveDuck Noto Sans Mono','DejaVu Sans Mono',monospace",
}

func esc(s string) string { return html.EscapeString(s) }

func linkHTML(u, label string) string {
	if u == "" || !safeURL(u) {
		return esc(label)
	}
	return `<a href="` + esc(u) + `">` + esc(label) + `</a>`
}

// HTML renders a complete, self-contained print document (A4). All user
// text is escaped; links are http(s)/mailto only; there are no external
// resources, scripts or raw user CSS. This is the single rendering path
// for preview, download, CLI and assisted apply.
func (d Document) HTML() string {
	p := d.Presentation
	var body strings.Builder
	b := d.Basics
	name := strings.TrimSpace(b.Name)
	if name == "" {
		name = "CV"
	}
	body.WriteString("<header><h1>" + esc(name) + "</h1>")
	if b.Headline != "" {
		body.WriteString(`<p class="headline">` + esc(b.Headline) + "</p>")
	}
	if c := contactLine(b); len(c) > 0 {
		var parts []string
		for _, v := range c {
			if v == b.Website && b.Website != "" {
				parts = append(parts, linkHTML(b.Website, v))
			} else if v == b.Email && b.Email != "" {
				parts = append(parts, linkHTML("mailto:"+b.Email, v))
			} else {
				parts = append(parts, esc(v))
			}
		}
		body.WriteString(`<p class="contact">` + strings.Join(parts, " · ") + "</p>")
	}
	body.WriteString("</header>")
	if strings.TrimSpace(b.Summary) != "" {
		body.WriteString(`<p class="summary">` + esc(b.Summary) + "</p>")
	}

	sectionHTML := func(s Section) string {
		var items []Item
		for _, it := range s.Items {
			if it.Visible {
				items = append(items, it)
			}
		}
		if !s.Visible || len(items) == 0 {
			return ""
		}
		var sb strings.Builder
		sb.WriteString("<section><h2>" + esc(s.Title) + "</h2>")
		for _, it := range items {
			sb.WriteString(`<article class="item">`)
			head := esc(it.Title)
			if it.Subtitle != "" {
				if head != "" {
					head += " — "
				}
				head += `<span class="sub">` + esc(it.Subtitle) + "</span>"
			}
			if head != "" {
				sb.WriteString("<h3>" + head + "</h3>")
			}
			var meta []string
			if dr := dateRange(it); dr != "" {
				meta = append(meta, esc(dr))
			}
			if it.Location != "" {
				meta = append(meta, esc(it.Location))
			}
			if it.URL != "" {
				meta = append(meta, linkHTML(it.URL, it.URL))
			}
			if len(meta) > 0 {
				sb.WriteString(`<p class="meta">` + strings.Join(meta, " · ") + "</p>")
			}
			if strings.TrimSpace(it.Summary) != "" {
				sb.WriteString("<p>" + esc(it.Summary) + "</p>")
			}
			var bullets []string
			for _, bl := range it.Bullets {
				if strings.TrimSpace(bl) != "" {
					bullets = append(bullets, "<li>"+esc(strings.TrimSpace(bl))+"</li>")
				}
			}
			if len(bullets) > 0 {
				sb.WriteString("<ul>" + strings.Join(bullets, "") + "</ul>")
			}
			sb.WriteString("</article>")
		}
		sb.WriteString("</section>")
		return sb.String()
	}

	if p.Template == "columns" {
		// Sidebar: skills/languages/certifications/custom; main: the rest,
		// each keeping the user's ordering within its column.
		var side, main strings.Builder
		for _, s := range d.Sections {
			switch s.Type {
			case "skills", "languages", "certifications":
				side.WriteString(sectionHTML(s))
			default:
				main.WriteString(sectionHTML(s))
			}
		}
		body.WriteString(`<div class="cols"><div class="side">` + side.String() + `</div><div class="main">` + main.String() + "</div></div>")
	} else {
		for _, s := range d.Sections {
			body.WriteString(sectionHTML(s))
		}
	}

	extra := ""
	if p.Template == "compact" {
		extra = "h2{margin:.7em 0 .3em} .item{margin-bottom:.45em} header{margin-bottom:.5em}"
	}
	if p.Template == "columns" {
		extra = ".cols{display:flex;gap:8mm}.side{width:32%;flex:none}.main{flex:1;min-width:0}.side h2{border-bottom:none}"
	}
	return fmt.Sprintf(`<!doctype html><html><head><meta charset="utf-8"><title>%s</title><style>
%s@page{size:A4;margin:%gmm}
*{box-sizing:border-box}
body{font-family:%s;font-size:%gpt;line-height:%g;color:#1a1a1a;margin:0;overflow-wrap:break-word}
h1{font-size:1.9em;margin:0;color:%s}
.headline{font-size:1.15em;margin:.15em 0;color:#444}
.contact{margin:.2em 0;color:#555}
header{border-bottom:2px solid %s;padding-bottom:.5em;margin-bottom:.8em}
.summary{margin:.4em 0 .8em;white-space:pre-wrap}
h2{font-size:1.15em;text-transform:uppercase;letter-spacing:.04em;color:%s;border-bottom:1px solid #ccc;padding-bottom:.15em;margin:1em 0 .45em;break-after:avoid}
h3{font-size:1.02em;margin:0;break-after:avoid}
.sub{font-weight:normal;color:#444}
.meta{margin:.1em 0 .3em;color:#666;font-size:.92em;break-after:avoid}
.item{margin-bottom:.7em;break-inside:avoid}
p{margin:.25em 0;white-space:pre-wrap}
ul{margin:.25em 0 .4em;padding-left:1.2em}
li{margin:.12em 0}
a{color:%s;text-decoration:none;overflow-wrap:anywhere}
%s
</style></head><body>%s</body></html>`,
		esc(name), fontFaceCSS(p.Font), p.Margin, fontStacks[p.Font], p.FontSize, p.Spacing,
		p.Accent, p.Accent, p.Accent, p.Accent, extra, body.String())
}
