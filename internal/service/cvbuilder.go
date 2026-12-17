package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
	"github.com/khangpworking/braveduck-cli/internal/core/cvfile"
	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/core/markdown"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// The structured CV builder: a reusable master document, a private draft
// per job, and immutable committed versions sharing the existing version
// numbering and 30 cap with legacy Markdown submissions. Editing a draft
// never rewrites the master, another job, or a committed version.

// CVDocState is a master or draft document as the board sees it.
type CVDocState struct {
	Document       cvdoc.Document `json:"document"`
	Revision       int64          `json:"revision"`
	Exists         bool           `json:"exists"`
	BaseVersion    int            `json:"base_version"`    // drafts: version the draft started from
	CurrentVersion int            `json:"current_version"` // drafts: committed version now (0 = none)
	UpdatedAt      string         `json:"updated_at,omitempty"`
}

// CVVersionInfo is one entry in a job's version history.
type CVVersionInfo struct {
	Version    int    `json:"version"`
	Structured bool   `json:"structured"`
	Current    bool   `json:"current"`
	CreatedAt  string `json:"created_at,omitempty"`
	Renderer   string `json:"renderer,omitempty"`
}

func decodeDoc(raw string) (cvdoc.Document, error) {
	var d cvdoc.Document
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, fmt.Errorf("%w: the CV document is not valid: %v", ErrInvalid, err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return d, fmt.Errorf("%w: the CV document is not valid: trailing data after the document", ErrInvalid)
	}
	d.Normalize()
	if err := d.Validate(); err != nil {
		return d, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return d, nil
}

func encodeDoc(d cvdoc.Document) (string, error) {
	d.Normalize()
	if err := d.Validate(); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	b, err := json.Marshal(d)
	return string(b), err
}

// MasterCV returns the master document, or a blank one (Exists=false).
func (s *Service) MasterCV(ctx context.Context) (CVDocState, error) {
	row, err := s.st.MasterCV(ctx)
	if err != nil {
		return CVDocState{}, err
	}
	if !row.Exists {
		return CVDocState{Document: cvdoc.Blank()}, nil
	}
	d, err := decodeDoc(row.Doc)
	if err != nil {
		return CVDocState{}, err
	}
	return CVDocState{Document: d, Revision: row.Revision, Exists: true, UpdatedAt: row.UpdatedAt}, nil
}

// SaveMasterCV autosaves the master draft. expectedRevision is the revision
// the editor loaded; a mismatch is ErrConflict, never a silent overwrite.
func (s *Service) SaveMasterCV(ctx context.Context, d cvdoc.Document, expectedRevision int64) (CVDocState, error) {
	raw, err := encodeDoc(d)
	if err != nil {
		return CVDocState{}, err
	}
	rev, err := s.st.SaveMasterCV(ctx, raw, expectedRevision, s.now())
	if err != nil {
		return CVDocState{}, err
	}
	d.Normalize()
	return CVDocState{Document: d, Revision: rev, Exists: true}, nil
}

// JobCVDraft returns job id's draft. With no draft yet it seeds one from
// source: "master", "current" (the committed version, structured or
// legacy Markdown imported for review) or "blank". Seeding does not save.
func (s *Service) JobCVDraft(ctx context.Context, id int64, source string) (CVDocState, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return CVDocState{}, err
	}
	row, err := s.st.JobCVDraft(ctx, id)
	if err != nil {
		return CVDocState{}, err
	}
	if row.Exists {
		d, err := decodeDoc(row.Doc)
		if err != nil {
			return CVDocState{}, err
		}
		return CVDocState{Document: d, Revision: row.Revision, Exists: true,
			BaseVersion: row.BaseVersion, CurrentVersion: j.CVVersion, UpdatedAt: row.UpdatedAt}, nil
	}
	var d cvdoc.Document
	switch source {
	case "blank":
		d = cvdoc.Blank()
	case "current":
		d, err = s.versionDocument(ctx, j, j.CVVersion)
		if err != nil {
			// No committed version: fall back to the master, then blank.
			m, merr := s.MasterCV(ctx)
			if merr != nil {
				return CVDocState{}, merr
			}
			d = m.Document
		}
	default: // "master"
		m, merr := s.MasterCV(ctx)
		if merr != nil {
			return CVDocState{}, merr
		}
		d = m.Document
	}
	return CVDocState{Document: d, BaseVersion: j.CVVersion, CurrentVersion: j.CVVersion}, nil
}

