package service

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/store"
)

var scanTo = time.Date(2026, 12, 18, 14, 0, 0, 0, ict)

func configuredMuse(t *testing.T, s *Service, incremental bool) {
	t.Helper()
	allowMuse(t, s)
	s.SetHosted(HostedInfo{User: "owner", Owner: true, MuseConfig: true, MuseIncremental: incremental})
	s.now = func() time.Time { return scanTo.Add(time.Minute) }
}

func scanPosts(from, n int) []GroupPost {
	posts := make([]GroupPost, n)
	for i := range posts {
		posts[i] = musePost(from+i, fmt.Sprintf("Tuyển thiết kế đồ họa vị trí số %d tại Hà Nội, lương thỏa thuận", from+i))
	}
	return posts
}

// part builds one delivery; the digest is stable per batch_id so a replay in
// a test is byte-identical unless the test changes it on purpose.
func part(scanID, batchID string, index, count, discovered, recruitment, already int, posts []GroupPost) MuseDelivery {
	for len(batchID) < 8 {
		batchID += "_x"
	}
	return MuseDelivery{
		Group: MuseGroup, WindowFrom: scanTo.Add(-24 * time.Hour), WindowTo: scanTo,
		BatchID: batchID, Digest: sha256.Sum256([]byte(batchID)), Complete: true, Posts: posts,
		Stats: &MuseScanStats{ScanID: scanID, BatchIndex: index, BatchCount: count, Mode: "full",
			Discovered: discovered, Recruitment: recruitment, AlreadySeen: already},
	}
}

func groupStatus(t *testing.T, s *Service) *store.MuseGroupStatus {
	t.Helper()
	groups, err := s.FBGroups(t.Context())
	if err != nil || len(groups) != 1 || groups[0].Muse == nil {
		t.Fatalf("groups %+v %v", groups, err)
	}
	return groups[0].Muse
}

func coverage(t *testing.T, s *Service) time.Time {
	t.Helper()
	st, err := s.museState(t.Context(), MuseGroup, MuseGroup)
	if err != nil {
		t.Fatal(err)
	}
	return st.coverage
}

func TestMuseScan23PostsOutOfOrderRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "board.db")
	ctx := t.Context()
	connect := func() *Service {
		st, err := store.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		return New(st)
	}
	s := connect()
	configuredMuse(t, s, false)
	// 30 discovered, 25 recruitment, 2 already seen: 23 submitted in 3 parts.
	p1 := part("scan_23_a", "scan23_p1", 1, 3, 30, 25, 2, scanPosts(1, 10))
	p2 := part("scan_23_a", "scan23_p2", 2, 3, 30, 25, 2, scanPosts(11, 10))
	p3 := part("scan_23_a", "scan23_p3", 3, 3, 30, 25, 2, scanPosts(21, 3))
	outcomes := 0
	send := func(d MuseDelivery) MuseReceipt {
		t.Helper()
		r, err := s.DeliverMuseScan(ctx, d)
		if err != nil || !r.Committed {
			t.Fatalf("part %s: %+v %v", d.BatchID, r, err)
		}
		outcomes += len(r.Results)
		return r
	}
	send(p3)
	if !coverage(t, s).IsZero() {
		t.Fatal("coverage advanced on part 3 alone")
	}
	if st := groupStatus(t, s); st.State != "pending" || st.PendingReceived != 1 || st.PendingTotal != 3 {
		t.Fatalf("status after part 3: %+v", st)
	}
	r1 := send(p1)
	if !coverage(t, s).IsZero() {
		t.Fatal("coverage advanced before the last part")
	}
	if again, err := s.DeliverMuseScan(ctx, p1); err != nil || !reflect.DeepEqual(again, r1) {
		t.Fatalf("replay of part 1: %+v %v", again, err)
	}
	s.st.Close()
	s = connect()
	configuredMuse(t, s, false) // allowMuse is idempotent for follow/status; terms may duplicate harmlessly
	send(p2)
	if outcomes != 23 {
		t.Fatalf("outcomes %d, want exactly 23", outcomes)
	}
	if got := coverage(t, s); !got.Equal(scanTo) {
		t.Fatalf("coverage %v, want %v", got, scanTo)
	}
	st := groupStatus(t, s)
	if st.State != "imported" || st.NewJobs == nil || *st.NewJobs != 23 || st.Submitted == nil || *st.Submitted != 23 || st.Imported == nil || *st.Imported != 23 ||
		st.Discovered == nil || *st.Discovered != 30 || *st.Recruitment != 25 || *st.AlreadySeen != 2 {
		t.Fatalf("final status (totals counted once): %+v", st)
	}
	if list, err := s.ListJobs(ctx, ListFilter{}); err != nil || len(list) != 23 {
		t.Fatalf("jobs %d %v", len(list), err)
	}
	// A late identical replay of any part changes nothing.
	if again, err := s.DeliverMuseScan(ctx, p3); err != nil || !again.Committed {
		t.Fatalf("late replay: %+v %v", again, err)
	}
	if list, _ := s.ListJobs(ctx, ListFilter{}); len(list) != 23 {
		t.Fatalf("jobs after replay %d", len(list))
	}
}

