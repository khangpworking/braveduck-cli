package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
	"github.com/khangpworking/braveduck-cli/internal/service"
)

// The structured CV builder: master document, per-job drafts, committed
// versions, preview and export. All of it sits behind the same board token
// (and, hosted, the same per-user board) as every other /api route, and
// responses are private/no-store.

func private(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-store")
}

func (s *server) getMasterCV(w http.ResponseWriter, r *http.Request) {
	private(w)
	out, err := s.svc.MasterCV(r.Context())
	reply(w, http.StatusOK, out, err)
}

func (s *server) putMasterCV(w http.ResponseWriter, r *http.Request) {
	private(w)
	var in CVDocSaveRequest
	if !decode(w, r, &in) {
		return
	}
	out, err := s.svc.SaveMasterCV(r.Context(), in.Document, in.Revision)
	reply(w, http.StatusOK, out, err)
}

func (s *server) getJobCVDraft(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	out, err := s.svc.JobCVDraft(r.Context(), id, r.URL.Query().Get("source"))
	reply(w, http.StatusOK, out, err)
}

func (s *server) putJobCVDraft(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in CVDocSaveRequest
	if !decode(w, r, &in) {
		return
	}
	out, err := s.svc.SaveJobCVDraft(r.Context(), id, in.Document, in.Revision)
	reply(w, http.StatusOK, out, err)
}

func (s *server) commitCVDraft(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in CVCommitRequest
	if !decode(w, r, &in) {
		return
	}
	res, err := s.svc.CommitCVDraftResult(r.Context(), id, in.ExpectedCurrent, in.DraftRevision, in.RequestID)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	writeJSON(w, http.StatusOK, CVCommitReply{Job: res.Job, Version: res.Version,
		CurrentVersion: res.CurrentVersion, Document: res.Document, Replayed: res.Replayed})
}

func (s *server) listCVVersions(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	out, err := s.svc.CVVersions(r.Context(), id)
	reply(w, http.StatusOK, out, err)
}

func (s *server) getCVVersion(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	version, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || version < 1 {
		writeErr(w, http.StatusBadRequest, errors.New("bad version"))
		return
	}
	doc, info, err := s.svc.CVVersionDocument(r.Context(), id, version)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	writeJSON(w, http.StatusOK, CVVersionReply{Document: doc, Info: info})
}

func writePDF(w http.ResponseWriter, pdf []byte, filename string, inline bool) {
	private(w)
	w.Header().Set("Content-Type", "application/pdf")
	disp := "attachment"
	if inline {
		disp = "inline"
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`%s; filename="%s"`, disp, filename))
	_, _ = w.Write(pdf)
}

func pdfErr(w http.ResponseWriter, err error) {
	if errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrInvalid) {
		reply(w, 0, nil, err)
		return
	}
	writeErr(w, http.StatusServiceUnavailable, errors.New("couldn't make the PDF (browser unavailable): "+err.Error()))
}

// previewCVDoc renders the exact PDF for the document in the request body
// (the editor's current draft/master). Nothing is saved.
func (s *server) previewCVDoc(w http.ResponseWriter, r *http.Request) {
	var in CVDocSaveRequest
	if !decode(w, r, &in) {
		return
	}
	pdf, err := s.svc.RenderDocumentPDF(context.WithoutCancel(r.Context()), in.Document)
	if err != nil {
		pdfErr(w, err)
		return
	}
	writePDF(w, pdf, "cv-preview.pdf", true)
}

func (s *server) masterCVPDF(w http.ResponseWriter, r *http.Request) {
	state, err := s.svc.MasterCV(r.Context())
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if !state.Exists {
		reply(w, 0, nil, fmt.Errorf("%w: no master CV yet", service.ErrNotFound))
		return
	}
	pdf, err := s.svc.RenderDocumentPDF(context.WithoutCancel(r.Context()), state.Document)
	if err != nil {
		pdfErr(w, err)
		return
	}
	writePDF(w, pdf, "cv-master.pdf", false)
}

