package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/topcv"
)

func TestSyncTopCV(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	saved, _ := s.AddJob(ctx, NewJob{Title: "Senior Marketing Executive", URL: "https://www.topcv.vn/viec-lam/senior-marketing-executive/2193898.html"})
	interview, _ := s.AddJob(ctx, NewJob{Title: "MarTech", URL: "https://www.topcv.vn/brand/vus/tuyen-dung/martech-j2190001.html"})
	s.SetStatus(ctx, interview.ID, "interview")

	orig := fetchApplications
	t.Cleanup(func() { fetchApplications = orig })
	fetchApplications = func(context.Context, *Service) ([]topcv.Application, error) {
		return []topcv.Application{
			{JobID: "2193898", Title: "Senior Marketing Executive", StatusText: "TopCV đã nhắc NTD", StatusTime: "22-06-2026"},
			{JobID: "2190001", Title: "MarTech", Viewed: true, StatusText: "NTD đã xem CV"},
			{JobID: "2176176", Title: "AI Content Operator", Company: "Vinh Cara",
				URL: "https://www.topcv.vn/viec-lam/ai-content-operator/2176176.html", AppliedAt: "2026-06-12 22:46:00", Viewed: true},
		}, nil
	}

	res, err := s.SyncTopCV(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Found != 3 || res.Added != 1 || res.Moved != 1 || res.Updated != 2 {
		t.Fatalf("result = %+v", res)
	}
	j, _ := s.GetJob(ctx, saved.ID)
	if j.Status != "applied" || j.TopcvStatus != topcv.StatusSent || !strings.Contains(j.ApplyDetail, "(22-06-2026)") {
		t.Fatalf("saved job after sync = status %q topcv %q detail %q", j.Status, j.TopcvStatus, j.ApplyDetail)
	}
	if !strings.HasPrefix(j.ExpiresAt, "applied:") {
		t.Fatalf("moved to Applied without starting the no-answer clock: expires_at %q", j.ExpiresAt)
	}
	if j, _ := s.GetJob(ctx, interview.ID); j.Status != "interview" || j.TopcvStatus != topcv.StatusSeen {
		t.Fatalf("a job already past Applied must not move back: %q / %q", j.Status, j.TopcvStatus)
	}
	added, _ := s.ListJobs(ctx, ListFilter{Status: "applied", Source: "topcv"})
	var found bool
	for _, a := range added {
		if a.Title == "AI Content Operator" {
			found = a.ExpiresAt == "applied:2026-06-12" && a.TopcvStatus == topcv.StatusSeen
		}
	}
	if !found {
		t.Fatalf("missing application not added correctly: %+v", added)
	}

	// Idempotent: a second sync changes nothing.
	if res, _ := s.SyncTopCV(ctx); res.Added+res.Moved+res.Updated != 0 {
		t.Fatalf("second sync = %+v", res)
	}

	fetchApplications = func(context.Context, *Service) ([]topcv.Application, error) {
		return nil, errors.New("timeout")
	}
	if _, err := s.SyncTopCV(ctx); err == nil {
		t.Fatal("failure not returned")
	}
	v, _ := s.CrawlStatus(ctx)
	for _, src := range v.Sources {
		if src.Name == "topcv-sync" && src.Healthy {
			t.Fatal("failed sync shown as healthy")
		}
	}
}

// An application to a job the user pasted without its TopCV link updates
// that card instead of adding a second one.
func TestSyncTopCVMatchesPastedJob(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	pasted, _ := s.AddFromContent(ctx, "AI Content Operator\nVinh Cara\nLương: 12 triệu")

	orig := fetchApplications
	t.Cleanup(func() { fetchApplications = orig })
	fetchApplications = func(context.Context, *Service) ([]topcv.Application, error) {
		return []topcv.Application{{JobID: "2176176", Title: "AI Content Operator", Company: "Vinh Cara",
			URL: "https://www.topcv.vn/viec-lam/ai-content-operator/2176176.html", Viewed: true}}, nil
	}
	res, err := s.SyncTopCV(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 0 || res.Moved != 1 {
		t.Fatalf("result = %+v, want the pasted card moved, nothing added", res)
	}
	if j, _ := s.GetJob(ctx, pasted.ID); j.Status != "applied" || j.TopcvStatus != topcv.StatusSeen {
		t.Fatalf("pasted card = %q / %q", j.Status, j.TopcvStatus)
	}
}

// A card linking to a different TopCV job is a different job, even with the
// same title and company.
func TestSyncTopCVDoesNotMatchAnotherTopCVJob(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	other, _ := s.AddJob(ctx, NewJob{Title: "AI Content Operator", Company: "Vinh Cara", URL: "https://www.topcv.vn/viec-lam/ai-content-operator/1000001.html"})
	orig := fetchApplications
	t.Cleanup(func() { fetchApplications = orig })
	fetchApplications = func(context.Context, *Service) ([]topcv.Application, error) {
		return []topcv.Application{{JobID: "2176176", Title: "AI Content Operator", Company: "Vinh Cara",
			URL: "https://www.topcv.vn/viec-lam/ai-content-operator/2176176.html"}}, nil
	}
	res, err := s.SyncTopCV(ctx)
	if err != nil || res.Added != 1 {
		t.Fatalf("result = %+v %v, want the application added as its own card", res, err)
	}
	if j, _ := s.GetJob(ctx, other.ID); j.Status != "saved" || j.TopcvStatus != "" {
		t.Fatalf("the other TopCV job was updated: %q / %q", j.Status, j.TopcvStatus)
	}
}

// Two TopCV syncs started together (the scheduler, the board's Sync button,
// the check after an assisted apply) run one after the other, so a new
// application is added to the board once, not twice.
func TestSyncTopCVRunsOneAtATime(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	orig := fetchApplications
	t.Cleanup(func() { fetchApplications = orig })
	var now, peak atomic.Int32
	fetchApplications = func(context.Context, *Service) ([]topcv.Application, error) {
		n := now.Add(1)
		defer now.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(30 * time.Millisecond)
		return []topcv.Application{{JobID: "2176176", Title: "AI Content Operator", Company: "Vinh Cara",
			URL: "https://www.topcv.vn/viec-lam/ai-content-operator/2176176.html", AppliedAt: "2026-06-12 22:46:00"}}, nil
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.SyncTopCV(ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if p := peak.Load(); p != 1 {
		t.Fatalf("%d TopCV syncs ran at once, want 1", p)
	}
	all, _ := s.ListJobs(ctx, ListFilter{})
	if len(all) != 1 {
		t.Fatalf("board has %d jobs after three syncs of one application, want 1", len(all))
	}

	// A sync waiting for its turn gives up when its context ends.
	release, err := s.takeSyncTurn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	cctx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := s.SyncTopCV(cctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting sync = %v, want its deadline", err)
	}
}

// The scheduled or panel-started sync is refused while another runs, like
// any source (R-CRW06); it is not queued behind it.
func TestScheduledSyncRefusedWhileOneRuns(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	release, err := s.takeSyncTurn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := s.Crawl(ctx, TopCVSyncSource); !errors.Is(err, ErrCrawlRunning) {
		t.Fatalf("second scheduled sync = %v, want ErrCrawlRunning", err)
	}
}