func TestMuseScanCountsZeroOneTen(t *testing.T) {
	ctx := t.Context()
	for _, n := range []int{0, 1, 10} {
		s := newSvc(t)
		configuredMuse(t, s, false)
		discovered, recruitment, already := n+2, n, 0
		if n == 0 {
			discovered, recruitment, already = 12, 10, 10 // the plan's quiet example
		}
		d := part(fmt.Sprintf("scan_num%d", n), fmt.Sprintf("scan_n%d_p1", n), 1, 1, discovered, recruitment, already, scanPosts(100, n))
		r, err := s.DeliverMuseScan(ctx, d)
		if err != nil || !r.Committed || r.Imported != n || len(r.Results) != n {
			t.Fatalf("n=%d: %+v %v", n, r, err)
		}
		if !coverage(t, s).Equal(scanTo) {
			t.Fatalf("n=%d: coverage not advanced", n)
		}
		want := "imported"
		if n == 0 {
			want = "all_seen"
		}
		if st := groupStatus(t, s); st.State != want {
			t.Fatalf("n=%d state %q want %q (%+v)", n, st.State, want, st)
		}
	}
	// Completed with no recruitment at all is its own state.
	s := newSvc(t)
	configuredMuse(t, s, false)
	if _, err := s.DeliverMuseScan(ctx, part("scan_none", "scan_none_p1", 1, 1, 7, 0, 0, nil)); err != nil {
		t.Fatal(err)
	}
	if st := groupStatus(t, s); st.State != "completed_no_recruitment" {
		t.Fatalf("state %+v", st)
	}
}

func TestMuseScanMissingPartPendingThenOverdue(t *testing.T) {
	s := newSvc(t)
	configuredMuse(t, s, false)
	ctx := t.Context()
	if _, err := s.DeliverMuseScan(ctx, part("scan_miss", "miss_p1", 1, 2, 15, 12, 0, scanPosts(1, 10))); err != nil {
		t.Fatal(err)
	}
	if st := groupStatus(t, s); st.State != "pending" {
		t.Fatalf("state %+v", st)
	}
	s.now = func() time.Time { return scanTo.Add(MuseOverdueGrace + 2*time.Minute) }
	if st := groupStatus(t, s); st.State != "overdue" || st.PendingReceived != 1 || st.PendingTotal != 2 {
		t.Fatalf("overdue status %+v", st)
	}
	if !coverage(t, s).IsZero() {
		t.Fatal("coverage advanced with a part missing")
	}
	// The missing part arriving late completes the scan exactly once.
	if _, err := s.DeliverMuseScan(ctx, part("scan_miss", "miss_p2", 2, 2, 15, 12, 0, scanPosts(11, 2))); err != nil {
		t.Fatal(err)
	}
	if !coverage(t, s).Equal(scanTo) || groupStatus(t, s).State != "imported" {
		t.Fatalf("after late part: coverage %v status %+v", coverage(t, s), groupStatus(t, s))
	}
}