// SaveJobCVDraft autosaves a job draft with revision checking.
func (s *Service) SaveJobCVDraft(ctx context.Context, id int64, d cvdoc.Document, expectedRevision int64) (CVDocState, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return CVDocState{}, err
	}
	raw, err := encodeDoc(d)
	if err != nil {
		return CVDocState{}, err
	}
	rev, err := s.st.SaveJobCVDraft(ctx, id, raw, expectedRevision, j.CVVersion, s.now())
	if err != nil {
		return CVDocState{}, err
	}
	d.Normalize()
	return CVDocState{Document: d, Revision: rev, Exists: true, BaseVersion: j.CVVersion, CurrentVersion: j.CVVersion}, nil
}

// resolveDataPath re-anchors a stored absolute path (CV files record
// theirs) to this data directory: <data dir>/<subdir>/<basename>. When a
// data directory is configured it is the only place read — after a move
// or an incomplete restore, a file missing here is missing, and whatever
// now sits at the stored (old) location is never read in its place: it
// may be a different CV entirely. Only with no data directory configured
// at all is the stored path used as recorded.
func (s *Service) resolveDataPath(path, subdir string) string {
	if path == "" || s.profilePath == "" {
		return path
	}
	return filepath.Join(filepath.Dir(s.profilePath), subdir, filepath.Base(path))
}

// versionDocument loads a committed version as a structured document: the
// snapshot when there is one, else the legacy Markdown imported for review
// (original text preserved in sections; the file itself is untouched).
func (s *Service) versionDocument(ctx context.Context, j jobs.Job, version int) (cvdoc.Document, error) {
	if version <= 0 {
		return cvdoc.Document{}, fmt.Errorf("%w: no tailored CV for this job yet", ErrNotFound)
	}
	if sn, ok, err := s.st.CVSnapshotFor(ctx, j.ID, version); err != nil {
		return cvdoc.Document{}, err
	} else if ok {
		return decodeDoc(sn.Doc)
	}
	path := s.resolveDataPath(j.CVPath, "cvs")
	if version != j.CVVersion {
		if s.profilePath == "" {
			return cvdoc.Document{}, errors.New("no data dir configured")
		}
		path = filepath.Join(filepath.Dir(s.profilePath), "cvs", fmt.Sprintf("job-%d-v%d.md", j.ID, version))
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return cvdoc.Document{}, fmt.Errorf("%w: CV version %d is gone", ErrNotFound, version)
	}
	return cvdoc.ImportText(string(b)), nil
}

// CVVersions lists every version of a job's CV, structured and legacy.
func (s *Service) CVVersions(ctx context.Context, id int64) ([]CVVersionInfo, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return nil, err
	}
	snaps, err := s.st.CVSnapshots(ctx, id)
	if err != nil {
		return nil, err
	}
	byVersion := map[int]store.CVSnapshot{}
	for _, sn := range snaps {
		byVersion[sn.Version] = sn
	}
	out := []CVVersionInfo{}
	for v := 1; v <= j.CVVersion; v++ {
		info := CVVersionInfo{Version: v, Current: v == j.CVVersion}
		if sn, ok := byVersion[v]; ok {
			info.Structured = true
			info.CreatedAt = sn.CreatedAt
			info.Renderer = sn.Renderer
		}
		out = append(out, info)
	}
	return out, nil
}