func (s *server) jobCVDraftPDF(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	state, err := s.svc.JobCVDraft(r.Context(), id, "")
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if !state.Exists {
		reply(w, 0, nil, fmt.Errorf("%w: no draft for this job yet", service.ErrNotFound))
		return
	}
	pdf, err := s.svc.RenderDocumentPDF(context.WithoutCancel(r.Context()), state.Document)
	if err != nil {
		pdfErr(w, err)
		return
	}
	writePDF(w, pdf, fmt.Sprintf("cv-job-%d-draft.pdf", id), false)
}

func (s *server) jobCVVersionPDF(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	version, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || version < 1 {
		writeErr(w, http.StatusBadRequest, errors.New("bad version"))
		return
	}
	pdf, _, err := s.svc.JobCVPDF(context.WithoutCancel(r.Context()), id, version)
	if err != nil {
		pdfErr(w, err)
		return
	}
	writePDF(w, pdf, fmt.Sprintf("cv-job-%d-v%d.pdf", id, version), r.URL.Query().Get("inline") == "1")
}

// exportCVDoc downloads a document as editable JSON (with schema version)
// or readable Markdown. The document travels in the request so unsaved
// drafts export exactly what the user sees.
func (s *server) exportCVDoc(w http.ResponseWriter, r *http.Request) {
	var in CVExportRequest
	if !decode(w, r, &in) {
		return
	}
	doc := in.Document
	doc.Normalize()
	if err := doc.Validate(); err != nil {
		reply(w, 0, nil, fmt.Errorf("%w: %v", service.ErrInvalid, err))
		return
	}
	private(w)
	switch in.Format {
	case "json":
		b, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="cv.json"`)
		_, _ = w.Write(append(b, '\n'))
	case "markdown":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="cv.md"`)
		_, _ = w.Write([]byte(doc.Markdown()))
	default:
		writeErr(w, http.StatusBadRequest, errors.New("format must be json or markdown"))
	}
}

// importCVText parses pasted/extracted text into a reviewable document.
func (s *server) importCVText(w http.ResponseWriter, r *http.Request) {
	private(w)
	var in CVImportRequest
	if !decode(w, r, &in) {
		return
	}
	// An exported CV JSON pasted/filed through the text import must be
	// schema-validated as JSON, not flattened into "Imported text".
	if trimmed := strings.TrimSpace(in.Text); strings.HasPrefix(trimmed, "{") && strings.Contains(trimmed, `"schema_version"`) {
		doc, err := s.svc.ImportCVJSON(in.Text)
		reply(w, http.StatusOK, CVImportReply{Document: doc}, err)
		return
	}
	doc, err := s.svc.ImportCVText(in.Text)
	reply(w, http.StatusOK, CVImportReply{Document: doc}, err)
}

// importCVJSON validates an exported CV JSON file (raw content in Text)
// and returns the document for review. Nothing is saved: the editor
// applies it only after the user confirms, so a wrong schema version or
// invalid file (400) leaves the current draft untouched.
func (s *server) importCVJSON(w http.ResponseWriter, r *http.Request) {
	private(w)
	var in CVImportRequest
	if !decode(w, r, &in) {
		return
	}
	doc, err := s.svc.ImportCVJSON(in.Text)
	reply(w, http.StatusOK, CVImportReply{Document: doc}, err)
}

func (s *server) cvKeywords(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in CVDocSaveRequest
	if !decode(w, r, &in) {
		return
	}
	out, err := s.svc.CVKeywordCheck(r.Context(), id, in.Document)
	reply(w, http.StatusOK, out, err)
}

var _ = cvdoc.SchemaVersion

// importUploadedCV parses the uploaded base CV into a reviewable document.
func (s *server) importUploadedCV(w http.ResponseWriter, r *http.Request) {
	private(w)
	doc, text, source, err := s.svc.ImportUploadedCV(r.Context())
	reply(w, http.StatusOK, CVImportReply{Document: doc, Text: text, Source: source}, err)
}

// cvPDFText shows the text extracted from the exact exported PDF.
func (s *server) cvPDFText(w http.ResponseWriter, r *http.Request) {
	private(w)
	var in CVDocSaveRequest
	if !decode(w, r, &in) {
		return
	}
	text, err := s.svc.DocumentPDFText(context.WithoutCancel(r.Context()), in.Document)
	if err != nil {
		pdfErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, CVPDFTextReply{Text: text})
}