func TestMuseScanInvalidTotalsAndConflicts(t *testing.T) {
	s := newSvc(t)
	configuredMuse(t, s, false)
	ctx := t.Context()
	bad := []MuseDelivery{
		part("scan_bad1", "bad_p1", 1, 1, 5, 6, 0, scanPosts(1, 6)), // recruitment > discovered
		part("scan_bad2", "bad_p2", 1, 1, 9, 5, 6, scanPosts(1, 0)), // already > recruitment
		part("scan_bad3", "bad_p3", 1, 2, 9, 5, 0, scanPosts(1, 5)), // batch_count mismatch
		part("scan_bad4", "bad_p4", 1, 1, 9, 5, 0, scanPosts(1, 4)), // part size mismatch
		part("scan_bad5", "bad_p5", 2, 1, 9, 5, 0, scanPosts(1, 5)), // index out of range
		part("scan_bad6", "bad_p6", 1, 1, -1, 0, 0, nil),            // negative
		part("x", "bad_p7", 1, 1, 0, 0, 0, nil),                     // scan_id too short
		part("scan_bad8", "bad_p8", 1, 1, 200000, 0, 0, nil),        // unbounded
	}
	inc := part("scan_bad9", "bad_p9", 1, 1, 0, 0, 0, nil)
	inc.Stats.Mode = "incremental" // no scan_from
	bad = append(bad, inc)
	mode := part("scan_bad10", "bad_p10", 1, 1, 0, 0, 0, nil)
	mode.Stats.Mode = "partial"
	bad = append(bad, mode)
	for i, d := range bad {
		if r, err := s.DeliverMuseScan(ctx, d); !errors.Is(err, ErrInvalid) || r.Committed {
			t.Fatalf("bad %d: %+v %v", i, r, err)
		}
	}
	if list, _ := s.ListJobs(ctx, ListFilter{}); len(list) != 0 {
		t.Fatalf("invalid deliveries wrote %d jobs", len(list))
	}

	// Conflicting part reuse, repeated post across parts, metadata drift.
	p1 := part("scan_conf", "conf_p1", 1, 2, 20, 12, 0, scanPosts(1, 10))
	if _, err := s.DeliverMuseScan(ctx, p1); err != nil {
		t.Fatal(err)
	}
	conflicts := []MuseDelivery{
		part("scan_conf", "conf_p1b", 1, 2, 20, 12, 0, scanPosts(50, 10)), // same index, other batch/posts
		part("scan_conf", "conf_p2", 2, 2, 20, 12, 0, scanPosts(1, 2)),    // post IDs repeat part 1
		part("scan_conf", "conf_p2b", 2, 2, 21, 12, 0, scanPosts(11, 2)),  // totals drift
	}
	for i, d := range conflicts {
		if r, err := s.DeliverMuseScan(ctx, d); !errors.Is(err, ErrMuseConflict) || r.Committed {
			t.Fatalf("conflict %d: %+v %v", i, r, err)
		}
	}
	if list, _ := s.ListJobs(ctx, ListFilter{}); len(list) != 10 {
		t.Fatalf("conflicts changed jobs: %d", len(list))
	}
	// The honest part 2 still lands; a changed digest under its ID conflicts.
	p2 := part("scan_conf", "conf_p2ok", 2, 2, 20, 12, 0, scanPosts(11, 2))
	if _, err := s.DeliverMuseScan(ctx, p2); err != nil {
		t.Fatal(err)
	}
	p2.Digest[0] ^= 1
	if _, err := s.DeliverMuseScan(ctx, p2); !errors.Is(err, ErrMuseConflict) {
		t.Fatalf("changed digest: %v", err)
	}
}

func TestMuseScanRollbackAndConcurrentDuplicate(t *testing.T) {
	ctx := t.Context()
	s := newSvc(t)
	configuredMuse(t, s, false)
	s.SetMaxJobs(5)
	d := part("scan_full", "full_p1", 1, 1, 10, 10, 0, scanPosts(1, 10))
	if r, err := s.DeliverMuseScan(ctx, d); !errors.Is(err, store.ErrJobLimit) || r.Committed {
		t.Fatalf("full board: %+v %v", r, err)
	}
	if list, _ := s.ListJobs(ctx, ListFilter{}); len(list) != 0 {
		t.Fatalf("rollback left %d jobs", len(list))
	}
	if st := groupStatus(t, s); st.State != "never_reported" {
		t.Fatalf("rollback left status %+v", st)
	}
	s.SetMaxJobs(50)
	if r, err := s.DeliverMuseScan(ctx, d); err != nil || r.Imported != 10 {
		t.Fatalf("retry after space: %+v %v", r, err)
	}

	// Concurrent identical parts from two services over one database.
	file := filepath.Join(t.TempDir(), "board.db")
	services := make([]*Service, 2)
	for i := range services {
		st, err := store.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		services[i] = New(st)
	}
	configuredMuse(t, services[0], false)
	services[1].SetHosted(HostedInfo{User: "owner", Owner: true, MuseConfig: true})
	services[1].now = services[0].now
	d2 := part("scan_race", "race_p1", 1, 1, 3, 3, 0, scanPosts(200, 3))
	done := make(chan error, 12)
	for i := range 12 {
		go func() {
			r, err := services[i%2].DeliverMuseScan(ctx, d2)
			if err == nil && (!r.Committed || r.Imported != 3) {
				err = fmt.Errorf("receipt %+v", r)
			}
			done <- err
		}()
	}
	for range 12 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if list, _ := services[0].ListJobs(ctx, ListFilter{}); len(list) != 3 {
		t.Fatalf("concurrent jobs %d", len(list))
	}
}

func TestMuseLegacyDeliveryCoverageUnknown(t *testing.T) {
	s := newSvc(t)
	configuredMuse(t, s, true) // incremental switch on
	ctx := t.Context()
	r, err := s.DeliverMuse(ctx, MuseGroup, scanTo, "legacy_01", sha256.Sum256([]byte("legacy")), true, "", scanPosts(1, 1))
	if err != nil || !r.Committed || r.Imported != 1 {
		t.Fatalf("legacy %+v %v", r, err)
	}
	if !coverage(t, s).IsZero() {
		t.Fatal("legacy delivery advanced coverage")
	}
	st := groupStatus(t, s)
	if st.Discovered != nil || st.Recruitment != nil || st.State != "imported" || st.CoverageEnd != "" {
		t.Fatalf("legacy status %+v", st)
	}
	cfg, err := s.MuseFacebookConfig(ctx)
	if err != nil || len(cfg.Groups) != 1 || cfg.Groups[0].ScanMode != "full" || cfg.Groups[0].ScanFrom != "" {
		t.Fatalf("config after legacy: %+v %v", cfg, err)
	}
	// The attempt cursor did move: not due again at the same slot.
	if cfg.Groups[0].Due {
		t.Fatal("legacy attempt did not consume its slot")
	}
}

