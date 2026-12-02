package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/crawl"
)

// slowSite counts how many searches run against it at once.
type slowSite struct {
	now, peak atomic.Int32
}

func (f *slowSite) Name() string { return "careerlink" }

func (f *slowSite) Search(context.Context, string) ([]crawl.Listing, error) {
	n := f.now.Add(1)
	defer f.now.Add(-1)
	for p := f.peak.Load(); n > p && !f.peak.CompareAndSwap(p, n); p = f.peak.Load() {
	}
	time.Sleep(30 * time.Millisecond)
	return nil, nil
}

// Two users' services crawling the same site take turns: the site never
// sees two braveduck crawls at once. A crawl waiting for its turn gives up
// when its context ends.
func TestCrawlsOfOneSiteTakeTurns(t *testing.T) {
	site := &slowSite{}
	var svcs []*Service
	for range 3 {
		s := newSvc(t)
		s.SetCrawlers(site)
		addTerms(t, s, "search_queries", "n8n")
		svcs = append(svcs, s)
	}
	var wg sync.WaitGroup
	for _, s := range svcs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.Crawl(context.Background(), "careerlink"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if p := site.peak.Load(); p != 1 {
		t.Fatalf("%d crawls of one site ran at once, want 1", p)
	}

	release, err := takeSiteTurn(context.Background(), "careerlink")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := svcs[0].Crawl(ctx, "careerlink"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting crawl = %v, want its deadline", err)
	}
}

// A crawl waiting for a site's turn gives up after siteTurnWait even when
// its context never ends (the scheduler's doesn't), so a long crawl for one
// user cannot hold up another user's sweep and backup. Giving up is not a
// failed run: the source is tried again on the next tick.
func TestSiteTurnWaitHasATimeLimit(t *testing.T) {
	orig := siteTurnWait
	siteTurnWait = 20 * time.Millisecond
	t.Cleanup(func() { siteTurnWait = orig })

	s := newSvc(t)
	s.SetCrawlers(&slowSite{})
	addTerms(t, s, "search_queries", "n8n")
	release, err := takeSiteTurn(context.Background(), "careerlink")
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	done := make(chan error, 1)
	go func() {
		_, err := s.Crawl(context.Background(), "careerlink")
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrSiteBusy) || !errors.Is(err, ErrCrawlRunning) {
			t.Fatalf("waiting crawl = %v, want ErrSiteBusy (an ErrCrawlRunning)", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a crawl waited for the site's turn with no time limit")
	}
	v, _ := s.CrawlStatus(context.Background())
	for _, src := range v.Sources {
		if src.Name == "careerlink" && src.LastError != "" {
			t.Fatalf("a busy site was reported as a failed run: %+v", src)
		}
	}
}
