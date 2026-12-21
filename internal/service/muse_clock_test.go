package service

// Permanent regression tests for the owner review of 46e96f0
// (braveduck-muse-handoff/review-46e96f0): a future-dated scan must not
// hide a later real import. New live submissions are judged against the
// injected server clock after committed-receipt lookup; windows ending
// more than MuseClockSkew ahead are rejected atomically, windows within
// the tolerance are credited only up to their first arrival, and delayed
// reports and identical retries are never rejected for age. Synthetic
// fixtures only.

import (
	"crypto/sha256"
	"errors"
	"reflect"
	"testing"
	"time"
)

func clockSvc(t *testing.T) *Service {
	t.Helper()
	s := newSvc(t)
	configuredMuse(t, s, false) // server clock: scanTo + 1 minute
	return s
}

func clockAssertNoWrites(t *testing.T, s *Service, batchID, scanID string) {
	t.Helper()
	keys := []string{
		"muse.receipt.v1." + batchID,
		museSummaryPrefix + MuseGroup,
		museCoverageKey + MuseGroup,
		museLastFullKey + MuseGroup,
		"muse.last_scan." + MuseGroup,
	}
	if scanID != "" {
		keys = append(keys, museScanPrefix+MuseGroup+"."+scanID)
	}
	for _, k := range keys {
		if _, ok, err := s.st.Setting(t.Context(), k); err != nil || ok {
			t.Fatalf("rejected submission wrote %s (ok=%v err=%v)", k, ok, err)
		}
	}
	if list, err := s.ListJobs(t.Context(), ListFilter{}); err != nil || len(list) != 0 {
		t.Fatalf("rejected submission wrote jobs: %d %v", len(list), err)
	}
}

// The review scenario: at 14:01 a full empty report ending 14:00 next day
// is rejected with no side effects, and the real 20:00 import then shows
// as the current outcome with correct success and coverage times.
func TestMuseClockFutureReport(t *testing.T) {
	s := clockSvc(t)
	ctx := t.Context()
	future := part("future_scan", "future_batch", 1, 1, 0, 0, 0, nil)
	future.WindowFrom = scanTo
	future.WindowTo = scanTo.Add(24 * time.Hour)
	if _, err := s.DeliverMuseScan(ctx, future); !errors.Is(err, ErrInvalid) {
		t.Fatalf("future heartbeat error = %v, want ErrInvalid", err)
	}
	clockAssertNoWrites(t, s, future.BatchID, "future_scan")

	s.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
	current := part("current_scan", "current_batch", 1, 1, 1, 1, 0, scanPosts(1, 1))
	current.WindowTo = scanTo.Add(6 * time.Hour)
	current.WindowFrom = current.WindowTo.Add(-24 * time.Hour)
	r, err := s.DeliverMuseScan(ctx, current)
	if err != nil || r.Imported != 1 {
		t.Fatalf("current delivery: %+v err=%v", r, err)
	}
	st := groupStatus(t, s)
	if st.State != "imported" || st.LastSuccessAt != current.WindowTo.Format(time.RFC3339) ||
		!coverage(t, s).Equal(current.WindowTo) || st.CoverageEnd != current.WindowTo.Format(time.RFC3339) {
		t.Fatalf("status after real import: %+v coverage %v", st, coverage(t, s))
	}
}

// Future nonempty parts are rejected in both formats, write nothing, and
// do not reserve their batch_id: the same ID with a corrected window can
// still commit.
func TestMuseClockFutureNonemptyLegacyAndStats(t *testing.T) {
	ctx := t.Context()
	for _, legacy := range []bool{true, false} {
		s := clockSvc(t)
		d := part("future_posts", "future_posts_p1", 1, 1, 1, 1, 0, scanPosts(1, 1))
		if legacy {
			d.Stats = nil
		}
		d.WindowFrom = scanTo
		d.WindowTo = scanTo.Add(24 * time.Hour)
		if _, err := s.DeliverMuseScan(ctx, d); !errors.Is(err, ErrInvalid) {
			t.Fatalf("legacy=%v future part error = %v, want ErrInvalid", legacy, err)
		}
		scanID := "future_posts"
		if legacy {
			scanID = ""
		}
		clockAssertNoWrites(t, s, d.BatchID, scanID)

		d.WindowFrom, d.WindowTo = scanTo.Add(-24*time.Hour), scanTo
		d.Digest = sha256.Sum256([]byte("corrected"))
		r, err := s.DeliverMuseScan(ctx, d)
		if err != nil || !r.Committed || r.Imported != 1 {
			t.Fatalf("legacy=%v corrected resend: %+v err=%v", legacy, r, err)
		}
		if st := groupStatus(t, s); st.State != "imported" || st.LastSuccessAt != scanTo.Format(time.RFC3339) {
			t.Fatalf("legacy=%v status after corrected resend: %+v", legacy, st)
		}
	}
}