func TestMuseIncompleteAttemptConsumesSlotNotCoverage(t *testing.T) {
	s := newSvc(t)
	configuredMuse(t, s, true)
	ctx := t.Context()
	d := part("scan_inc1", "inc1_p1", 1, 1, 5, 3, 1, []GroupPost{
		musePost(1, "Tuyển thiết kế tại Huế"),
		musePost(2, "sales thiết kế"), // filtered by negative_title
	})
	d.Complete, d.Reason = false, "rate_limited"
	r, err := s.DeliverMuseScan(ctx, d)
	if err != nil || !r.Committed || r.Complete || r.Imported != 1 || r.MarkSeen {
		t.Fatalf("incomplete %+v %v", r, err)
	}
	if r.Results[0].Status != "imported" || !r.Results[0].MarkSeen || r.Results[1].Status != "filtered" || r.Results[1].MarkSeen {
		t.Fatalf("results %+v", r.Results)
	}
	if !coverage(t, s).IsZero() {
		t.Fatal("incomplete scan advanced coverage")
	}
	st := groupStatus(t, s)
	if st.State != "incomplete" || st.ConsecutiveFailures != 1 || st.FailureCategory != "rate_limited" {
		t.Fatalf("status %+v", st)
	}
	cfg, err := s.MuseFacebookConfig(ctx)
	if err != nil || cfg.Groups[0].Due || cfg.Groups[0].ScanMode != "full" {
		t.Fatalf("config after failure: %+v %v", cfg, err)
	}
	// A later complete scan resets the failure streak.
	d2 := part("scan_inc2", "inc2_p1", 1, 1, 0, 0, 0, nil)
	d2.WindowFrom, d2.WindowTo = scanTo.Add(-18*time.Hour), scanTo.Add(6*time.Hour)
	s.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
	if _, err := s.DeliverMuseScan(ctx, d2); err != nil {
		t.Fatal(err)
	}
	if st := groupStatus(t, s); st.ConsecutiveFailures != 0 || st.FailureCategory != "" {
		t.Fatalf("streak not reset: %+v", st)
	}
}

func TestMuseRelevanceOutcomesAndFilterChange(t *testing.T) {
	s := newSvc(t)
	configuredMuse(t, s, false)
	ctx := t.Context()
	known := musePost(3, "Tuyển thiết kế bao bì tại Cần Thơ")
	if n, err := s.IngestGroupPosts(ctx, MuseGroup, []GroupPost{known}); n != 1 || err != nil {
		t.Fatalf("seed duplicate: %d %v", n, err)
	}
	posts := []GroupPost{
		musePost(1, "Tuyển thiết kế giao diện tại Đà Nẵng"), // Vietnamese, matches
		musePost(2, "Tuyển kế toán tổng hợp tại Hà Nội"),    // recruitment, irrelevant here
		known, // already on the board
	}
	d := part("scan_rel", "rel_p1", 1, 1, 9, 3, 0, posts)
	r, err := s.DeliverMuseScan(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"imported", "filtered", "duplicate"}
	for i, w := range want {
		if r.Results[i].Status != w || r.Results[i].MarkSeen != (w != "filtered") {
			t.Fatalf("result %d %+v want %s", i, r.Results[i], w)
		}
	}

	// Filtered stays eligible: after the filter changes, the same post in a
	// new scan passes. (The old receipt still replays unchanged.)
	sales := musePost(9, "Tuyển thiết kế, không sales, tại Huế")
	d2 := part("scan_rel2", "rel2_p1", 1, 1, 4, 1, 0, []GroupPost{sales})
	d2.WindowFrom, d2.WindowTo = scanTo.Add(-18*time.Hour), scanTo.Add(6*time.Hour)
	s.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
	r2, err := s.DeliverMuseScan(ctx, d2)
	if err != nil || r2.Results[0].Status != "filtered" || r2.Results[0].MarkSeen {
		t.Fatalf("filtered first: %+v %v", r2, err)
	}
	if st := groupStatus(t, s); st.State != "all_filtered" {
		t.Fatalf("state %+v", st)
	}
	if _, err := s.st.RemoveKeywords(ctx, "negative_title", []string{"sales"}); err != nil {
		t.Fatal(err)
	}
	d3 := part("scan_rel3", "rel3_p1", 1, 1, 4, 1, 0, []GroupPost{sales})
	d3.WindowFrom, d3.WindowTo = scanTo.Add(-12*time.Hour), scanTo.Add(12*time.Hour)
	s.now = func() time.Time { return scanTo.Add(12*time.Hour + time.Minute) }
	r3, err := s.DeliverMuseScan(ctx, d3)
	if err != nil || r3.Results[0].Status != "imported" || !r3.Results[0].MarkSeen {
		t.Fatalf("after filter change: %+v %v", r3, err)
	}
	if again, err := s.DeliverMuseScan(ctx, d2); err != nil || !reflect.DeepEqual(again, r2) {
		t.Fatalf("old filtered receipt changed: %+v %v", again, err)
	}
}

