package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
)

func builderDoc(name string) cvdoc.Document {
	d := cvdoc.Blank()
	d.Basics.Name = name
	d.Basics.Headline = "Backend Engineer"
	d.Sections[0].Items = []cvdoc.Item{{
		ID: "exp-1", Title: "Backend Engineer", Subtitle: "Duck Co",
		Start: "2021", Current: true, Visible: true,
		Bullets: []string{"Built Go services with SQLite"},
	}}
	return d
}

func TestMasterDraftCommitFlow(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()

	m, err := s.MasterCV(ctx)
	if err != nil || m.Exists {
		t.Fatalf("master = %+v, %v", m, err)
	}
	m, err = s.SaveMasterCV(ctx, builderDoc("Nguyễn Văn A"), 0)
	if err != nil || m.Revision != 1 {
		t.Fatalf("save master = %+v, %v", m, err)
	}
	if _, err := s.SaveMasterCV(ctx, builderDoc("Stale"), 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale master save = %v, want conflict", err)
	}

	draft, err := s.JobCVDraft(ctx, id, "master")
	if err != nil || draft.Exists || draft.Document.Basics.Name != "Nguyễn Văn A" {
		t.Fatalf("seeded draft = %+v, %v", draft, err)
	}
	draft.Document.Basics.Headline = "Go Engineer for Duck Co"
	draft, err = s.SaveJobCVDraft(ctx, id, draft.Document, 0)
	if err != nil || draft.Revision != 1 {
		t.Fatalf("save draft = %+v, %v", draft, err)
	}
	if _, err := s.SaveJobCVDraft(ctx, id, draft.Document, 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale draft save = %v, want conflict", err)
	}

	j, version, err := s.CommitCVDraft(ctx, id, 0, 1, "req-1")
	if err != nil || version != 1 || j.CVVersion != 1 {
		t.Fatalf("commit = %+v v%d, %v", j, version, err)
	}
	// Retry after a lost response: same request, no new slot.
	j, version, err = s.CommitCVDraft(ctx, id, 0, 1, "req-1")
	if err != nil || version != 1 || j.CVVersion != 1 {
		t.Fatalf("retry commit = %+v v%d, %v", j, version, err)
	}
	// A different commit based on the old current version conflicts.
	if _, _, err := s.CommitCVDraft(ctx, id, 0, 1, "req-2"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale commit = %v, want conflict", err)
	}
	// Markdown companion is the current CV file.
	md, _, err := s.CV(ctx, id)
	if err != nil || !strings.Contains(md, "Go Engineer for Duck Co") {
		t.Fatalf("companion markdown = %q, %v", md, err)
	}
	if fi, _ := os.Stat(j.CVPath); fi == nil || fi.Mode().Perm() != 0o600 {
		t.Fatal("companion file missing or not 0600")
	}
	versions, err := s.CVVersions(ctx, id)
	if err != nil || len(versions) != 1 || !versions[0].Structured || !versions[0].Current {
		t.Fatalf("versions = %+v, %v", versions, err)
	}
	doc, info, err := s.CVVersionDocument(ctx, id, 1)
	if err != nil || !info.Structured || doc.Basics.Headline != "Go Engineer for Duck Co" {
		t.Fatalf("version doc = %+v %+v, %v", doc.Basics, info, err)
	}
	// Master untouched by the job edit.
	m, _ = s.MasterCV(ctx)
	if m.Document.Basics.Headline != "Backend Engineer" {
		t.Fatalf("master leaked job edit: %q", m.Document.Basics.Headline)
	}
}

func TestLegacyMarkdownVersionStillReadable(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	cv := "# Trần B\n\n## Experience\n- Go and Postgres at Duck Co, five years of backend work"
	if _, err := s.SubmitCV(ctx, id, cv); err != nil {
		t.Fatal(err)
	}
	versions, err := s.CVVersions(ctx, id)
	if err != nil || len(versions) != 1 || versions[0].Structured {
		t.Fatalf("versions = %+v, %v", versions, err)
	}
	doc, info, err := s.CVVersionDocument(ctx, id, 1)
	if err != nil || info.Structured || doc.Basics.Name != "Trần B" {
		t.Fatalf("legacy doc = %+v %+v, %v", doc.Basics, info, err)
	}
	// A structured commit continues the same numbering.
	draft, err := s.JobCVDraft(ctx, id, "current")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveJobCVDraft(ctx, id, draft.Document, 0); err != nil {
		t.Fatal(err)
	}
	_, version, err := s.CommitCVDraft(ctx, id, 1, 1, "req-legacy")
	if err != nil || version != 2 {
		t.Fatalf("commit after legacy = v%d, %v", version, err)
	}
	// Old version still readable, history not overwritten.
	doc, _, err = s.CVVersionDocument(ctx, id, 1)
	if err != nil || doc.Basics.Name != "Trần B" {
		t.Fatalf("old version = %+v, %v", doc.Basics, err)
	}
}

func TestCommitCapThirty(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	cv := "# A\n\n## Experience\n- Go and Postgres at Duck Co, five years of backend work"
	for i := 0; i < 30; i++ {
		if _, err := s.SubmitCV(ctx, id, cv); err != nil {
			t.Fatalf("submit %d: %v", i+1, err)
		}
	}
	draft, err := s.JobCVDraft(ctx, id, "blank")
	if err != nil {
		t.Fatal(err)
	}
	draft.Document = builderDoc("A")
	if _, err := s.SaveJobCVDraft(ctx, id, draft.Document, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CommitCVDraft(ctx, id, 30, 1, "req-31"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("31st version = %v, want refusal", err)
	}
	// Draft preserved at the cap.
	again, err := s.JobCVDraft(ctx, id, "")
	if err != nil || !again.Exists {
		t.Fatalf("draft at cap = %+v, %v", again, err)
	}
}

func TestJobCVPDFUsesSnapshotNotDraft(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	var gotHTML string
	orig := renderCVPDF
	renderCVPDF = func(_ context.Context, html string) ([]byte, error) {
		gotHTML = html
		return []byte("%PDF fake"), nil
	}
	t.Cleanup(func() { renderCVPDF = orig })

	draft, _ := s.JobCVDraft(ctx, id, "blank")
	draft.Document = builderDoc("Committed Name")
	if _, err := s.SaveJobCVDraft(ctx, id, draft.Document, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CommitCVDraft(ctx, id, 0, 1, "req-pdf"); err != nil {
		t.Fatal(err)
	}
	// Edit the draft after committing; the PDF must still be the snapshot.
	draft, _ = s.JobCVDraft(ctx, id, "")
	draft.Document.Basics.Name = "Unsaved Draft Name"
	if _, err := s.SaveJobCVDraft(ctx, id, draft.Document, draft.Revision); err != nil {
		t.Fatal(err)
	}
	pdf, _, err := s.JobCVPDF(ctx, id, 0)
	if err != nil || string(pdf) != "%PDF fake" {
		t.Fatalf("pdf = %q, %v", pdf, err)
	}
	if !strings.Contains(gotHTML, "Committed Name") || strings.Contains(gotHTML, "Unsaved Draft Name") {
		t.Fatal("PDF rendered the draft instead of the committed snapshot")
	}
}
