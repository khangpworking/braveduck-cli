package cvdoc

import (
	"encoding/json"
	"strings"
	"testing"
)

func sample() Document {
	d := Blank()
	d.Basics = Basics{Name: "Nguyễn Văn A", Headline: "Kỹ sư phần mềm", Email: "a@example.vn",
		Phone: "0900", Location: "Hà Nội", Website: "https://a.dev", Summary: "Tóm tắt kinh nghiệm."}
	d.Sections[0].Items = []Item{{
		ID: "job-1", Title: "Backend Engineer", Subtitle: "Duck Co", Start: "2021-03", Current: true,
		Visible: true, Bullets: []string{"Built Go services", "Giảm độ trễ 40%"},
	}}
	d.Sections[2].Items = []Item{{ID: "sk-1", Title: "Go, SQLite, n8n", Visible: true, Bullets: []string{}}}
	return d
}

func TestValidateAndRoundTrip(t *testing.T) {
	d := sample()
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var back Document
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	back.Normalize()
	b2, _ := json.Marshal(back)
	if string(b) != string(b2) {
		t.Fatalf("round trip drift:\n%s\n%s", b, b2)
	}
	bad := sample()
	bad.SchemaVersion = 99
	if err := bad.Validate(); err == nil {
		t.Fatal("schema 99 accepted")
	}
	bad = sample()
	bad.Basics.Website = "javascript:alert(1)"
	if err := bad.Validate(); err == nil {
		t.Fatal("javascript: website accepted")
	}
	bad = sample()
	bad.Presentation.Accent = "red; } body{display:none"
	if err := bad.Validate(); err == nil {
		t.Fatal("raw CSS accent accepted")
	}
}

func TestHTMLTemplatesSafeAndComplete(t *testing.T) {
	for _, tpl := range []string{"classic", "compact", "columns"} {
		d := sample()
		d.Presentation.Template = tpl
		d.Basics.Name = "Nguyễn <script>alert(1)</script>"
		h := d.HTML()
		for _, want := range []string{"@page{size:A4", "Backend Engineer", "Giảm độ trễ", "Duck Co", "Present"} {
			if !strings.Contains(h, want) {
				t.Errorf("%s: missing %q", tpl, want)
			}
		}
		if strings.Contains(h, "<script>alert") {
			t.Errorf("%s: unescaped script", tpl)
		}
		if strings.Contains(h, "http://") && !strings.Contains(h, "https://a.dev") {
			t.Errorf("%s: unexpected external resource", tpl)
		}
	}
}

func TestMarkdownAndImportPreserve(t *testing.T) {
	md := sample().Markdown()
	for _, want := range []string{"# Nguyễn Văn A", "## Experience", "- Built Go services"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q:\n%s", want, md)
		}
	}
	d := ImportText("# Trần B\n\n## Kinh nghiệm\n### Dev — X Co\n- Làm API\n\nĐoạn văn không phân loại được.\n\n## Sở thích\n- Cờ vua\n")
	if d.Basics.Name != "Trần B" {
		t.Fatalf("name = %q", d.Basics.Name)
	}
	text := d.PlainText()
	for _, want := range []string{"Dev — X Co", "Làm API", "Đoạn văn không phân loại được.", "Cờ vua"} {
		if !strings.Contains(text, want) {
			t.Errorf("import lost %q:\n%s", want, text)
		}
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestKeywordsVietnameseFold(t *testing.T) {
	k := Keywords("Kinh nghiệm Go và SQLite, giảm độ trễ hệ thống",
		"Yêu cầu: kinh nghiem Golang, SQLite, Kubernetes, do tre thap. Kubernetes là bắt buộc.")
	joined := strings.Join(k.Matched, ",")
	if !strings.Contains(joined, "sqlite") {
		t.Errorf("matched = %v", k.Matched)
	}
	if !strings.Contains(strings.Join(k.Missing, ","), "kubernetes") {
		t.Errorf("missing = %v", k.Missing)
	}
}