func TestMuseScanEligibilityReEnforced(t *testing.T) {
	ctx := t.Context()
	mk := func() (*Service, MuseDelivery) {
		s := newSvc(t)
		configuredMuse(t, s, false)
		return s, part("scan_elig", "elig_p1", 1, 1, 1, 1, 0, scanPosts(1, 1))
	}
	blocked := func(name string, s *Service, d MuseDelivery) {
		t.Helper()
		if r, err := s.DeliverMuseScan(ctx, d); !errors.Is(err, ErrMuseBlocked) || r.Committed {
			t.Fatalf("%s: %+v %v", name, r, err)
		}
	}
	s, d := mk()
	d.Group = "999999"
	blocked("wrong group", s, d)
	s, d = mk()
	s.PauseGroup(ctx, MuseGroup, true)
	blocked("paused", s, d)
	s, d = mk()
	s.SetGroupStatus(ctx, MuseGroup, "", FBPrivate, "")
	blocked("private", s, d)
	s, d = mk()
	s.SetGroupStatus(ctx, MuseGroup, "", FBUnavailable, "")
	blocked("unavailable/deleted", s, d)
	s, d = mk()
	s.UnfollowGroup(ctx, MuseGroup)
	blocked("unfollowed", s, d)
	s, d = mk()
	s.SetSourceOn(ctx, "facebook", false)
	blocked("source off", s, d)
	s, d = mk()
	s.SetCrawlSchedule(ctx, "facebook", 0)
	blocked("interval off", s, d)
	// Empty search terms: followed public group, no terms at all.
	s = newSvc(t)
	s.FollowGroup(ctx, "https://facebook.com/groups/"+MuseGroup+"/")
	s.SetGroupStatus(ctx, MuseGroup, "G", FBPublic, "")
	s.SetHosted(HostedInfo{Owner: true, MuseConfig: true})
	s.now = func() time.Time { return scanTo.Add(time.Minute) } // injected clock, as configuredMuse sets
	blocked("empty terms", s, part("scan_elig", "elig_p1", 1, 1, 1, 1, 0, scanPosts(1, 1)))
	// Same IDs on two boards import independently.
	a, da := mk()
	b, db := mk()
	for _, x := range []struct {
		s *Service
		d MuseDelivery
	}{{a, da}, {b, db}} {
		if r, err := x.s.DeliverMuseScan(ctx, x.d); err != nil || r.Imported != 1 {
			t.Fatalf("two boards: %+v %v", r, err)
		}
	}
}

func TestMuseConfigChangeDuringDelivery(t *testing.T) {
	ctx := t.Context()
	s := newSvc(t)
	configuredMuse(t, s, true)
	// Full scan today establishes coverage + full reconciliation.
	if _, err := s.DeliverMuseScan(ctx, part("scan_cc1", "cc1_p1", 1, 1, 0, 0, 0, nil)); err != nil {
		t.Fatal(err)
	}
	cfg, _ := s.MuseFacebookConfig(ctx)
	if cfg.Groups[0].ScanMode != "incremental" {
		t.Fatalf("expected incremental, got %+v", cfg.Groups[0])
	}
	// A filter change during the day forces the next scan back to full.
	addTerms(t, s, "negative_company", "acme")
	cfg, _ = s.MuseFacebookConfig(ctx)
	if cfg.Groups[0].ScanMode != "full" {
		t.Fatalf("filter change did not force full: %+v", cfg.Groups[0])
	}
	// Store level: a delivery prepared against stale keywords rolls back.
	sets, err := s.st.AllKeywords(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stale := store.FBDelivery{Group: MuseGroup, Keywords: sets, SourceSetting: sourcesOffKey,
		ReceiptKey: "muse.receipt.v1.stale_01", Receipt: "{}", Now: scanTo}
	addTerms(t, s, "negative_company", "globex")
	if _, err := s.st.CommitFBDelivery(ctx, stale, nil); !errors.Is(err, store.ErrDeliveryChanged) {
		t.Fatalf("stale keywords: %v", err)
	}
	if _, ok, _ := s.st.Setting(ctx, stale.ReceiptKey); ok {
		t.Fatal("stale delivery left a receipt")
	}
}

func TestMuseDueSlotsBoundariesAndIntervals(t *testing.T) {
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, ict) }
	// Default 360: slots 02/08/14/20 ICT.
	for _, tc := range []struct {
		last, now, next time.Time
		due             bool
	}{
		{at(18, 2, 0), at(18, 7, 57), at(18, 8, 0), false},
		{at(18, 2, 0), at(18, 7, 58), at(18, 8, 0), true}, // two-minute early allowance
		{at(18, 8, 0), at(18, 13, 59), at(18, 14, 0), true},
		{at(18, 14, 0), at(18, 19, 0), at(18, 20, 0), false},
		{at(18, 20, 0), at(19, 1, 59), at(19, 2, 0), true}, // daily rollover
		{at(18, 14, 1), at(18, 19, 59), at(18, 20, 0), true},
	} {
		due, next := museDue(tc.now, tc.last, 360)
		if due != tc.due || !next.Equal(tc.next) {
			t.Fatalf("last %v now %v: due %v next %v", tc.last, tc.now, due, next)
		}
	}
	// Custom shared intervals.
	if due, next := museDue(at(18, 9, 30), at(18, 8, 0), 60); !due || !next.Equal(at(18, 9, 0)) {
		t.Fatalf("60m: %v %v", due, next)
	}
	if due, next := museDue(at(18, 13, 0), at(18, 8, 0), 720); due || !next.Equal(at(18, 14, 0)) {
		t.Fatalf("720m: %v %v", due, next)
	}
	if due, next := museDue(at(18, 8, 0), time.Time{}, 360); !due || !next.Equal(at(18, 8, 0)) {
		t.Fatalf("new group due immediately: %v %v", due, next)
	}
}