// CVVersionDocument returns one committed version for preview/restore.
func (s *Service) CVVersionDocument(ctx context.Context, id int64, version int) (cvdoc.Document, CVVersionInfo, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return cvdoc.Document{}, CVVersionInfo{}, err
	}
	if version < 1 || version > j.CVVersion {
		return cvdoc.Document{}, CVVersionInfo{}, fmt.Errorf("%w: no CV version %d for this job", ErrNotFound, version)
	}
	d, err := s.versionDocument(ctx, j, version)
	if err != nil {
		return cvdoc.Document{}, CVVersionInfo{}, err
	}
	_, structured, err := s.st.CVSnapshotFor(ctx, id, version)
	if err != nil {
		return cvdoc.Document{}, CVVersionInfo{}, err
	}
	return d, CVVersionInfo{Version: version, Structured: structured, Current: version == j.CVVersion}, nil
}

// hasVisibleCVContent reports whether the document renders anything a
// reader would see: any basics field (the header always renders), or a
// visible item with actual text inside a visible section. Section titles
// alone don't count — the renderers skip sections with no visible items —
// and neither does content that is all hidden or all whitespace. A blank
// draft may be autosaved; it just may not become the version sent with an
// application.
func hasVisibleCVContent(d cvdoc.Document) bool {
	b := d.Basics
	for _, v := range []string{b.Name, b.Headline, b.Email, b.Phone, b.Location, b.Website, b.Summary} {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	for _, sec := range d.Sections {
		if !sec.Visible {
			continue
		}
		for _, it := range sec.Items {
			if !it.Visible {
				continue
			}
			for _, v := range []string{it.Title, it.Subtitle, it.Location, it.Start, it.End, it.URL, it.Summary} {
				if strings.TrimSpace(v) != "" {
					return true
				}
			}
			for _, bl := range it.Bullets {
				if strings.TrimSpace(bl) != "" {
					return true
				}
			}
		}
	}
	return false
}

// CVCommitResult is a commit's outcome: the version this request created
// (or, on a retry after a lost response, originally created), that
// version's exact snapshot document, the job's current version now —
// which may be newer, if someone else committed since — and whether this
// call was a replay of an earlier commit. Callers must judge "what is
// committed" from Document/CurrentVersion, never from editor content,
// which may have moved on since the click.
type CVCommitResult struct {
	Job            jobs.Job       `json:"job"`
	Version        int            `json:"version"`
	CurrentVersion int            `json:"current_version"`
	Document       cvdoc.Document `json:"document"`
	Replayed       bool           `json:"replayed"`
}

// CommitCVDraft freezes the job's saved draft as the next version.
// expectedCurrent is the committed version the user reviewed and
// draftRevision is the revision of the draft they reviewed; both are
// checked in the same transaction that allocates the version, so a tab
// that autosaved (or committed) in between gets ErrConflict instead of
// silently freezing its own content under this commit. requestID makes a
// retry after a lost response return the original result — that lookup
// happens before the draft checks, so it holds even if the draft was
// edited after the commit. A draft with no visible content is refused
// (ErrInvalid) without consuming a version.
func (s *Service) CommitCVDraft(ctx context.Context, id int64, expectedCurrent int, draftRevision int64, requestID string) (jobs.Job, int, error) {
	res, err := s.CommitCVDraftResult(ctx, id, expectedCurrent, draftRevision, requestID)
	return res.Job, res.Version, err
}

// CommitCVDraftResult is CommitCVDraft with the full result (snapshot,
// current version, replayed flag) for callers that show the user what is
// actually committed.
func (s *Service) CommitCVDraftResult(ctx context.Context, id int64, expectedCurrent int, draftRevision int64, requestID string) (CVCommitResult, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return CVCommitResult{}, err
	}
	if s.profilePath == "" {
		return CVCommitResult{}, errors.New("no data dir configured")
	}
	dir := filepath.Join(filepath.Dir(s.profilePath), "cvs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return CVCommitResult{}, err
	}
	job, version, created, err := s.st.SaveCVSnapshot(ctx, id, maxCVVersions, s.now(),
		expectedCurrent, draftRevision, requestID, cvdoc.RendererRevision,
		func(draftDoc string, version int) (string, string, error) {
			d, err := decodeDoc(draftDoc)
			if err != nil {
				return "", "", err
			}
			if !hasVisibleCVContent(d) {
				return "", "", fmt.Errorf("%w: the CV is empty — add some visible content before saving a version", ErrInvalid)
			}
			raw, err := encodeDoc(d)
			if err != nil {
				return "", "", err
			}
			path := filepath.Join(dir, fmt.Sprintf("job-%d-v%d.md", id, version))
			if err := writeFileAtomic(path, []byte(d.Markdown())); err != nil {
				return "", "", err
			}
			return raw, path, nil
		})
	if errors.Is(err, store.ErrCVLimit) {
		return CVCommitResult{}, fmt.Errorf("%w: this job already has %d CV versions", ErrInvalid, maxCVVersions)
	}
	if errors.Is(err, store.ErrCVDraftMissing) {
		return CVCommitResult{}, fmt.Errorf("%w: save the draft before saving a version", ErrInvalid)
	}
	if err != nil {
		return CVCommitResult{}, notFound(err)
	}
	if created {
		s.logEvent(ctx, "added", fmt.Sprintf("Tailored CV v%d for %q", version, j.Title))
	}
	decorate(&job, s.now(), s.maxKM(ctx))
	// The exact snapshot this request froze, read back from the store:
	// on a replay the editor may hold newer edits, and the current
	// version may be someone else's newer commit — neither is this
	// version's content.
	doc, err := s.versionDocument(ctx, job, version)
	if err != nil {
		return CVCommitResult{}, err
	}
	return CVCommitResult{Job: job, Version: version, CurrentVersion: job.CVVersion,
		Document: doc, Replayed: !created}, nil
}