// Skew boundaries: exactly MuseClockSkew ahead is accepted but credited
// only up to arrival; one second beyond is rejected. Allowed skew never
// outranks a later real outcome, not even at an equal effective end.
func TestMuseClockSkewBoundaries(t *testing.T) {
	ctx := t.Context()
	arrival := scanTo.Add(time.Minute) // configuredMuse clock

	s := clockSvc(t)
	skewed := part("zzzz_skew", "skew_batch", 1, 1, 0, 0, 0, nil)
	skewed.WindowTo = arrival.Add(MuseClockSkew)
	skewed.WindowFrom = skewed.WindowTo.Add(-24 * time.Hour)
	if _, err := s.DeliverMuseScan(ctx, skewed); err != nil {
		t.Fatalf("window exactly at skew tolerance rejected: %v", err)
	}
	if got := coverage(t, s); !got.Equal(arrival) {
		t.Fatalf("skewed coverage %v, want arrival %v (not future window end)", got, arrival)
	}
	if st := groupStatus(t, s); st.LastSuccessAt != arrival.Format(time.RFC3339) ||
		st.CoverageEnd != arrival.Format(time.RFC3339) {
		t.Fatalf("skewed status claims future success/coverage: %+v", st)
	}
	// A later real outcome ending before the skewed window end wins.
	s.now = func() time.Time { return scanTo.Add(2*time.Minute + 30*time.Second) }
	real := part("aaaa_real", "real_batch", 1, 1, 1, 1, 0, scanPosts(1, 1))
	real.WindowTo = scanTo.Add(2 * time.Minute)
	real.WindowFrom = real.WindowTo.Add(-24 * time.Hour)
	if r, err := s.DeliverMuseScan(ctx, real); err != nil || r.Imported != 1 {
		t.Fatalf("real delivery: %+v err=%v", r, err)
	}
	if st := groupStatus(t, s); st.State != "imported" ||
		st.LastSuccessAt != real.WindowTo.Format(time.RFC3339) || !coverage(t, s).Equal(real.WindowTo) {
		t.Fatalf("skewed scan hid later real import: %+v coverage %v", st, coverage(t, s))
	}

	// Equal effective end: the skewed outcome loses the tie despite the
	// larger scan_id.
	s2 := clockSvc(t)
	if _, err := s2.DeliverMuseScan(ctx, skewed); err != nil {
		t.Fatal(err)
	}
	s2.now = func() time.Time { return arrival.Add(30 * time.Second) }
	tie := part("aaaa_real", "tie_batch", 1, 1, 1, 1, 0, scanPosts(2, 1))
	tie.WindowTo = arrival
	tie.WindowFrom = arrival.Add(-24 * time.Hour)
	if _, err := s2.DeliverMuseScan(ctx, tie); err != nil {
		t.Fatal(err)
	}
	if st := groupStatus(t, s2); st.State != "imported" {
		t.Fatalf("skewed outcome won equal-end tie: %+v", st)
	}

	// One second beyond the tolerance is rejected atomically.
	s3 := clockSvc(t)
	beyond := part("beyond_skew", "beyond_batch", 1, 1, 0, 0, 0, nil)
	beyond.WindowTo = arrival.Add(MuseClockSkew + time.Second)
	beyond.WindowFrom = beyond.WindowTo.Add(-24 * time.Hour)
	if _, err := s3.DeliverMuseScan(ctx, beyond); !errors.Is(err, ErrInvalid) {
		t.Fatalf("window beyond skew tolerance error = %v, want ErrInvalid", err)
	}
	clockAssertNoWrites(t, s3, beyond.BatchID, "beyond_skew")
}