func TestMuseIncrementalModeDecisions(t *testing.T) {
	ctx := t.Context()
	s := newSvc(t)
	configuredMuse(t, s, true)
	cfg := func() MuseScanGroup {
		t.Helper()
		c, err := s.MuseFacebookConfig(ctx)
		if err != nil || len(c.Groups) != 1 {
			t.Fatalf("config %+v %v", c, err)
		}
		return c.Groups[0]
	}
	if g := cfg(); g.ScanMode != "full" || !g.Due {
		t.Fatalf("first use: %+v", g)
	}
	// Full reconciliation today, then incremental with 30-minute overlap.
	if _, err := s.DeliverMuseScan(ctx, part("scan_im1", "im1_p1", 1, 1, 0, 0, 0, nil)); err != nil {
		t.Fatal(err)
	}
	g := cfg()
	wantFrom := scanTo.Add(-museOverlap).Format(time.RFC3339)
	if g.ScanMode != "incremental" || g.ScanFrom != wantFrom {
		t.Fatalf("incremental hint: %+v want scan_from %s", g, wantFrom)
	}
	// Deliver that incremental scan (window ends 6h later).
	from := scanTo.Add(-museOverlap)
	d := part("scan_im2", "im2_p1", 1, 1, 3, 1, 0, scanPosts(7, 1))
	d.WindowFrom, d.WindowTo = scanTo.Add(-18*time.Hour), scanTo.Add(6*time.Hour)
	d.Stats.Mode, d.Stats.ScanFrom = "incremental", &from
	s.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
	if _, err := s.DeliverMuseScan(ctx, d); err != nil {
		t.Fatal(err)
	}
	if !coverage(t, s).Equal(scanTo.Add(6 * time.Hour)) {
		t.Fatalf("incremental coverage %v", coverage(t, s))
	}
	// Next Vietnam calendar day: full reconciliation again.
	s.now = func() time.Time { return time.Date(2026, 12, 19, 2, 1, 0, 0, ict) }
	if g := cfg(); g.ScanMode != "full" {
		t.Fatalf("daily rollover: %+v", g)
	}
	// Stale coverage / gap beyond 24h: full, and the gap is visible.
	st, _ := s.museState(ctx, MuseGroup, MuseGroup)
	mode, _ := museScanMode(scanTo.Add(72*time.Hour), true, st, "")
	if mode != "full" {
		t.Fatal("gap beyond lookback not full")
	}
	// The full 30-minute overlap is required (R-HST16: the scan starts at
	// the coverage end minus 30 minutes). This test previously allowed a
	// shortened 10-minute overlap to advance coverage; the owner review
	// reconciled that with the plan and R-HST16 in favour of requiring
	// the whole overlap, so a shortened overlap is now recorded
	// incomplete with a full scan required, like a real gap.
	for _, tc := range []struct {
		name     string
		scanFrom time.Time
		covered  bool
	}{
		{"full overlap", scanTo.Add(-museOverlap), true},
		{"shortened overlap", scanTo.Add(-10 * time.Minute), false},
		{"gap", scanTo.Add(10 * time.Minute), false},
	} {
		s2 := newSvc(t)
		configuredMuse(t, s2, true)
		if _, err := s2.DeliverMuseScan(ctx, part("scan_base", "base_p1", 1, 1, 0, 0, 0, nil)); err != nil {
			t.Fatal(err)
		}
		d := part("scan_next", "next_p1", 1, 1, 0, 0, 0, nil)
		d.WindowFrom, d.WindowTo = scanTo.Add(-18*time.Hour), scanTo.Add(6*time.Hour)
		s2.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
		d.Stats.Mode, d.Stats.ScanFrom = "incremental", &tc.scanFrom
		if _, err := s2.DeliverMuseScan(ctx, d); err != nil {
			t.Fatal(err)
		}
		got := coverage(t, s2).Equal(scanTo.Add(6 * time.Hour))
		if got != tc.covered {
			t.Fatalf("%s: covered %v want %v", tc.name, got, tc.covered)
		}
		if !tc.covered {
			if st := groupStatus(t, s2); st.State != "incomplete" || st.FailureCategory != failCoverageGap ||
				st.LastSuccessAt != scanTo.Format(time.RFC3339) {
				t.Fatalf("%s: status %+v", tc.name, st)
			}
			c2, _ := s2.MuseFacebookConfig(ctx)
			if c2.Groups[0].ScanMode != "full" {
				t.Fatalf("%s: next scan not full: %+v", tc.name, c2.Groups[0])
			}
		}
	}
	// Switch off: always full, whatever the coverage.
	s3 := newSvc(t)
	configuredMuse(t, s3, false)
	if _, err := s3.DeliverMuseScan(ctx, part("scan_off", "off_p1", 1, 1, 0, 0, 0, nil)); err != nil {
		t.Fatal(err)
	}
	c3, _ := s3.MuseFacebookConfig(ctx)
	if c3.Groups[0].ScanMode != "full" || c3.Groups[0].ScanFrom != "" {
		t.Fatalf("switch off: %+v", c3.Groups[0])
	}
	// Reactivation forces full.
	s.PauseGroup(ctx, MuseGroup, true)
	s.PauseGroup(ctx, MuseGroup, false)
	s.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
	if g := cfg(); g.ScanMode != "full" {
		t.Fatalf("reactivation: %+v", g)
	}
}