// writeFileAtomic writes via a private temp file and rename, so a crash
// never leaves a torn CV file at the published path.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".cv-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// ImportCVText parses existing CV text into a reviewable draft document.
func (s *Service) ImportCVText(text string) (cvdoc.Document, error) {
	if len(text) > 500_000 {
		return cvdoc.Document{}, fmt.Errorf("%w: the text is too large to import", ErrInvalid)
	}
	d := cvdoc.ImportText(text)
	if err := d.Validate(); err != nil {
		return cvdoc.Document{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return d, nil
}

// ImportCVJSON parses an exported CV JSON file (the raw file content) into
// a reviewable document, validating it against the schema — an unsupported
// schema version, unknown fields or trailing data are ErrInvalid. It never
// writes anything: the editor applies the document only after the user
// confirms, so a bad file leaves the current draft untouched.
func (s *Service) ImportCVJSON(text string) (cvdoc.Document, error) {
	if len(text) > 1<<20 {
		return cvdoc.Document{}, fmt.Errorf("%w: the file is too large to import", ErrInvalid)
	}
	return decodeDoc(text)
}

// CVKeywordCheck compares a draft against the job description locally.
func (s *Service) CVKeywordCheck(ctx context.Context, id int64, d cvdoc.Document) (cvdoc.KeywordCheck, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return cvdoc.KeywordCheck{}, err
	}
	if err := d.Validate(); err != nil {
		return cvdoc.KeywordCheck{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	jd := j.FullJD
	if jd == "" {
		jd = j.Summary
	}
	return cvdoc.Keywords(d.PlainText(), jd), nil
}

// --- One rendering path for every PDF -------------------------------------
//
// Preview, download, CLI and assisted apply all render through
// RenderDocumentPDF / JobCVPDF, so the PDF the user reviewed is the PDF
// that gets sent. Legacy Markdown versions keep the Markdown renderer.

// SwapPDFRenderer replaces the PDF renderer (tests); returns a restore func.
func SwapPDFRenderer(f func(ctx context.Context, html string) ([]byte, error)) func() {
	orig := renderCVPDF
	renderCVPDF = f
	return func() { renderCVPDF = orig }
}

// pdfSem bounds concurrent renders (hosted mode shares one machine).
var pdfSem = make(chan struct{}, 2)

func renderHTMLPDF(ctx context.Context, html string) ([]byte, error) {
	select {
	case pdfSem <- struct{}{}:
		defer func() { <-pdfSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return renderCVPDF(ctx, html)
}

// RenderDocumentPDF renders a structured document (draft or master).
func (s *Service) RenderDocumentPDF(ctx context.Context, d cvdoc.Document) ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	return renderHTMLPDF(ctx, d.HTML())
}

// JobCVPDF renders a job's committed version (0 = current). Structured
// snapshots render from their frozen document; legacy versions render
// their Markdown exactly as before. It never falls back to the base CV
// or to an unsaved draft.
func (s *Service) JobCVPDF(ctx context.Context, id int64, version int) ([]byte, jobs.Job, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return nil, j, err
	}
	if version == 0 {
		version = j.CVVersion
	}
	if version < 1 || version > j.CVVersion {
		return nil, j, fmt.Errorf("%w: no tailored CV for this job yet", ErrNotFound)
	}
	if sn, ok, err := s.st.CVSnapshotFor(ctx, id, version); err != nil {
		return nil, j, err
	} else if ok {
		d, err := decodeDoc(sn.Doc)
		if err != nil {
			return nil, j, err
		}
		pdf, err := s.RenderDocumentPDF(ctx, d)
		return pdf, j, err
	}
	path := s.resolveDataPath(j.CVPath, "cvs")
	if version != j.CVVersion {
		if s.profilePath == "" {
			return nil, j, errors.New("no data dir configured")
		}
		path = filepath.Join(filepath.Dir(s.profilePath), "cvs", fmt.Sprintf("job-%d-v%d.md", id, version))
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, j, fmt.Errorf("%w: the CV file is gone (%v)", ErrNotFound, err)
	}
	pdf, err := renderHTMLPDF(ctx, markdown.Page(j.Title, markdown.ToHTML(string(b))))
	return pdf, j, err
}

// ImportUploadedCV parses the uploaded base CV into a reviewable draft
// document, using the same text extraction as the upload itself. The
// uploaded file is never modified; unclassified text is preserved by
// cvdoc.ImportText. It returns the document and the extracted text so the
// editor can show exactly what was read.
func (s *Service) ImportUploadedCV(ctx context.Context) (cvdoc.Document, string, string, error) {
	cv, ok, err := s.BaseCV(ctx)
	if err != nil {
		return cvdoc.Document{}, "", "", err
	}
	if !ok {
		return cvdoc.Document{}, "", "", fmt.Errorf("%w: no uploaded CV yet", ErrNotFound)
	}
	data, err := os.ReadFile(cv.Path)
	if err != nil {
		return cvdoc.Document{}, "", "", fmt.Errorf("%w: the uploaded CV file is gone", ErrNotFound)
	}
	kind, err := cvfile.Detect(cv.Name, data)
	if err != nil {
		return cvdoc.Document{}, "", "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	text, err := cvfile.Text(ctx, kind, data)
	if err != nil {
		return cvdoc.Document{}, "", "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	doc, err := s.ImportCVText(text)
	return doc, text, cv.Name, err
}

// DocumentPDFText renders the document through the one PDF path and
// extracts the text back out of that PDF — what an ATS-style parser sees,
// in reading order. It is a check, not a guarantee of acceptance.
func (s *Service) DocumentPDFText(ctx context.Context, d cvdoc.Document) (string, error) {
	pdf, err := s.RenderDocumentPDF(ctx, d)
	if err != nil {
		return "", err
	}
	text, err := cvfile.Text(ctx, cvfile.PDF, pdf)
	if err != nil {
		return "", fmt.Errorf("the exported PDF has no readable text layer: %w", err)
	}
	return text, nil
}
