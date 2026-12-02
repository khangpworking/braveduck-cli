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
//   - Saved or Waiting to Applied starts the no-answer clock (R-PIP03): the
//     applied date is appliedOn (YYYY-MM-DD) when known, else today, unless
//     the job already has one.
//   - Applying again (Saved or Waiting to Applied) drops a follow-up
//     recorded for an earlier application, so Today counts from the
//     applied date again (R-PIP07, R-PIP08).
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
	given := p.ExpiresAt != nil && jobs.ParseExpiry(*p.ExpiresAt).Kind == jobs.KindApplied // the same edit names the date
	if to == jobs.StageApplied && jobs.IsOpen(before.Status) && !given && jobs.ParseExpiry(before.ExpiresAt).Kind != jobs.KindApplied {
		if appliedOn == "" {
			appliedOn = s.now().Format("2006-01-02")
		}
		anchor := jobs.AppliedPrefix + appliedOn
		p.ExpiresAt = &anchor
	}
	if to == jobs.StageApplied && jobs.IsOpen(before.Status) && before.FollowupSentAt != "" {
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
