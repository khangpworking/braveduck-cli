package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Import from the uploaded base CV: same extraction as upload, reviewable
// document, uploaded file untouched.
func TestImportUploadedCV(t *testing.T) {
	s, _ := newRatingSvc(t)
	ctx := context.Background()
	if _, _, _, err := s.ImportUploadedCV(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("import with no upload = %v, want ErrNotFound", err)
	}
	cv, err := s.UploadCV(ctx, "cv.md", []byte(cvMD), false)
	if err != nil {
		t.Fatal(err)
	}
	doc, text, source, err := s.ImportUploadedCV(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if source != "cv.md" || !strings.Contains(text, "Nguyễn Văn Khang") {
		t.Fatalf("source/text = %q / %q", source, text)
	}
	if doc.Basics.Name != "Nguyễn Văn Khang" {
		t.Fatalf("imported name = %q, sections %+v", doc.Basics.Name, doc.Sections)
	}
	// The uploaded file is unchanged and still the base CV.
	if got, ok, _ := s.BaseCV(ctx); !ok || got.Path != cv.Path {
		t.Fatalf("base CV after import = %+v %v", got, ok)
	}
}

// Autosave recovery: a draft saved by one process is reopened intact by a
// fresh service over the same data directory (restart), revision included.
func TestDraftSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	open := func() *Service {
		st, err := store.Open(filepath.Join(dir, "board.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		s := New(st)
		s.SetDataDir(dir)
		return s
	}
	s := open()
	j, err := s.AddJob(ctx, NewJob{Title: "Go Engineer", Company: "Duck Co"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMasterCV(ctx, builderDoc("Nguyễn Văn A"), 0); err != nil {
		t.Fatal(err)
	}
	draft, err := s.JobCVDraft(ctx, j.ID, "master")
	if err != nil {
		t.Fatal(err)
	}
	draft.Document.Basics.Headline = "Tailored headline"
	if _, err := s.SaveJobCVDraft(ctx, j.ID, draft.Document, 0); err != nil {
		t.Fatal(err)
	}

	s2 := open() // restart: new service, same directory
	m, err := s2.MasterCV(ctx)
	if err != nil || !m.Exists || m.Document.Basics.Name != "Nguyễn Văn A" || m.Revision != 1 {
		t.Fatalf("master after restart = %+v, %v", m, err)
	}
	d2, err := s2.JobCVDraft(ctx, j.ID, "")
	if err != nil || !d2.Exists || d2.Document.Basics.Headline != "Tailored headline" || d2.Revision != 1 {
		t.Fatalf("draft after restart = %+v, %v", d2, err)
	}
	// The recovered revision still guards against a stale writer.
	if _, err := s2.SaveJobCVDraft(ctx, j.ID, d2.Document, 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save after restart = %v, want conflict", err)
	}
}

// Hosted isolation: two users (separate data directories, the hosted
// tenant model) with the same job ID never see each other's master, draft
// or versions.
func TestHostedCVIsolationSameJobID(t *testing.T) {
	ctx := context.Background()
	mk := func(name string) (*Service, int64) {
		dir := t.TempDir()
		st, err := store.Open(filepath.Join(dir, "board.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		s := New(st)
		s.SetDataDir(dir)
		j, err := s.AddJob(ctx, NewJob{Title: "Go Engineer", Company: "Duck Co"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SaveMasterCV(ctx, builderDoc(name), 0); err != nil {
			t.Fatal(err)
		}
		draft, err := s.JobCVDraft(ctx, j.ID, "master")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SaveJobCVDraft(ctx, j.ID, draft.Document, 0); err != nil {
			t.Fatal(err)
		}
		if _, _, err := s.CommitCVDraft(ctx, j.ID, 0, "req-"+name); err != nil {
			t.Fatal(err)
		}
		return s, j.ID
	}
	a, idA := mk("Người Dùng A")
	b, idB := mk("Người Dùng B")
	if idA != idB {
		t.Fatalf("job IDs differ (%d vs %d); the same-ID case is not exercised", idA, idB)
	}
	for _, tc := range []struct {
		s    *Service
		want string
		deny string
	}{{a, "Người Dùng A", "Người Dùng B"}, {b, "Người Dùng B", "Người Dùng A"}} {
		m, err := tc.s.MasterCV(ctx)
		if err != nil || m.Document.Basics.Name != tc.want {
			t.Fatalf("master = %q, %v; want %q", m.Document.Basics.Name, err, tc.want)
		}
		doc, info, err := tc.s.CVVersionDocument(ctx, idA, 1)
		if err != nil || !info.Structured || doc.Basics.Name != tc.want {
			t.Fatalf("version = %q %+v, %v", doc.Basics.Name, info, err)
		}
		md, _, err := tc.s.CV(ctx, idA)
		if err != nil || !strings.Contains(md, tc.want) || strings.Contains(md, tc.deny) {
			t.Fatalf("companion markdown leaked across users: %q, %v", md, err)
		}
		versions, err := tc.s.CVVersions(ctx, idA)
		if err != nil || len(versions) != 1 {
			t.Fatalf("versions = %+v, %v", versions, err)
		}
	}
}
