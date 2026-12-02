package service

import (
	"context"
	"testing"
	"time"
)

// R-CRW05: the TopCV sync is skipped while there's no live TopCV login, and
// a skipped source isn't reported as failing, even once its last run is old.
func TestSkippedSyncNotFlagged(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	start := time.Now()
	s.now = func() time.Time { return start }
	if err := s.ReportCrawl(ctx, TopCVSyncSource, true, ""); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return start.Add(30 * 24 * time.Hour) } // no login since
	v, _ := s.CrawlStatus(ctx)
	for _, src := range v.Sources {
		if src.Name == TopCVSyncSource && !src.Healthy {
			t.Fatal("TopCV sync with no login to sync flagged as unhealthy")
		}
	}
}

// A failure with no reason is still a failure: the next failure isn't
// logged again (R-CRW08).
func TestBlankFailureCountsAsFailing(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	s.ReportCrawl(ctx, "fb-watcher", true, "")
	s.ReportCrawl(ctx, "fb-watcher", false, "  ")
	s.ReportCrawl(ctx, "fb-watcher", false, "  ")
	evs, _ := s.Activity(ctx, 50)
	n := 0
	for _, e := range evs {
		if e.Type == "error" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d failure lines for two failures in a row, want 1", n)
	}
}
