package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Keep rendered bytes for the review: Chromium stamps every print with a
// new timestamp. At confirmation check the original input and reuse the
// reviewed output rather than printing another PDF.
type gmailReview struct {
	preview        GmailPreview
	pdf            []byte
	source, sender [32]byte
	expires        time.Time
}
type gmailReviews struct {
	sync.Mutex
	entries []gmailReview
}

func (s *Service) rememberReview(r gmailReview) {
	s.gmail.Lock()
	defer s.gmail.Unlock()
	if len(s.gmail.entries) >= 8 {
		s.gmail.entries[0] = gmailReview{}
		s.gmail.entries = s.gmail.entries[1:]
	}
	s.gmail.entries = append(s.gmail.entries, r)
}

func (s *Service) reviewByKey(key string) (gmailReview, bool) {
	s.gmail.Lock()
	defer s.gmail.Unlock()
	for _, r := range s.gmail.entries {
		if key == r.preview.PreviewKey && s.now().Before(r.expires) {
			return r, true
		}
	}
	return gmailReview{}, false
}

// Include the current version even when the automatic selection chose the
// base CV, so committing a tailored CV invalidates an open confirmation.
func (s *Service) gmailSource(ctx context.Context, j jobs.Job, source string) ([32]byte, error) {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode([]any{j.ID, j.DraftEmail, j.ContactEmail, j.CVVersion, source})
	var path string
	switch source {
	case "base":
		cv, ok, err := s.BaseCV(ctx)
		if err != nil {
			return [32]byte{}, err
		}
		if !ok {
			return [32]byte{}, fmt.Errorf("%w: upload a CV first", ErrInvalid)
		}
		_ = enc.Encode([]string{cv.Name, cv.Kind, cv.UploadedAt})
		path = cv.Path
	case "tailored":
		if j.CVVersion < 1 {
			return [32]byte{}, fmt.Errorf("%w: no tailored CV for this job yet", ErrInvalid)
		}
		sn, ok, err := s.st.CVSnapshotFor(ctx, j.ID, j.CVVersion)
		if err != nil {
			return [32]byte{}, err
		}
		if ok {
			_ = enc.Encode(sn.Doc)
		} else {
			_ = enc.Encode(j.Title)
			path = s.resolveDataPath(j.CVPath, "cvs")
		}
	default:
		return [32]byte{}, fmt.Errorf("%w: invalid CV choice", ErrInvalid)
	}
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return [32]byte{}, fmt.Errorf("%w: CV unavailable", ErrInvalid)
		}
		h.Write(raw)
	}
	return [32]byte(h.Sum(nil)), nil
}

var (
	ErrGmailStale   = errors.New("The review expired or changed. Open a new preview.")
	ErrGmailUnknown = errors.New("Delivery is not confirmed. Check Gmail Sent before taking any further action.")
)

func (s *Service) checkReview(ctx context.Context, r gmailReview) (jobs.Job, store.GmailConnection, error) {
	p := r.preview
	j, err := s.GetJob(ctx, p.JobID)
	if err != nil {
		return j, store.GmailConnection{}, err
	}
	c, err := s.st.GetGmailConnection(ctx)
	if err != nil || c.Scope != GmailSendScope || sha256.Sum256(c.TokenEnc) != r.sender || !jobs.IsOpen(j.Status) || j.DraftStatus != DraftReady || !s.now().Before(r.expires) {
		return j, c, ErrGmailStale
	}
	source, err := s.gmailSource(ctx, j, p.CV.Source)
	if err != nil || source != r.source || GmailContentHash(p) != p.ContentHash || fmt.Sprintf("%x", sha256.Sum256(r.pdf)) != p.CV.SHA256 {
		return j, c, ErrGmailStale
	}
	return j, c, nil
}

// Only the authenticated board has a confirmation route. A receipt may
// be replayed after restart, but an in-flight request is never repeated.
func (s *Service) SendGmailPreview(ctx context.Context, id int64, req GmailSendRequest) (GmailSendReceipt, error) {
	var zero GmailSendReceipt
	if err := s.gmailOwnerGate(); err != nil {
		return zero, err
	}
	if !req.Confirmed || req.PreviewKey == "" || req.ContentHash == "" {
		return zero, fmt.Errorf("%w: confirm one reviewed message", ErrInvalid)
	}
	prior, err := s.st.GetGmailSend(ctx, req.PreviewKey)
	if err == nil {
		if prior.JobID != id || prior.ContentHash != req.ContentHash {
			return zero, ErrGmailStale
		}
		if prior.Status == "rejected" {
			return zero, ErrGmailStale
		}
		if prior.Status != "sent" {
			return zero, ErrGmailUnknown
		}
		return GmailSendReceipt{PreviewKey: prior.PreviewKey, MessageID: prior.MessageID, SentAt: prior.SentAt}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return zero, err
	}
	r, ok := s.reviewByKey(req.PreviewKey)
	p := r.preview
	if !ok || !p.Connected || p.JobID != id || req.ContentHash != p.ContentHash || req.CVSource != p.CV.Source {
		return zero, ErrGmailStale
	}
	_, c, err := s.checkReview(ctx, r)
	if err != nil {
		return zero, err
	}
	sealed, err := s.gmailUnseal(c)
	if err != nil || sealed.Scope != GmailSendScope {
		return zero, ErrGmailStale
	}
	clientID, secret, configured := gmailClientCreds()
	if !configured {
		return zero, ErrGmailStale
	}
	raw, err := gmailMIME(p, r.pdf)
	if err != nil {
		return zero, err
	}
	access, err := gmailRefreshAccessToken(ctx, clientID, secret, sealed.RefreshToken)
	if err != nil {
		return zero, err
	}
	j, c, err := s.checkReview(ctx, r)
	if err != nil {
		return zero, err
	}
	claimed, err := s.st.ReserveGmailSend(ctx, p.PreviewKey, p.ContentHash, j, c.TokenEnc)
	if err != nil {
		return zero, err
	}
	if !claimed {
		return zero, ErrGmailUnknown
	}

	// Never replay the POST. Keep the claim on timeout, ambiguous response
	// or process exit. Use an independent deadline for local receipt writes.
	messageID, rejected, err := gmailSendRaw(ctx, access, raw)
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err != nil {
		if rejected && s.st.RejectGmailSend(save, p.PreviewKey) == nil {
			return zero, err
		}
		return zero, ErrGmailUnknown
	}
	now := s.now()
	moved, err := s.st.CompleteGmailSend(save, p.PreviewKey, messageID, now, j, s.lanePatch(j, jobs.StageApplied, "", Patch{}))
	if err != nil {
		return zero, ErrGmailUnknown
	}
	if moved {
		s.logEvent(save, "moved", fmt.Sprintf("Gmail accepted an application for job #%d", id))
	}
	return GmailSendReceipt{PreviewKey: p.PreviewKey, MessageID: messageID, SentAt: now.UTC().Format(time.RFC3339), JobChanged: !moved}, nil
}

// GmailReviewPDF serves the exact bytes shown in an active owner review.
func (s *Service) GmailReviewPDF(id int64, key string) ([]byte, string, error) {
	if err := s.gmailOwnerGate(); err != nil {
		return nil, "", err
	}
	r, ok := s.reviewByKey(strings.TrimSpace(key))
	if !ok || r.preview.JobID != id {
		return nil, "", ErrGmailStale
	}
	return r.pdf, r.preview.CV.Name, nil
}
