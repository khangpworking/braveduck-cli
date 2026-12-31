package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/khangpworking/braveduck-cli/internal/service"
)

// Gmail connect/preview/send (owner, local only; service enforces the gate).
// Sending is deliberately only a reviewed board request bound to one preview
// key. There is no CLI, MCP, agent or cron send path.

func (s *server) getGmailStatus(w http.ResponseWriter, r *http.Request) {
	private(w)
	st, err := s.svc.GmailStatus(r.Context())
	reply(w, http.StatusOK, st, err)
}

func (s *server) disconnectGmail(w http.ResponseWriter, r *http.Request) {
	private(w)
	existed, revoked, err := s.svc.DisconnectGmail(r.Context())
	reply(w, http.StatusOK, map[string]bool{"disconnected": existed, "revoked": revoked}, err)
}

// getGmailPreview is read-only: recipient, subject, body and the exact CV
// PDF (name/size/SHA-256) bound by a content hash. ?cv=base|tailored.
func (s *server) getGmailPreview(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	p, err := s.svc.GmailPreviewFor(r.Context(), id, r.URL.Query().Get("cv"))
	reply(w, http.StatusOK, p, err)
}

func (s *server) sendGmailPreview(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req service.GmailSendRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		writeErr(w, http.StatusBadRequest, errors.New("invalid Gmail send request"))
		return
	}
	receipt, err := s.svc.SendGmailPreview(r.Context(), id, req)
	reply(w, http.StatusOK, receipt, err)
}

func (s *server) gmailAttachment(w http.ResponseWriter, r *http.Request) {
	private(w)
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	pdf, name, err := s.svc.GmailReviewPDF(id, r.Header.Get("X-Gmail-Review"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	_, _ = w.Write(pdf)
}
