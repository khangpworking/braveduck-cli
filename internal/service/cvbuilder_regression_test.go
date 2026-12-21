package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
	"github.com/khangpworking/braveduck-cli/internal/core/platform"
	"github.com/khangpworking/braveduck-cli/internal/core/topcv"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Regression tests converted from the 2026-12-17 review scenarios
// (braveduck-cv-review-f03b22b), adjusted to the draft_revision contract.

// Tab A reviewed draft revision 1; tab B autosaved revision 2 before A's
// commit arrived. A's commit must conflict — never freeze B's content as
// the version A reviewed — and must leave the draft and version count
// exactly as they were.
func TestCommitStaleDraftRevisionTabAB(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	if _, err := s.SaveJobCVDraft(ctx, id, builderDoc("Tab A"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveJobCVDraft(ctx, id, builderDoc("Tab B"), 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CommitCVDraft(ctx, id, 0, 1, "commit-tab-a"); !errors.Is(err, ErrConflict) {
		t.Fatalf("tab A commit after B autosave = %v, want conflict", err)
	}
	j, err := s.GetJob(ctx, id)
	if err != nil || j.CVVersion != 0 {
		t.Fatalf("stale commit consumed a version: %+v, %v", j, err)
	}
	if versions, err := s.CVVersions(ctx, id); err != nil || len(versions) != 0 {
		t.Fatalf("versions after stale commit = %+v, %v", versions, err)
	}
	draft, err := s.JobCVDraft(ctx, id, "")
	if err != nil || !draft.Exists || draft.Revision != 2 || draft.Document.Basics.Name != "Tab B" {
		t.Fatalf("draft after stale commit = %+v, %v", draft, err)
	}
	// Committing the revision actually reviewed still works and freezes
	// exactly that content.
	if _, version, err := s.CommitCVDraft(ctx, id, 0, 2, "commit-tab-b"); err != nil || version != 1 {
		t.Fatalf("commit of reviewed revision = v%d, %v", version, err)
	}
	doc, _, err := s.CVVersionDocument(ctx, id, 1)
	if err != nil || doc.Basics.Name != "Tab B" {
		t.Fatalf("v1 = %q, %v", doc.Basics.Name, err)
	}
}

// A commit whose response was lost is retried with the same request ID.
// Even if the draft was edited (here: blanked) after the commit, the retry
// returns the original result instead of conflicting or committing again.
func TestCommitRetryAfterDraftEditedReturnsOriginal(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	if _, err := s.SaveJobCVDraft(ctx, id, builderDoc("First"), 0); err != nil {
		t.Fatal(err)
	}
	j, version, err := s.CommitCVDraft(ctx, id, 0, 1, "req-retry")
	if err != nil || version != 1 || j.CVVersion != 1 {
		t.Fatalf("commit = %+v v%d, %v", j, version, err)
	}
	if _, err := s.SaveJobCVDraft(ctx, id, cvdoc.Blank(), 1); err != nil {
		t.Fatal(err)
	}
	j, version, err = s.CommitCVDraft(ctx, id, 0, 1, "req-retry")
	if err != nil || version != 1 || j.CVVersion != 1 {
		t.Fatalf("retry after draft edit = %+v v%d, %v; want original v1", j, version, err)
	}
	if versions, err := s.CVVersions(ctx, id); err != nil || len(versions) != 1 {
		t.Fatalf("versions after retry = %+v, %v", versions, err)
	}
	draft, err := s.JobCVDraft(ctx, id, "")
	if err != nil || draft.Revision != 2 {
		t.Fatalf("draft after retry = %+v, %v; the edit must be preserved", draft, err)
	}
	doc, _, err := s.CVVersionDocument(ctx, id, 1)
	if err != nil || doc.Basics.Name != "First" {
		t.Fatalf("v1 after retry = %q, %v", doc.Basics.Name, err)
	}
}

// A blank, empty or all-hidden CV must not become the committed version.
// Saving such a draft is fine; refusing the commit preserves the current
// version and the version count.
func TestCommitBlankAndAllHiddenRefused(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()

	// Untouched blank draft on a fresh job.
	blank, err := s.JobCVDraft(ctx, id, "blank")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveJobCVDraft(ctx, id, blank.Document, 0); err != nil {
		t.Fatalf("empty draft save must be allowed: %v", err)
	}
	if _, _, err := s.CommitCVDraft(ctx, id, 0, 1, "req-blank"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("blank commit = %v, want refusal", err)
	}
	if j, _ := s.GetJob(ctx, id); j.CVVersion != 0 {
		t.Fatalf("blank commit consumed a version: %+v", j)
	}

	// A real v1, then drafts that would render nothing.
	if _, err := s.SaveJobCVDraft(ctx, id, builderDoc("Real"), 1); err != nil {
		t.Fatal(err)
	}
	if _, version, err := s.CommitCVDraft(ctx, id, 0, 2, "req-real"); err != nil || version != 1 {
		t.Fatalf("real commit = v%d, %v", version, err)
	}

	allHidden := builderDoc("")
	allHidden.Basics = cvdoc.Basics{}
	for i := range allHidden.Sections {
		allHidden.Sections[i].Visible = false
	}
	// A visible section whose only item is hidden renders nothing either.
	allHidden.Sections[1].Visible = true
	allHidden.Sections[1].Items = []cvdoc.Item{{
		ID: "edu-1", Title: "Hidden Degree", Visible: false,
		Bullets: []string{"hidden bullet"},
	}}
	whitespace := cvdoc.Blank()
	whitespace.Basics.Name = "   "
	whitespace.Sections[0].Items = []cvdoc.Item{{
		ID: "exp-blank", Title: " ", Visible: true, Bullets: []string{"  "},
	}}

	revision := int64(2)
	for name, doc := range map[string]cvdoc.Document{
		"blank":      cvdoc.Blank(),
		"all-hidden": allHidden,
		"whitespace": whitespace,
	} {
		saved, err := s.SaveJobCVDraft(ctx, id, doc, revision)
		if err != nil {
			t.Fatalf("%s: empty draft save must be allowed: %v", name, err)
		}
		revision = saved.Revision
		if _, _, err := s.CommitCVDraft(ctx, id, 1, revision, "req-"+name); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s commit = %v, want refusal", name, err)
		}
		j, err := s.GetJob(ctx, id)
		if err != nil || j.CVVersion != 1 {
			t.Fatalf("%s: refusal changed current version: %+v, %v", name, j, err)
		}
		if versions, err := s.CVVersions(ctx, id); err != nil || len(versions) != 1 {
			t.Fatalf("%s: refusal changed version count: %+v, %v", name, versions, err)
		}
		draft, err := s.JobCVDraft(ctx, id, "")
		if err != nil || !draft.Exists || draft.Revision != revision {
			t.Fatalf("%s: refusal lost the draft: %+v, %v", name, draft, err)
		}
	}
	doc, _, err := s.CVVersionDocument(ctx, id, 1)
	if err != nil || doc.Basics.Name != "Real" {
		t.Fatalf("current version after refusals = %q, %v", doc.Basics.Name, err)
	}
}

// Assisted apply renders exactly the version read for the apply, not the
// latest: the job was read at v1, v2 was committed afterwards, and the
// file named v1 must contain v1.
func TestApplyCVRendersReadVersionNotLatest(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	if _, err := s.SaveJobCVDraft(ctx, id, builderDoc("First"), 0); err != nil {
		t.Fatal(err)
	}
	j, _, err := s.CommitCVDraft(ctx, id, 0, 1, "first")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveJobCVDraft(ctx, id, builderDoc("Second"), 1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CommitCVDraft(ctx, id, 1, 2, "second"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SwapPDFRenderer(func(_ context.Context, html string) ([]byte, error) { return []byte(html), nil }))
	p, err := s.applyCV(ctx, j)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("job-%d-v1.pdf", id); filepath.Base(p) != want {
		t.Fatalf("apply CV path = %q, want .../%s", p, want)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "First") || strings.Contains(string(b), "Second") {
		t.Errorf("v%d selected, but PDF input at %s is not v1", j.CVVersion, p)
	}
}

// The same guarantee through the whole assisted-apply flow against a fake
// site: a newer version committed while the PDF renders must not slip
// into the apply file, and nothing is ever submitted.
func TestAssistApplyFakeSiteRendersVersionReadAtStart(t *testing.T) {
	s, _ := docSvc(t)
	ctx := context.Background()
	s.st.SaveSession(ctx, store.PlatformSession{Platform: "topcv", Enc: []byte{1}, CreatedAt: "x", FPSeed: "1", Status: store.SessionConnected})
	s.SetDataDir(dirOf(s.profilePath))
	j, err := s.AddJob(ctx, NewJob{Title: "Go Engineer", URL: "https://www.topcv.vn/viec-lam/go/2200009.html"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveJobCVDraft(ctx, j.ID, builderDoc("First"), 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CommitCVDraft(ctx, j.ID, 0, 1, "apply-first"); err != nil {
		t.Fatal(err)
	}

	origPDF, origWin, origFetch := renderCVPDF, openApplyWindow, fetchApplications
	t.Cleanup(func() { renderCVPDF, openApplyWindow, fetchApplications = origPDF, origWin, origFetch })
	committed := false
	renderCVPDF = func(_ context.Context, html string) ([]byte, error) {
		if !committed {
			committed = true
			// v2 lands after the apply read the job at v1, mid-render.
			if _, err := s.SaveJobCVDraft(ctx, j.ID, builderDoc("Second"), 1); err != nil {
				return nil, err
			}
			if _, _, err := s.CommitCVDraft(ctx, j.ID, 1, 2, "apply-second"); err != nil {
				return nil, err
			}
		}
		return []byte(html), nil
	}
	opened := ""
	openApplyWindow = func(_ context.Context, _ *Service, p platform.Platform, url string) error {
		opened = url // fake site: the window opens; the user submits nothing
		return nil
	}
	fetchApplications = func(context.Context, *Service) ([]topcv.Application, error) { return nil, nil }

	res, err := s.AssistApply(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if opened == "" || res.Submitted {
		t.Fatalf("fake-site apply = %+v, opened %q; want opened, not submitted", res, opened)
	}
	if want := fmt.Sprintf("job-%d-v1.pdf", j.ID); filepath.Base(res.CVPDF) != want {
		t.Fatalf("apply CV path = %q, want .../%s", res.CVPDF, want)
	}
	b, err := os.ReadFile(res.CVPDF)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "First") || strings.Contains(string(b), "Second") {
		t.Errorf("apply PDF is not the v1 read at apply start: %s", res.CVPDF)
	}
	got, err := s.GetJob(ctx, j.ID)
	if err != nil || got.CVVersion != 2 || got.Status == "applied" {
		t.Fatalf("job after fake-site apply = %+v, %v", got, err)
	}
}

// After the data directory moves, CVBrief.Previous reads the CV from the
// new location — even when the old directory still exists with different
// content. CV() and the brief must agree.
func TestCVBriefMovedDataDirOldCopyStillExists(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	md := "# Example CV\n\n## Engineering\n- Developed a local product for the Go engineering team in 2025."
	j, err := s.SubmitCV(ctx, id, md)
	if err != nil {
		t.Fatal(err)
	}
	oldDir := filepath.Dir(filepath.Dir(j.CVPath))
	newDir := filepath.Join(t.TempDir(), "restored")
	if err := os.MkdirAll(filepath.Join(newDir, "cvs"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"profile.md", filepath.Join("cvs", filepath.Base(j.CVPath))} {
		raw, err := os.ReadFile(filepath.Join(oldDir, rel))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(newDir, rel), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The old location still exists, now holding a different (stale) CV.
	stale := "# Stale CV\n\n## Engineering\n- An old copy that must not be read after the move."
	if err := os.WriteFile(j.CVPath, []byte(stale+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.SetDataDir(newDir)
	if got, _, err := s.CV(ctx, id); err != nil || strings.TrimSpace(got) != md {
		t.Fatalf("moved CV() = %q, %v", got, err)
	}
	brief, err := s.CVBrief(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(brief.Previous) != md {
		t.Errorf("after move CVBrief.Previous = %q, want the CV from the new data dir", brief.Previous)
	}
}

// --- Review e10e9b4 regressions ---

// The commit result carries the exact snapshot, the current version and
// the replayed flag: a retry after a lost response (even after someone
// else committed a newer version) reports the originally frozen content,
// never the editor's newer draft.
func TestCommitResultSnapshotReplayAndCurrent(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	if _, err := s.SaveJobCVDraft(ctx, id, builderDoc("Alpha"), 0); err != nil {
		t.Fatal(err)
	}
	res, err := s.CommitCVDraftResult(ctx, id, 0, 1, "req-alpha")
	if err != nil || res.Version != 1 || res.CurrentVersion != 1 || res.Replayed ||
		res.Document.Basics.Name != "Alpha" {
		t.Fatalf("commit = %+v, %v", res, err)
	}
	if _, err := s.SaveJobCVDraft(ctx, id, builderDoc("Beta"), 1); err != nil {
		t.Fatal(err)
	}
	res, err = s.CommitCVDraftResult(ctx, id, 1, 2, "req-beta")
	if err != nil || res.Version != 2 || res.CurrentVersion != 2 || res.Replayed ||
		res.Document.Basics.Name != "Beta" {
		t.Fatalf("second commit = %+v, %v", res, err)
	}
	// Lost-response retry of the first commit, after v2 exists.
	res, err = s.CommitCVDraftResult(ctx, id, 0, 1, "req-alpha")
	if err != nil || res.Version != 1 || res.CurrentVersion != 2 || !res.Replayed ||
		res.Document.Basics.Name != "Alpha" {
		t.Fatalf("replay = v%d current=v%d replayed=%v doc=%q, %v; want v1 Alpha, current v2, replayed",
			res.Version, res.CurrentVersion, res.Replayed, res.Document.Basics.Name, err)
	}
	if versions, err := s.CVVersions(ctx, id); err != nil || len(versions) != 2 {
		t.Fatalf("replay consumed a version: %+v, %v", versions, err)
	}
}

// An incomplete restore — the job record and settings arrived in the new
// data directory, the companion files did not, and different files now
// sit at the old paths — must read nothing from the old location: CV(),
// the brief, the legacy version document/PDF and assisted apply all fail
// clearly, and the uploaded base CV reports as absent instead of reading
// the old file.
func TestIncompleteRestoreNeverReadsOldDataDir(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	base, err := s.UploadCV(ctx, "base.md", []byte(cvMD), false)
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.SubmitCV(ctx, id, "# Original\n\nAn engineering position working in a local test environment.")
	if err != nil {
		t.Fatal(err)
	}
	restored := t.TempDir()
	if err := os.Mkdir(filepath.Join(restored, "cvs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(restored, "cv"), 0o700); err != nil {
		t.Fatal(err)
	}
	// The profile is restored (the brief needs it); the CV files are not.
	profile, err := os.ReadFile(s.profilePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(restored, "profile.md"), profile, 0o600); err != nil {
		t.Fatal(err)
	}
	s.SetDataDir(restored)
	// Different content now occupies both old paths.
	for _, old := range []string{j.CVPath, base.Path} {
		if err := os.WriteFile(old, []byte("# DifferentOldFile\n\nThis file is not part of the restored data directory."), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.JobCVDraft(ctx, id, "current"); !errors.Is(err, ErrNotFound) {
		t.Errorf("current version missing after restore: got %v, want ErrNotFound", err)
	}
	if md, _, err := s.CV(ctx, id); err == nil || strings.Contains(md, "DifferentOldFile") {
		t.Errorf("CV() = %q, %v; want a clear error, never the old file", md, err)
	}
	if brief, err := s.CVBrief(ctx, id); err == nil || strings.Contains(brief.Previous, "DifferentOldFile") {
		t.Errorf("CVBrief() previous=%q, %v; want a clear error, never the old file", brief.Previous, err)
	}
	if doc, _, err := s.CVVersionDocument(ctx, id, 1); err == nil || strings.Contains(doc.Basics.Name, "DifferentOldFile") {
		t.Errorf("CVVersionDocument() = %+v, %v; want a clear error", doc.Basics, err)
	}
	if pdf, _, err := s.JobCVPDF(ctx, id, 1); err == nil || strings.Contains(string(pdf), "DifferentOldFile") {
		t.Errorf("JobCVPDF() = %q, %v; want a clear error", pdf, err)
	}
	t.Cleanup(SwapPDFRenderer(func(_ context.Context, html string) ([]byte, error) { return []byte(html), nil }))
	job, err := s.GetJob(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.applyCV(ctx, job); err == nil {
		b, _ := os.ReadFile(out)
		t.Errorf("applyCV() = %s (%q), want a clear error, never the old file", out, b)
	}
	if cv, ok, err := s.BaseCV(ctx); ok || err != nil {
		t.Errorf("BaseCV() = %+v ok=%v %v; want absent, never the old file", cv, ok, err)
	}
	if _, _, _, err := s.ImportUploadedCV(ctx); err == nil {
		t.Error("ImportUploadedCV() succeeded from the old file")
	}
	if path, err := s.baseCVFile(ctx); path != "" || err != nil {
		t.Errorf("baseCVFile() = %q, %v; want none", path, err)
	}
}

// A pending-upload journal recorded before a data-directory move must
// finish or undo inside the new directory only: renaming/removing never
// touches files in the old location, whatever sits there now.
func TestPendingUploadJournalReanchorsAfterMove(t *testing.T) {
	for _, profileWritten := range []bool{false, true} {
		s, id := docSvc(t)
		_ = id
		ctx := context.Background()
		first, err := s.UploadCV(ctx, "first.md", []byte(cvMD), false)
		if err != nil {
			t.Fatal(err)
		}
		up, err := s.stageUpload(ctx, "second.md",
			[]byte(strings.ReplaceAll(cvMD, "Vịt Vàng", "Hoa Sen")), true)
		if err != nil {
			t.Fatal(err)
		}
		oldStaged, oldPrev := up.Staged, first.Path
		// Move: the new directory holds the journal's files (staged, prev,
		// profile) under the same names; sentinels sit at the old paths.
		restored := t.TempDir()
		if err := os.Mkdir(filepath.Join(restored, "cv"), 0o700); err != nil {
			t.Fatal(err)
		}
		profile := "Backend engineer, 5 years Go and Postgres."
		if profileWritten {
			profile = up.Profile
		}
		if err := os.WriteFile(filepath.Join(restored, "profile.md"), []byte(profile), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{up.Staged, first.Path} {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(restored, "cv", filepath.Base(f)), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		s.SetDataDir(restored)
		for _, old := range []string{oldStaged, oldPrev} {
			if err := os.WriteFile(old, []byte("sentinel"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		s.RecoverUpload(ctx)
		for _, old := range []string{oldStaged, oldPrev} {
			if raw, err := os.ReadFile(old); err != nil || string(raw) != "sentinel" {
				t.Errorf("profileWritten=%v: old path %s = %q, %v; recovery must not touch the old location",
					profileWritten, old, raw, err)
			}
		}
		cv, ok, err := s.BaseCV(ctx)
		if err != nil || !ok {
			t.Fatalf("profileWritten=%v: BaseCV ok=%v %v", profileWritten, ok, err)
		}
		want := "first.md"
		if profileWritten {
			want = "second.md"
		}
		if cv.Name != want || filepath.Dir(cv.Path) != filepath.Join(restored, "cv") {
			t.Errorf("profileWritten=%v: BaseCV = %+v, want %s inside the restored dir", profileWritten, cv, want)
		}
		if v, _, _ := s.st.Setting(ctx, pendingUploadKey); v != "" {
			t.Errorf("profileWritten=%v: journal left: %q", profileWritten, v)
		}
	}
}