// A multipart skewed scan keeps the effective end of its first part: a
// late part arriving after a real import cannot regain precedence, move
// coverage or last success, or push the attempt cursor into the future,
// though its eligible posts still commit.
func TestMuseClockSkewedMultipartLatePart(t *testing.T) {
	s := clockSvc(t)
	ctx := t.Context()
	arrival := scanTo.Add(time.Minute)
	p1 := part("skew_multi", "skew_multi_p1", 1, 2, 11, 11, 0, scanPosts(1, 10))
	p2 := part("skew_multi", "skew_multi_p2", 2, 2, 11, 11, 0, scanPosts(11, 1))
	for _, d := range []*MuseDelivery{&p1, &p2} {
		d.WindowTo = arrival.Add(MuseClockSkew)
		d.WindowFrom = d.WindowTo.Add(-24 * time.Hour)
	}
	if r, err := s.DeliverMuseScan(ctx, p1); err != nil || r.Imported != 10 {
		t.Fatalf("skewed part 1: %+v err=%v", r, err)
	}
	s.now = func() time.Time { return scanTo.Add(2*time.Minute + 30*time.Second) }
	real := part("real_scan", "real_batch", 1, 1, 1, 1, 0, scanPosts(100, 1))
	real.WindowTo = scanTo.Add(2 * time.Minute)
	real.WindowFrom = real.WindowTo.Add(-24 * time.Hour)
	if _, err := s.DeliverMuseScan(ctx, real); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return scanTo.Add(5 * time.Minute) }
	if r, err := s.DeliverMuseScan(ctx, p2); err != nil || r.Imported != 1 {
		t.Fatalf("skewed late part: %+v err=%v", r, err)
	}
	st := groupStatus(t, s)
	if st.State != "imported" || st.LastSuccessAt != real.WindowTo.Format(time.RFC3339) ||
		!coverage(t, s).Equal(real.WindowTo) {
		t.Fatalf("late skewed part masked real outcome: %+v coverage %v", st, coverage(t, s))
	}
	state, err := s.museState(ctx, MuseGroup, MuseGroup)
	if err != nil {
		t.Fatal(err)
	}
	if !state.attempt.Equal(real.WindowTo) {
		t.Fatalf("attempt cursor %v, want %v (never the future window end)", state.attempt, real.WindowTo)
	}
	if list, _ := s.ListJobs(ctx, ListFilter{}); len(list) != 12 {
		t.Fatalf("jobs %d, want 12 (skewed posts still commit)", len(list))
	}
}

// No maximum age: a report delayed by days still commits, and identical
// committed retries replay the original receipt across clock changes in
// both directions, including a retry that would now look future-dated.
func TestMuseClockDelayedAndRetryAcrossClockChanges(t *testing.T) {
	ctx := t.Context()
	s := clockSvc(t)
	s.now = func() time.Time { return scanTo.Add(72 * time.Hour) }
	delayed := part("delayed_scan", "delayed_batch", 1, 1, 1, 1, 0, scanPosts(1, 1))
	r, err := s.DeliverMuseScan(ctx, delayed)
	if err != nil || !r.Committed || r.Imported != 1 || !coverage(t, s).Equal(scanTo) {
		t.Fatalf("delayed report: %+v err=%v coverage %v", r, err, coverage(t, s))
	}

	s2 := clockSvc(t)
	arrival := scanTo.Add(time.Minute)
	skewed := part("retry_skew", "retry_batch", 1, 1, 1, 1, 0, scanPosts(1, 1))
	skewed.WindowTo = arrival.Add(MuseClockSkew)
	skewed.WindowFrom = skewed.WindowTo.Add(-24 * time.Hour)
	first, err := s2.DeliverMuseScan(ctx, skewed)
	if err != nil || !first.Committed {
		t.Fatalf("skewed commit: %+v err=%v", first, err)
	}
	for _, now := range []time.Time{
		scanTo.Add(-time.Hour), // window now looks an hour future
		scanTo.Add(30 * 24 * time.Hour),
	} {
		s2.now = func() time.Time { return now }
		again, err := s2.DeliverMuseScan(ctx, skewed)
		if err != nil || !reflect.DeepEqual(again, first) {
			t.Fatalf("identical retry at %v: %+v err=%v, want original receipt", now, again, err)
		}
	}
	if list, _ := s2.ListJobs(ctx, ListFilter{}); len(list) != 1 {
		t.Fatalf("jobs after retries %d, want 1", len(list))
	}
	if got := coverage(t, s2); !got.Equal(arrival) {
		t.Fatalf("coverage after retries %v, want %v", got, arrival)
	}
}
