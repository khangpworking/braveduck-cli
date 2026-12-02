package service

import (
	"context"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/jev"
	"github.com/khangpworking/braveduck-cli/internal/core/rating"
)

// R-RAT07: with no key the scheduled rating does nothing, even when a
// decision model is the default rater; it isn't a failed run.
func TestJevRateWithoutKeyDoesNothing(t *testing.T) {
	s, _ := docSvc(t)
	ctx := context.Background()
	old := loadJevKey
	t.Cleanup(func() { loadJevKey = old })
	loadJevKey = func() (string, string, error) { return "", "", jev.ErrNoKey }
	if _, err := s.SetRatingConfig(ctx, rating.Config{Models: []string{jev.DefaultModel}, DefaultModel: jev.DefaultModel}); err != nil {
		t.Fatal(err)
	}
	if s.decisionKeyAvailable(ctx) {
		t.Skip("a decision-model key is available on this machine")
	}
	if _, err := s.Crawl(ctx, JevRateSource); err != nil {
		t.Fatalf("no key = %v, want nothing done", err)
	}
	v, _ := s.CrawlStatus(ctx)
	for _, src := range v.Sources {
		if src.Name == JevRateSource && src.LastError != "" {
			t.Fatalf("no key recorded as a failure: %+v", src)
		}
	}
}

// R-RAT09: picking Jev or Clef as the default rater switches the rating
// model, from any face (MCP and the CLI too, not only the board).
func TestPickingDecisionModelSwitchesProvider(t *testing.T) {
	s, _ := docSvc(t)
	ctx := context.Background()
	if _, err := s.SetRatingConfig(ctx, rating.Config{Models: []string{jev.ClefFlash}, DefaultModel: jev.ClefFlash}); err != nil {
		t.Fatal(err)
	}
	if got := s.decisionModel(ctx); got != jev.ClefFlash {
		t.Fatalf("rating model after picking clef-flash = %q", got)
	}
	if _, err := s.SetRatingConfig(ctx, rating.Config{Models: []string{jev.DefaultModel}, DefaultModel: jev.DefaultModel}); err != nil {
		t.Fatal(err)
	}
	if got := s.decisionProvider(ctx); got != ProviderJev {
		t.Fatalf("provider after picking Jev = %q", got)
	}
}
