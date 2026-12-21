package hosted

// Permanent regression tests for issue 7 of the owner review of da561d4:
// the validator enforces the actual scanned interval [scan_from, to) on
// both dry and live validation, not only the outer 24-hour envelope.

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func museReviewBatch(t *testing.T) museBatch {
	t.Helper()
	data, err := os.ReadFile("testdata/muse-scan-part.json")
	if err != nil {
		t.Fatal(err)
	}
	var b museBatch
	if err := json.Unmarshal(data, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMuseReviewPostOutsideActualRange(t *testing.T) {
	b := museReviewBatch(t)
	from := b.Window.To.Add(-5 * time.Minute)
	b.ScanStats.Mode = "incremental"
	b.ScanStats.ScanFrom = &from
	if !b.Posts[0].PublishedAt.Before(from) {
		t.Fatal("bad fixture")
	}
	if err := validateMuse(b); err == nil {
		t.Fatal("accepted a 13:50 post with scan_from=13:55")
	}
}

func TestMuseValidatorActualInterval(t *testing.T) {
	base := museReviewBatch(t) // one post at 13:50, window [Dec17 14:00, Dec18 14:00)
	postAt := base.Posts[0].PublishedAt
	for _, dry := range []bool{true, false} {
		// Inclusive lower bound: a post exactly at scan_from is inside.
		b := base
		b.DryRun = dry
		stats := *base.ScanStats
		stats.Mode, stats.ScanFrom = "incremental", &postAt
		b.ScanStats = &stats
		if err := validateMuse(b); err != nil {
			t.Fatalf("dry=%v post at scan_from rejected: %v", dry, err)
		}
		// One minute before scan_from is outside, dry and live alike.
		before := postAt.Add(time.Minute)
		stats.ScanFrom = &before
		if err := validateMuse(b); err == nil {
			t.Fatalf("dry=%v post before scan_from accepted", dry)
		}
		// Exclusive upper bound: a post exactly at window end is outside.
		b = base
		b.DryRun = dry
		b.Posts = append([]struct {
			PublishedAt time.Time `json:"published_at"`
			Permalink   string    `json:"permalink"`
			Text        string    `json:"text"`
		}{}, base.Posts...)
		b.Posts[0].PublishedAt = base.Window.To
		if err := validateMuse(b); err == nil {
			t.Fatalf("dry=%v post at window end accepted", dry)
		}
		// Invalid scan_from values are rejected before posts are checked:
		// before the window, at/after its end, and a full scan that does
		// not start at the window start.
		for name, tc := range map[string]struct {
			mode string
			from time.Time
		}{
			"incremental before window": {"incremental", base.Window.From.Add(-time.Hour)},
			"incremental at window end": {"incremental", base.Window.To},
			"incremental after window":  {"incremental", base.Window.To.Add(time.Hour)},
			"full after window start":   {"full", base.Window.From.Add(time.Hour)},
			"full before window":        {"full", base.Window.From.Add(-time.Hour)},
		} {
			b = base
			b.DryRun = dry
			stats = *base.ScanStats
			from := tc.from
			stats.Mode, stats.ScanFrom = tc.mode, &from
			b.ScanStats = &stats
			if err := validateMuse(b); err == nil {
				t.Fatalf("dry=%v %s accepted", dry, name)
			}
		}
		// A full scan recording scan_from at the window start is valid.
		b = base
		b.DryRun = dry
		stats = *base.ScanStats
		stats.Mode, stats.ScanFrom = "full", &base.Window.From
		b.ScanStats = &stats
		if err := validateMuse(b); err != nil {
			t.Fatalf("dry=%v full at window start rejected: %v", dry, err)
		}
	}
}
