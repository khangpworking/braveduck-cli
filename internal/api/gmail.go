package api

import "net/http"

// Gmail connect/preview (owner, local only; service enforces the gate).
// There is deliberately no send route: R-DOC05 forbids braveduck sending
// application email, so the board can only show status, disconnect, and
// preview exactly what would be sent. Connecting happens in the CLI
// (loopback OAuth), never through this API.

func (s *server) getGmailStatus(w http.ResponseWriter, r *http.Request) {
	st, err := s.svc.GmailStatus(r.Context())
	reply(w, http.StatusOK, st, err)
}

func (s *server) disconnectGmail(w http.ResponseWriter, r *http.Request) {
	existed, revoked, err := s.svc.DisconnectGmail(r.Context())
	reply(w, http.StatusOK, map[string]bool{"disconnected": existed, "revoked": revoked}, err)
}

// getGmailPreview is read-only: recipient, subject, body and the exact CV
// PDF (name/size/SHA-256) bound by a content hash. ?cv=base|tailored.
func (s *server) getGmailPreview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	p, err := s.svc.GmailPreviewFor(r.Context(), id, r.URL.Query().Get("cv"))
	reply(w, http.StatusOK, p, err)
}