func TestMuseStatusStates(t *testing.T) {
	ctx := t.Context()
	s := newSvc(t)
	configuredMuse(t, s, false)
	if st := groupStatus(t, s); st.State != "never_reported" {
		t.Fatalf("never: %+v", st)
	}
	s.PauseGroup(ctx, MuseGroup, true)
	if st := groupStatus(t, s); st.State != "paused" {
		t.Fatalf("paused: %+v", st)
	}
	s.PauseGroup(ctx, MuseGroup, false)
	s.SetSourceOn(ctx, "facebook", false)
	if st := groupStatus(t, s); st.State != "disabled" {
		t.Fatalf("disabled: %+v", st)
	}
	s.SetSourceOn(ctx, "facebook", true)
	// Missed report: complete scan, then silence past due + grace.
	if _, err := s.DeliverMuseScan(ctx, part("scan_st1", "st1_p1", 1, 1, 0, 0, 0, nil)); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return scanTo.Add(6*time.Hour + MuseOverdueGrace + time.Minute) }
	if st := groupStatus(t, s); st.State != "overdue" {
		t.Fatalf("missed report: %+v", st)
	}
	// Non-owner boards get no Muse status at all.
	plain := newSvc(t)
	allowMuse(t, plain)
	groups, err := plain.FBGroups(ctx)
	if err != nil || len(groups) != 1 || groups[0].Muse != nil {
		t.Fatalf("plain board leaked status: %+v %v", groups, err)
	}
}

// --- Synthetic paging comparison (section 4) -----------------------------
//
// A recorded feed of posts, newest first in pages. A scan reads pages until
// a trustworthy boundary: for an ordered feed that is the first post older
// than the scan range; for an unordered feed (pinned/out-of-order posts) no
// early stop is trustworthy, so it pages to exhaustion.

type feedPost struct {
	id int
	at time.Time
}

func simulateScan(pages [][]feedPost, from, to time.Time, ordered bool) (requests int, ids []int) {
	seen := map[int]bool{}
	for _, page := range pages {
		requests++
		stop := false
		for _, p := range page {
			if !p.at.Before(from) && p.at.Before(to) && !seen[p.id] {
				seen[p.id] = true
				ids = append(ids, p.id)
			}
			if ordered && p.at.Before(from) {
				stop = true
			}
		}
		if stop {
			break
		}
	}
	sort.Ints(ids)
	return requests, ids
}

