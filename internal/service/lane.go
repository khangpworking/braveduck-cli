package service

import (
	"context"
	"strings"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
)

// lanePatch adds to p a move of job before to lane to, with the side effects
// every lane move gets, whoever makes it (the board, the CLI, MCP, the TopCV
// sync, a sent email draft, a confirmed apply):
//
//   - Saved, Waiting or Closed to Applied starts the no-answer clock
//     (R-PIP03): the applied date is appliedOn (YYYY-MM-DD) when known, else
//     today. From Saved or Waiting an applied date the job already has is
//     kept; from Closed it is a new application, so the countdown starts
//     again (owner decision 2026-12-02). The posting's deadline is set aside
//     while the applied date holds expires_at.
//   - Leaving Applied (or Interview, Offer) for Saved, Waiting or Closed
//     puts that deadline back (owner decision 2026-12-02), so a mistaken
//     move or an Undo doesn't lose the posting's closing date.
//   - Applying again drops a follow-up recorded for an earlier application,
//     so Today counts from the applied date again (R-PIP07, R-PIP08).
//   - A job the sweep closed that moves out of Closed is kept (R-PIP05), so
//     the next sweep doesn't close it again, unless the same edit sets keep.
//
// to must be a valid lane (jobs.ValidStage).
func (s *Service) lanePatch(before jobs.Job, to, appliedOn string, p Patch) Patch {
	p.Status = &to
	if p.Keep == nil && to != jobs.StageClosed && before.Status == jobs.StageClosed && strings.Contains(before.Notes, sweptNote) {
		keep := true
		p.Keep = &keep
	}
	applying := to == jobs.StageApplied && (jobs.IsOpen(before.Status) || before.Status == jobs.StageClosed)
	hasApplied := jobs.ParseExpiry(before.ExpiresAt).Kind == jobs.KindApplied
	given := p.ExpiresAt != nil && jobs.ParseExpiry(*p.ExpiresAt).Kind == jobs.KindApplied // the same edit names the date
	if applying && !given && (before.Status == jobs.StageClosed || !hasApplied) {
		if appliedOn == "" {
			appliedOn = s.now().Format("2006-01-02")
		}
		anchor := jobs.AppliedPrefix + appliedOn
		p.ExpiresAt = &anchor
	}
	if applying && !hasApplied && p.ExpiresAt != nil && p.DeadlineBeforeApplied == nil {
		deadline := before.ExpiresAt
		p.DeadlineBeforeApplied = &deadline
	}
	leaving := (jobs.IsOpen(to) || to == jobs.StageClosed) && !jobs.IsOpen(before.Status) && to != before.Status
	if leaving && hasApplied && p.ExpiresAt == nil {
		deadline, none := before.DeadlineBeforeApplied, ""
		p.ExpiresAt, p.DeadlineBeforeApplied = &deadline, &none
	}
	if applying && before.FollowupSentAt != "" {
		none := ""
		p.FollowupSentAt = &none
	}
	return p
}

// markApplied moves job j to Applied (when it is still Saved or Waiting) with
// the move's side effects, without an activity line of its own: the caller
// logs what happened. appliedOn is the applied date when known.
func (s *Service) markApplied(ctx context.Context, j jobs.Job, appliedOn string) (moved bool, err error) {
	if !jobs.IsOpen(j.Status) {
		return false, nil
	}
	if err := s.st.Patch(ctx, j.ID, s.lanePatch(j, jobs.StageApplied, appliedOn, Patch{}), s.now()); err != nil {
		return false, notFound(err)
	}
	return true, nil
}
