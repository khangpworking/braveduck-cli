package service

import (
	"context"
	"errors"

	"github.com/khangpworking/braveduck-cli/internal/core/errreport"
)

// reportJob sends a failed scheduled run (a crawler, the TopCV sync, Jev
// rating) to error reports, tagged with the job and the site. Outcomes that
// are not bugs stay out: the board shutting down, a source turned off or
// already running, nothing to search for, no login, an empty profile.
func reportJob(ctx context.Context, source string, err error) {
	if err == nil || ctx.Err() != nil || errors.Is(err, context.Canceled) ||
		errors.Is(err, ErrCrawlRunning) || errors.Is(err, ErrNoQueries) ||
		errors.Is(err, ErrInvalid) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrProfileEmpty) {
		return
	}
	job, site := "crawl", source
	switch source {
	case TopCVSyncSource:
		job, site = "topcv-sync", "topcv"
	case JevRateSource:
		job, site = "jev-rate", "jev"
	}
	errreport.CaptureJob(err, job, site)
}
