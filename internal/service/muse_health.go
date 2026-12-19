package service

import (
	"context"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Report discovery health from the owner's actual scans. Neither a successful
// visibility check nor another board's watcher can mask a missed Muse run.
func (s *Service) museCrawlHealth(ctx context.Context, now time.Time) (store.CrawlSource, error) {
	row := store.CrawlSource{Name: "facebook", Healthy: true}
	minutes, err := s.museMinutes(ctx)
	if err != nil {
		return row, err
	}
	enabled := minutes > 0 && s.SourceOn(ctx, "facebook") && !s.noSearchTerms(ctx)
	groups, err := s.st.FBGroups(ctx)
	if err != nil {
		return row, err
	}
	limit := max(store.StaleAfter, 2*time.Duration(minutes)*time.Minute)
	var latest time.Time
	for _, g := range groups {
		state, err := s.museState(ctx, g.Key, MuseGroup)
		if err != nil {
			return row, err
		}
		if state.attempt.After(latest) {
			latest = state.attempt
		}
		if !enabled || g.Paused || g.Visibility == FBPrivate {
			continue
		}
		if !s.musePublic(g, now) {
			added, _ := time.Parse(time.RFC3339, g.AddedAt)
			if g.Visibility == FBChecking && now.Sub(added) < MuseOverdueGrace {
				continue
			}
			row.Healthy = false
			row.LastError = "Facebook group visibility needs verification"
			continue
		}
		summary := state.summary
		if state.attempt.IsZero() {
			checked, _ := time.Parse(time.RFC3339, g.CheckedAt)
			if now.Sub(checked) > MuseOverdueGrace {
				row.Healthy = false
				row.LastError = "Waiting for a first Muse scan"
			}
			continue
		}
		if summary.PendingScanID != "" && summary.PendingSince != nil && now.Sub(*summary.PendingSince) <= MuseOverdueGrace {
			if summary.LastSuccessEnd != nil && now.Sub(*summary.LastSuccessEnd) > limit {
				row.Healthy = false
				row.LastError = "Muse scan overdue"
			}
			continue
		}
		if !summary.LastComplete || summary.PendingScanID != "" {
			row.Healthy = false
			row.LastError = "A Muse scan did not finish"
		} else if now.Sub(state.attempt) > limit {
			row.Healthy = false
			row.LastError = "Muse scan overdue"
		}
	}
	if !latest.IsZero() {
		row.LastRun = latest.UTC().Format(time.RFC3339)
	}
	return row, nil
}

// MuseHealthy gives the scanner monitor one aggregate signal without
// disclosing board settings, group results or failure details.
func (s *Service) MuseHealthy(ctx context.Context) bool {
	row, err := s.museCrawlHealth(ctx, s.now())
	return err == nil && row.Healthy
}
