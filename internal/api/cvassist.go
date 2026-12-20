package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/khangpworking/braveduck-cli/internal/service"
)

// AI Tailor CV routes (R-DOC06 narrow exception, approved 2026-12-20).
// Behind the existing per-run token and hosted tenant boundary, private
// no-store including failures. Generation never mutates a CV.

func aiReply(w http.ResponseWriter, v any, err error) {
	if err == nil {
		writeJSON(w, http.StatusOK, v)
		return
	}
	var aiErr *service.AIError
	if errors.As(err, &aiErr) {
		writeJSON(w, aiErr.Status, ErrorReply{Error: aiErr.Msg, Code: aiErr.Code})
		return
	}
	reply(w, 0, nil, err)
}

// decodeAI reads a JSON body capped at 1 MiB, answering 413 when the
// board request bound is exceeded and 400 for malformed input.
func decodeAI(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeJSON(w, http.StatusRequestEntityTooLarge,
				ErrorReply{Error: "the request is too large", Code: "oversized"})
			return false
		}
		writeJSON(w, http.StatusBadRequest, ErrorReply{Error: err.Error(), Code: "invalid"})
		return false
	}
	return true
}

func (s *server) cvAICapabilities(w http.ResponseWriter, r *http.Request) {
	private(w)
	out, err := s.svc.CVAssistCapabilities(r.Context())
	aiReply(w, out, err)
}

func (s *server) cvAIPreviewJob(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in service.CVAssistPreviewRequest
	if !decodeAI(w, r, &in) {
		return
	}
	out, err := s.svc.CVAssistPreviewFor(r.Context(), id, in)
	aiReply(w, out, err)
}

func (s *server) cvAIPreviewMaster(w http.ResponseWriter, r *http.Request) {
	private(w)
	var in service.CVAssistPreviewRequest
	if !decodeAI(w, r, &in) {
		return
	}
	out, err := s.svc.CVAssistPreviewFor(r.Context(), 0, in)
	aiReply(w, out, err)
}

func (s *server) cvAISuggestJob(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in CVAssistSuggestRequest
	if !decodeAI(w, r, &in) {
		return
	}
	out, err := s.svc.CVAssistSuggest(r.Context(), id, in.PreviewID, in.Confirmed)
	aiReply(w, out, err)
}

func (s *server) cvAISuggestMaster(w http.ResponseWriter, r *http.Request) {
	private(w)
	var in CVAssistSuggestRequest
	if !decodeAI(w, r, &in) {
		return
	}
	out, err := s.svc.CVAssistSuggest(r.Context(), 0, in.PreviewID, in.Confirmed)
	aiReply(w, out, err)
}

func (s *server) cvAICheckReview(w http.ResponseWriter, r *http.Request) {
	private(w)
	var id int64
	if r.PathValue("id") != "" {
		var ok bool
		id, ok = pathID(w, r)
		if !ok {
			return
		}
	}
	var in struct {
		ReviewID string `json:"review_id"`
	}
	if !decodeAI(w, r, &in) {
		return
	}
	aiReply(w, struct{}{}, s.svc.CVAssistCheckReview(r.Context(), id, in.ReviewID))
}
