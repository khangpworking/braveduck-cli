package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/browser"
	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/core/topcv"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Status sync: read the user's own application history on a job site, with
// their saved login, and reflect it on the board. Read-only on the site.

// SyncResult is what one sync did.
type SyncResult struct {
	Platform string `json:"platform"`
	Found    int    `json:"found"`   // applications on the site
	Updated  int    `json:"updated"` // board jobs whose site status changed
	Moved    int    `json:"moved"`   // board jobs moved to Applied
	Added    int    `json:"added"`   // applications that weren't on the board yet
}

// fetchApplications reads the history page with the saved session; swapped
// in tests.
var fetchApplications = func(ctx context.Context, s *Service) ([]topcv.Application, error) {
	reg, _, err := s.setup()
	if err != nil {
		return nil, err
	}
	p, err := reg.Get("topcv")
	if err != nil {
		return nil, err
	}
	sess, seed, err := s.PlatformSession(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	b, cleanup, err := browser.Open(ctx, p, sess, seed)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	pg, err := browser.NewPage(b, sess)
	if err != nil {
		return nil, err
	}
	pg = pg.Context(ctx)
	if err := pg.Navigate(topcv.HistoryURL); err != nil {
		return nil, err
	}
	_ = pg.Timeout(30 * time.Second).WaitLoad()
	info, err := pg.Info()
	if err != nil {
		return nil, err
	}
	if strings.Contains(info.URL, "/login") {
		_ = s.st.SetSessionStatus(ctx, p.ID, store.SessionExpired, "", s.now())
		return nil, notConnectedExpired(p.Name, p.ID)
	}
	res, err := pg.Timeout(15 * time.Second).Eval(topcv.ExtractJS)
	if err != nil {
		return nil, fmt.Errorf("reading the history page: %w", err)
	}
	return topcv.Parse(res.Value.Str())
}

// takeSyncTurn waits until no other TopCV sync of this board runs (the
// scheduler, the board's Sync button and the check after an assisted apply
// can start one together; two at once would add a new application twice).
// The returned func ends the turn.
func (s *Service) takeSyncTurn(ctx context.Context) (func(), error) {
	select {
	case s.syncTurn <- struct{}{}:
		return func() { <-s.syncTurn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func notConnectedExpired(name, id string) error {
	return fmt.Errorf("%w: your %s login has expired — run: braveduck login %s", ErrNotFound, name, id)
}

// SyncTopCV reads the user's TopCV application history and updates the board:
// each application's TopCV status is recorded, jobs still in Saved/Waiting
// move to Applied, and applications not on the board yet are added (Applied).
func (s *Service) SyncTopCV(ctx context.Context) (SyncResult, error) {
	release, err := s.takeSyncTurn(ctx)
	if err != nil {
		return SyncResult{Platform: "topcv"}, err
	}
	defer release()
	return s.syncTopCV(ctx)
}

// syncTopCVIfIdle is the scheduled or panel-started sync: like any source
// already running (R-CRW06), a second one is refused rather than queued.
func (s *Service) syncTopCVIfIdle(ctx context.Context) (SyncResult, error) {
	select {
	case s.syncTurn <- struct{}{}:
	default:
		return SyncResult{Platform: "topcv"}, ErrCrawlRunning
	}
	defer func() { <-s.syncTurn }()
	return s.syncTopCV(ctx)
}

func (s *Service) syncTopCV(ctx context.Context) (SyncResult, error) {
	res := SyncResult{Platform: "topcv"}
	apps, err := fetchApplications(ctx, s)
	if err != nil {
		_ = s.ReportCrawl(ctx, "topcv-sync", false, err.Error())
		return res, err
	}
	res.Found = len(apps)

	all, err := s.st.List(ctx, store.ListFilter{})
	if err != nil {
		return res, err
	}
	topcvOn := s.SourceOn(ctx, "topcv")
	byTopcvID := map[string]jobs.Job{}
	board := &dupIndex{keys: map[string][]jobs.Job{}}
	for _, j := range all {
		if id := topcv.JobIDFromURL(j.URL); id != "" {
			byTopcvID[id] = j
		}
		board.add(j)
	}

	for _, a := range apps {
		status := a.Status()
		detail := strings.TrimSpace(strings.TrimSpace(a.StatusText + " " + bracket(a.StatusTime)))
		nj := jobs.Job{
			Title: a.Title, Company: a.Company, URL: a.URL, DiscoverySource: "topcv",
			TopcvStatus: status, ApplyMethod: "platform", ApplyState: jobs.ApplySent, ApplyDetail: detail,
		}
		j, onBoard := byTopcvID[a.JobID]
		if !onBoard {
			// The same job pasted without its TopCV link (e.g. as text) is
			// the one applied to: update it rather than add a second card.
			// Only a card with no TopCV link of its own: one linking to
			// another TopCV job is a different job.
			for _, d := range board.find(nj) {
				if topcv.JobIDFromURL(d.URL) == "" {
					j, onBoard = d, true
					break
				}
			}
		}
		if !onBoard {
			if !topcvOn {
				continue // TopCV is off: keep its jobs' statuses current, add none
			}
			if d := a.AppliedDate(); d != "" {
				nj.ExpiresAt = jobs.AppliedPrefix + d // the apply-silence clock
			}
			saved, err := s.addQuiet(ctx, nj)
			if err != nil {
				continue // e.g. the same URL was added meanwhile
			}
			board.add(saved)
			if _, err := s.markApplied(ctx, saved, a.AppliedDate()); err == nil {
				res.Added++
			}
			continue
		}
		if j.TopcvStatus != status || j.ApplyDetail != detail {
			if err := s.st.SetTopcvStatus(ctx, j.ID, status, detail, s.now()); err == nil {
				res.Updated++
			}
		}
		// Moving to Applied starts the no-answer clock, from the day TopCV
		// says it was sent (else today).
		if moved, err := s.markApplied(ctx, j, a.AppliedDate()); err == nil && moved {
			res.Moved++
		}
	}

	_ = s.ReportCrawl(ctx, "topcv-sync", true, "")
	if res.Added+res.Updated+res.Moved > 0 {
		s.logEvent(ctx, "moved", fmt.Sprintf("TopCV sync: %d updated, %d moved to Applied, %d added", res.Updated, res.Moved, res.Added))
	}
	return res, nil
}

func bracket(s string) string {
	if s == "" {
		return ""
	}
	return "(" + s + ")"
}

func strPtr(s string) *string { return &s }