func TestMusePagingComparisonSynthetic(t *testing.T) {
	// Busy ordered feed: a post every 10 minutes for 24h, pages of 20.
	var feed []feedPost
	for i := 0; i < 144; i++ {
		feed = append(feed, feedPost{id: i + 1, at: scanTo.Add(-time.Duration(i) * 10 * time.Minute)})
	}
	var pages [][]feedPost
	for i := 0; i < len(feed); i += 20 {
		end := min(i+20, len(feed))
		pages = append(pages, feed[i:end])
	}
	fullReq, fullIDs := simulateScan(pages, scanTo.Add(-24*time.Hour), scanTo, true)
	// Incremental 6h later: coverage end scanTo, overlap 30m.
	incFrom := scanTo.Add(-museOverlap)
	var feed2 []feedPost
	for i := 0; i < 180; i++ { // 30h of posts by the next slot
		feed2 = append(feed2, feedPost{id: 1000 + i, at: scanTo.Add(6 * time.Hour).Add(-time.Duration(i) * 10 * time.Minute)})
	}
	var pages2 [][]feedPost
	for i := 0; i < len(feed2); i += 20 {
		end := min(i+20, len(feed2))
		pages2 = append(pages2, feed2[i:end])
	}
	incReq, incIDs := simulateScan(pages2, incFrom, scanTo.Add(6*time.Hour), true)
	fullReq2, fullIDs2 := simulateScan(pages2, scanTo.Add(-18*time.Hour), scanTo.Add(6*time.Hour), true)
	t.Logf("page requests: full(24h)=%d posts=%d; next slot full=%d posts=%d incremental(6.5h range)=%d posts=%d",
		fullReq, len(fullIDs), fullReq2, len(fullIDs2), incReq, len(incIDs))
	if incReq >= fullReq2 {
		t.Fatalf("incremental did not save requests: %d vs %d", incReq, fullReq2)
	}
	// No eligible ID in the incremental range is missing vs the full scan.
	inFull := map[int]bool{}
	for _, id := range fullIDs2 {
		inFull[id] = true
	}
	for _, id := range incIDs {
		if !inFull[id] {
			t.Fatalf("incremental found %d outside full scan", id)
		}
	}
	// Boundary: [from,to) — at from counts, at to does not.
	_, ids := simulateScan([][]feedPost{{{1, incFrom}, {2, scanTo.Add(6 * time.Hour)}, {3, incFrom.Add(-time.Minute)}}},
		incFrom, scanTo.Add(6*time.Hour), true)
	if !reflect.DeepEqual(ids, []int{1}) {
		t.Fatalf("boundary ids %v", ids)
	}
	// Overlapping pages and a late post inside the overlap deduplicate.
	overlap := [][]feedPost{
		{{10, scanTo.Add(time.Hour)}, {11, scanTo.Add(50 * time.Minute)}},
		{{11, scanTo.Add(50 * time.Minute)}, {12, scanTo.Add(-20 * time.Minute)}}, // late, in overlap
		{{13, scanTo.Add(-time.Hour)}},
	}
	req, ids := simulateScan(overlap, incFrom, scanTo.Add(6*time.Hour), true)
	if req != 3 || !reflect.DeepEqual(ids, []int{10, 11, 12}) {
		t.Fatalf("overlap: req %d ids %v", req, ids)
	}
	// Unordered feed with a pinned old post first: early stop would miss
	// posts, so unordered scans page to exhaustion and miss nothing.
	unordered := [][]feedPost{
		{{99, scanTo.Add(-48 * time.Hour)}, {20, scanTo.Add(time.Hour)}},
		{{21, scanTo.Add(2 * time.Hour)}},
	}
	req, ids = simulateScan(unordered, incFrom, scanTo.Add(6*time.Hour), false)
	if req != 2 || !reflect.DeepEqual(ids, []int{20, 21}) {
		t.Fatalf("unordered: req %d ids %v", req, ids)
	}
	if _, naive := simulateScan(unordered, incFrom, scanTo.Add(6*time.Hour), true); reflect.DeepEqual(naive, []int{20, 21}) {
		t.Fatal("naive early stop unexpectedly safe on unordered feed")
	}
}

func TestMuseSharedIntervalChangeAffectsAllGroups(t *testing.T) {
	ctx := t.Context()
	s := newSvc(t)
	configuredMuse(t, s, false)
	if _, _, err := s.FollowGroup(ctx, "https://facebook.com/groups/123456789/"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetGroupStatus(ctx, "123456789", "Second", FBPublic, ""); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.MuseFacebookConfig(ctx)
	if err != nil || len(cfg.Groups) != 2 || cfg.EveryMinutes != 360 {
		t.Fatalf("before: %+v %v", cfg, err)
	}
	if _, err := s.SetCrawlSchedule(ctx, "facebook", 120); err != nil {
		t.Fatal(err)
	}
	cfg, err = s.MuseFacebookConfig(ctx)
	if err != nil || cfg.EveryMinutes != 120 || len(cfg.Groups) != 2 {
		t.Fatalf("after one interval change: %+v %v", cfg, err)
	}
	// Disabled polling still returns a readable config with no targets.
	if _, err := s.SetCrawlSchedule(ctx, "facebook", 0); err != nil {
		t.Fatal(err)
	}
	cfg, err = s.MuseFacebookConfig(ctx)
	if err != nil || cfg.Enabled || len(cfg.Groups) != 0 || cfg.EveryMinutes != 0 {
		t.Fatalf("disabled poll: %+v %v", cfg, err)
	}
}
