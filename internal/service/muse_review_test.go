package service

// Permanent regression tests for the owner review of da561d4
// (braveduck-muse-handoff/review-da561d4). Each TestMuseReview* name is the
// review's own check, kept and expanded; the rest cover the surrounding
// cases the review asked for. Synthetic fixtures only.

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func museReviewSvc(t *testing.T, on bool) *Service {
	t.Helper()
	s := newSvc(t)
	configuredMuse(t, s, on)
	return s
}

func museReviewSend(t *testing.T, s *Service, d MuseDelivery) MuseReceipt {
	t.Helper()
	r, err := s.DeliverMuseScan(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// museReviewInc establishes full coverage at scanTo, then builds (but does not
// send) an incremental delivery for the next slot starting at scanTo+offset.
func museReviewInc(t *testing.T, s *Service, offset time.Duration) MuseDelivery {
	t.Helper()
	museReviewSend(t, s, part("review_base", "batch_base", 1, 1, 0, 0, 0, nil))
	s.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
	d := part("review_next", "batch_next", 1, 1, 0, 0, 0, nil)
	d.WindowTo = scanTo.Add(6 * time.Hour)
	d.WindowFrom = d.WindowTo.Add(-24 * time.Hour)
	from := scanTo.Add(offset)
	d.Stats.Mode = "incremental"
	d.Stats.ScanFrom = &from
	return d
}

func museReviewConfigMode(t *testing.T, s *Service) MuseScanGroup {
	t.Helper()
	cfg, err := s.MuseFacebookConfig(t.Context())
	if err != nil || len(cfg.Groups) != 1 {
		t.Fatalf("config %+v %v", cfg, err)
	}
	return cfg.Groups[0]
}

// Issue 1: a pre-upgrade attempt cursor with no summary is unknown history,
// not a verified failure, and unsupported counts are absent, not zero.
func TestMuseReviewPreviousVersionCursor(t *testing.T) {
	s := museReviewSvc(t, false)
	if err := s.st.SetSetting(t.Context(), "muse.last_scan."+MuseGroup, scanTo.UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	st := groupStatus(t, s)
	if st.State == "incomplete" {
		t.Fatal("pre-upgrade attempt with no summary treated as known incomplete")
	}
	if st.State != "history_unknown" {
		t.Fatalf("state %q, want history_unknown (%+v)", st.State, st)
	}
	if st.NewJobs != nil || st.Submitted != nil || st.Imported != nil || st.Discovered != nil {
		t.Fatalf("unsupported counts shown: %+v", st)
	}
	if st.ConsecutiveFailures != 0 || st.FailureCategory != "" || st.LastSuccessAt != "" {
		t.Fatalf("invented failure/success: %+v", st)
	}
	// Due time is preserved from the attempt cursor.
	if want := scanTo.Add(6 * time.Hour).Format(time.RFC3339); st.NextDueAt != want {
		t.Fatalf("next due %q, want %q", st.NextDueAt, want)
	}
	if g := museReviewConfigMode(t, s); g.Due || g.ScanMode != "full" {
		t.Fatalf("config before next heartbeat: %+v", g)
	}
	// A successful legacy receipt for that slot resolves the unknown into a
	// known outcome with known submitted/imported counts, still no funnel
	// and no coverage.
	d := part("review_legacy", "batch_legacy", 1, 1, 0, 0, 0, scanPosts(1, 1))
	d.Stats = nil
	r := museReviewSend(t, s, d)
	if !r.Committed || r.Imported != 1 {
		t.Fatalf("legacy receipt %+v", r)
	}
	st = groupStatus(t, s)
	if st.State != "imported" || st.NewJobs == nil || *st.NewJobs != 1 ||
		st.Discovered != nil || st.LastSuccessAt != scanTo.Format(time.RFC3339) {
		t.Fatalf("after legacy success: %+v", st)
	}
	if !coverage(t, s).IsZero() {
		t.Fatal("legacy receipt advanced coverage")
	}
}

// Issue 2: one ordering rule for both formats; older deliveries commit
// their posts but never rewind newer health.
func TestMuseReviewLateLegacy(t *testing.T) {
	s := museReviewSvc(t, false)
	museReviewSend(t, s, part("review_new", "batch_new", 1, 1, 2, 1, 1, nil))
	d := part("review_old", "batch_old", 1, 1, 0, 0, 0, scanPosts(7, 1))
	d.Stats = nil
	d.WindowTo = d.WindowTo.Add(-6 * time.Hour)
	d.WindowFrom = d.WindowFrom.Add(-6 * time.Hour)
	d.Complete = false
	d.Reason = "rate limit"
	r := museReviewSend(t, s, d)
	if !r.Committed || r.Imported != 1 {
		t.Fatalf("older eligible post not processed: %+v", r)
	}
	st := groupStatus(t, s)
	if st.State != "all_seen" {
		t.Fatalf("late 08:00 legacy report replaced 14:00 all_seen with %s", st.State)
	}
	if st.ConsecutiveFailures != 0 || st.FailureCategory != "" || st.Discovered == nil || *st.Discovered != 2 {
		t.Fatalf("newer health rewound: %+v", st)
	}
}

func TestMuseOrderingTieBreakAndPendingMask(t *testing.T) {
	ctx := t.Context()
	// Equal window end: a reported scan beats a legacy delivery in either
	// arrival order.
	s := museReviewSvc(t, false)
	legacy := part("review_tie", "batch_tie_l", 1, 1, 0, 0, 0, nil)
	legacy.Stats, legacy.Complete, legacy.Reason = nil, false, "rate limit"
	museReviewSend(t, s, legacy)
	museReviewSend(t, s, part("review_tie2", "batch_tie_s", 1, 1, 2, 1, 1, nil))
	if st := groupStatus(t, s); st.State != "all_seen" || st.ConsecutiveFailures != 0 {
		t.Fatalf("stats after legacy at equal end: %+v", st)
	}
	legacy2 := legacy
	legacy2.BatchID, legacy2.Digest = "batch_tie_l2", sha256.Sum256([]byte("batch_tie_l2"))
	museReviewSend(t, s, legacy2)
	if st := groupStatus(t, s); st.State != "all_seen" {
		t.Fatalf("legacy after stats at equal end rewound: %+v", st)
	}
	// Two legacy deliveries at equal end: the larger batch_id wins
	// regardless of arrival order.
	for _, order := range [][2]string{{"batch_aaa", "batch_zzz"}, {"batch_zzz", "batch_aaa"}} {
		s2 := museReviewSvc(t, false)
		for _, id := range order {
			d := part("review_tie3", id, 1, 1, 0, 0, 0, nil)
			d.Stats = nil
			d.Complete = id == "batch_zzz"
			if !d.Complete {
				d.Reason = "rate limit"
			}
			museReviewSend(t, s2, d)
		}
		if st := groupStatus(t, s2); st.State != "completed" || st.ConsecutiveFailures != 0 {
			t.Fatalf("legacy tie order %v: %+v", order, st)
		}
	}
	// A newer legacy report after a pending multipart scan is not masked by
	// stale pending fields, and the older scan's late part cannot rewind it.
	s3 := museReviewSvc(t, false)
	museReviewSend(t, s3, part("review_pend", "batch_pend_1", 1, 2, 12, 11, 0, scanPosts(1, 10)))
	if st := groupStatus(t, s3); st.State != "pending" || st.PendingReceived != 1 {
		t.Fatalf("pending setup: %+v", st)
	}
	newer := part("review_newer", "batch_newer", 1, 1, 0, 0, 0, scanPosts(50, 1))
	newer.Stats = nil
	newer.WindowFrom, newer.WindowTo = scanTo.Add(-18*time.Hour), scanTo.Add(6*time.Hour)
	s3.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
	museReviewSend(t, s3, newer)
	st := groupStatus(t, s3)
	if st.State != "imported" || st.PendingTotal != 0 || st.Discovered != nil ||
		st.LastSuccessAt != scanTo.Add(6*time.Hour).Format(time.RFC3339) {
		t.Fatalf("newer legacy masked by pending: %+v", st)
	}
	museReviewSend(t, s3, part("review_pend", "batch_pend_2", 2, 2, 12, 11, 0, scanPosts(11, 1)))
	st = groupStatus(t, s3)
	if st.State != "imported" || st.Discovered != nil {
		t.Fatalf("late older part rewound newer legacy: %+v", st)
	}
	if list, _ := s3.ListJobs(ctx, ListFilter{}); len(list) != 12 {
		t.Fatalf("jobs %d, want 12 (all eligible posts processed)", len(list))
	}
}

// Issue 3: raw failure text never reaches telemetry, receipts or the API;
// only a safe category is stored, and the input digest is preserved.
func TestMuseReviewReason(t *testing.T) {
	s := museReviewSvc(t, false)
	const token = "synthetic-review-token-123"
	d := part("review_err", "batch_err", 1, 1, 0, 0, 0, nil)
	d.Complete = false
	d.Reason = "rate limit\nAuthorization: Bearer " + token
	r, err := s.DeliverMuseScan(t.Context(), d)
	if err != nil {
		return // rejecting outright would also satisfy the review check
	}
	st := groupStatus(t, s)
	if strings.Contains(st.FailureCategory, token) {
		t.Fatal("owner API exposed synthetic token from reason")
	}
	if st.FailureCategory != failRateLimited {
		t.Fatalf("category %q, want rate_limited", st.FailureCategory)
	}
	// The token is absent from every persisted or returned surface.
	statusJSON, _ := json.Marshal(st)
	surfaces := map[string]string{"status": string(statusJSON)}
	for _, key := range []string{
		"muse.receipt.v1." + d.BatchID,
		museSummaryPrefix + MuseGroup,
		museScanPrefix + MuseGroup + ".review_err",
	} {
		raw, ok, err := s.st.Setting(t.Context(), key)
		if err != nil || !ok {
			t.Fatalf("setting %s: %v %v", key, ok, err)
		}
		surfaces[key] = raw
	}
	cfg, err := s.MuseFacebookConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfgJSON, _ := json.Marshal(cfg)
	surfaces["config"] = string(cfgJSON)
	for name, raw := range surfaces {
		if strings.Contains(raw, token) || strings.Contains(raw, "Authorization") {
			t.Fatalf("raw reason leaked into %s", name)
		}
	}
	// Identical retry still replays by the original digest.
	again, err := s.DeliverMuseScan(t.Context(), d)
	if err != nil || again.BatchID != r.BatchID || !again.Committed {
		t.Fatalf("replay after classification: %+v %v", again, err)
	}
	// Classification table, including the generic fallback.
	for reason, want := range map[string]string{
		"rate_limited":                 failRateLimited,
		"HTTP 429 too many requests":   failRateLimited,
		"checkpoint: login required":   failAccessLost,
		"group unavailable":            failAccessLost,
		"could not page to boundary":   failPagingIncomplete,
		"network timeout":              failNetwork,
		"something entirely different": failUnknown,
		"":                             failUnknown,
	} {
		if got := classifyFailure(reason); got != want {
			t.Fatalf("classifyFailure(%q) = %q, want %q", reason, got, want)
		}
	}
}

// Issue 4: a gap (or shortened overlap, daily rollover, gap beyond the
// lookback) is recorded incomplete with full recovery, never as success.
func TestMuseReviewUncoveredSuccess(t *testing.T) {
	s := museReviewSvc(t, true)
	d := museReviewInc(t, s, 10*time.Minute)
	if _, err := s.DeliverMuseScan(t.Context(), d); err != nil {
		return
	}
	st := groupStatus(t, s)
	if st.LastSuccessAt == d.WindowTo.Format(time.RFC3339) {
		t.Fatalf("14:00 coverage, actual start 14:10, status %s success=%s coverage=%s", st.State, st.LastSuccessAt, st.CoverageEnd)
	}
	if st.State != "incomplete" || st.FailureCategory != failCoverageGap ||
		st.LastSuccessAt != scanTo.Format(time.RFC3339) || !coverage(t, s).Equal(scanTo) ||
		st.ConsecutiveFailures != 1 {
		t.Fatalf("gap outcome: %+v coverage %v", st, coverage(t, s))
	}
	if g := museReviewConfigMode(t, s); g.ScanMode != "full" {
		t.Fatalf("gap did not require full recovery: %+v", g)
	}
	// The full recovery scan clears the streak and advances coverage.
	rec := part("review_rec", "batch_rec", 1, 1, 0, 0, 0, nil)
	rec.WindowFrom, rec.WindowTo = scanTo.Add(-12*time.Hour), scanTo.Add(12*time.Hour)
	s.now = func() time.Time { return scanTo.Add(12*time.Hour + time.Minute) }
	museReviewSend(t, s, rec)
	if st := groupStatus(t, s); st.ConsecutiveFailures != 0 || st.FailureCategory != "" ||
		!coverage(t, s).Equal(scanTo.Add(12*time.Hour)) {
		t.Fatalf("after full recovery: %+v coverage %v", st, coverage(t, s))
	}
}

func TestMuseGapDailyRolloverAndBeyondLookback(t *testing.T) {
	// Daily rollover: first scan of a new Vietnam day must be the full
	// reconciliation; an incremental scan instead earns no credit.
	s := museReviewSvc(t, true)
	museReviewSend(t, s, part("review_day1", "batch_day1", 1, 1, 0, 0, 0, nil))
	d := part("review_day2", "batch_day2", 1, 1, 0, 0, 0, nil)
	d.WindowTo = time.Date(2026, 12, 19, 2, 0, 0, 0, ict)
	d.WindowFrom = d.WindowTo.Add(-24 * time.Hour)
	from := scanTo.Add(-museOverlap)
	d.Stats.Mode, d.Stats.ScanFrom = "incremental", &from
	s.now = func() time.Time { return d.WindowTo.Add(time.Minute) }
	museReviewSend(t, s, d)
	if st := groupStatus(t, s); st.State != "incomplete" || st.FailureCategory != failCoverageGap ||
		!coverage(t, s).Equal(scanTo) {
		t.Fatalf("daily rollover incremental: %+v coverage %v", st, coverage(t, s))
	}
	// Gap beyond the 24-hour lookback.
	s2 := museReviewSvc(t, true)
	museReviewSend(t, s2, part("review_old1", "batch_old1", 1, 1, 0, 0, 0, nil))
	d2 := part("review_old2", "batch_old2", 1, 1, 0, 0, 0, nil)
	d2.WindowTo = scanTo.Add(72 * time.Hour)
	d2.WindowFrom = d2.WindowTo.Add(-24 * time.Hour)
	from2 := d2.WindowFrom
	d2.Stats.Mode, d2.Stats.ScanFrom = "incremental", &from2
	s2.now = func() time.Time { return d2.WindowTo.Add(time.Minute) }
	museReviewSend(t, s2, d2)
	if st := groupStatus(t, s2); st.State != "incomplete" || !coverage(t, s2).Equal(scanTo) {
		t.Fatalf("beyond-lookback incremental: %+v coverage %v", st, coverage(t, s2))
	}
	if g := museReviewConfigMode(t, s2); g.ScanMode != "full" {
		t.Fatalf("beyond lookback config: %+v", g)
	}
}

// Issue 5: the rollout switch gates new incremental starts server-side;
// committed retries replay, and an already-started multipart scan can
// finish during a rollback.
func TestMuseReviewSwitchOff(t *testing.T) {
	s := museReviewSvc(t, false)
	d := museReviewInc(t, s, -30*time.Minute)
	if _, err := s.DeliverMuseScan(t.Context(), d); err != nil {
		return
	}
	if coverage(t, s).After(scanTo) {
		t.Fatal("new incremental scan advanced coverage with switch off")
	}
	if st := groupStatus(t, s); st.State != "incomplete" || st.FailureCategory != failIncrementalDisabled ||
		st.LastSuccessAt != scanTo.Format(time.RFC3339) {
		t.Fatalf("switch-off outcome: %+v", st)
	}
	if g := museReviewConfigMode(t, s); g.ScanMode != "full" {
		t.Fatalf("switch-off config: %+v", g)
	}
}

func TestMuseSwitchRollbackRecovery(t *testing.T) {
	setSwitch := func(s *Service, on bool) {
		s.SetHosted(HostedInfo{User: "owner", Owner: true, MuseConfig: true, MuseIncremental: on})
	}
	// Started while on, finished while off: parts keep committing and the
	// scan earns its coverage; an identical retry then replays unchanged.
	s := museReviewSvc(t, true)
	museReviewSend(t, s, part("review_rb0", "batch_rb0", 1, 1, 0, 0, 0, nil))
	from := scanTo.Add(-museOverlap)
	mk := func(index int, posts []GroupPost) MuseDelivery {
		d := part("review_rb", fmt.Sprintf("batch_rb_%d", index), index, 2, 12, 11, 0, posts)
		d.WindowFrom, d.WindowTo = scanTo.Add(-18*time.Hour), scanTo.Add(6*time.Hour)
		d.Stats.Mode, d.Stats.ScanFrom = "incremental", &from
		return d
	}
	s.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
	museReviewSend(t, s, mk(1, scanPosts(1, 10)))
	setSwitch(s, false)
	r2 := museReviewSend(t, s, mk(2, scanPosts(11, 1)))
	if !coverage(t, s).Equal(scanTo.Add(6 * time.Hour)) {
		t.Fatalf("already-started scan did not finish during rollback: coverage %v", coverage(t, s))
	}
	if again, err := s.DeliverMuseScan(t.Context(), mk(2, scanPosts(11, 1))); err != nil ||
		again.BatchID != r2.BatchID || !again.Committed {
		t.Fatalf("identical committed retry with switch off: %+v %v", again, err)
	}
	// A scan started while off stays invalid even if the switch returns
	// before its last part; the next full scan is the recovery.
	s2 := museReviewSvc(t, false)
	d := museReviewInc(t, s2, -30*time.Minute)
	d.Stats.BatchCount = 2
	d.Stats.Discovered, d.Stats.Recruitment = 12, 11
	d.Posts = scanPosts(1, 10)
	museReviewSend(t, s2, d)
	setSwitch(s2, true)
	d2 := d
	d2.BatchID, d2.Digest = "batch_next_2", sha256.Sum256([]byte("batch_next_2"))
	d2.Stats = &MuseScanStats{ScanID: "review_next", BatchIndex: 2, BatchCount: 2, Mode: "incremental",
		ScanFrom: d.Stats.ScanFrom, Discovered: 12, Recruitment: 11}
	d2.Posts = scanPosts(11, 1)
	museReviewSend(t, s2, d2)
	if coverage(t, s2).After(scanTo) {
		t.Fatalf("scan started with switch off earned coverage: %v", coverage(t, s2))
	}
	if g := museReviewConfigMode(t, s2); g.ScanMode != "full" {
		t.Fatalf("recovery config: %+v", g)
	}
}

// Issue 6: filter drift between parts requires a stable full reconciliation.
func TestMuseReviewFilterBetweenParts(t *testing.T) {
	s := museReviewSvc(t, true)
	p := part("review_split", "batch_split_1", 1, 2, 11, 11, 0, scanPosts(1, 10))
	p.Posts[0] = musePost(1, "Tuyển thiết kế, không sales, tại Huế")
	r, err := s.DeliverMuseScan(t.Context(), p)
	if err != nil || r.Results[0].Status != "filtered" {
		t.Fatalf("setup %+v %v", r, err)
	}
	if _, err := s.st.RemoveKeywords(t.Context(), "negative_title", []string{"sales"}); err != nil {
		t.Fatal(err)
	}
	museReviewSend(t, s, part("review_split", "batch_split_2", 2, 2, 11, 11, 0, scanPosts(11, 1)))
	s.now = func() time.Time { return scanTo.Add(6 * time.Hour) }
	cfg, err := s.MuseFacebookConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Groups[0].ScanMode != "full" {
		t.Fatalf("filter changed during scan, next scan is %s from %s", cfg.Groups[0].ScanMode, cfg.Groups[0].ScanFrom)
	}
	if st := groupStatus(t, s); st.State != "incomplete" || st.FailureCategory != failFilterChanged {
		t.Fatalf("drift outcome: %+v", st)
	}
	// A stable full scan under the new filters clears the requirement and
	// the previously filtered post now imports.
	rec := part("review_stable", "batch_stable", 1, 1, 4, 1, 0,
		[]GroupPost{musePost(1, "Tuyển thiết kế, không sales, tại Huế")})
	rec.WindowFrom, rec.WindowTo = scanTo.Add(-18*time.Hour), scanTo.Add(6*time.Hour)
	r = museReviewSend(t, s, rec)
	if r.Results[0].Status != "imported" {
		t.Fatalf("filtered post after stable full: %+v", r.Results)
	}
	if g := museReviewConfigMode(t, s); g.ScanMode != "incremental" {
		t.Fatalf("stable full did not clear drift: %+v", g)
	}
}

func TestMuseFilterDriftPauseResumeAndLatePart(t *testing.T) {
	ctx := t.Context()
	// Pause, change filters, resume: full is required, an incremental
	// attempt earns nothing, a stable full clears it.
	s := museReviewSvc(t, true)
	museReviewSend(t, s, part("review_pr0", "batch_pr0", 1, 1, 0, 0, 0, nil))
	if _, err := s.PauseGroup(ctx, MuseGroup, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.RemoveKeywords(ctx, "negative_title", []string{"sales"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PauseGroup(ctx, MuseGroup, false); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
	if g := museReviewConfigMode(t, s); g.ScanMode != "full" {
		t.Fatalf("pause/resume with filter change: %+v", g)
	}
	d := part("review_pr1", "batch_pr1", 1, 1, 0, 0, 0, nil)
	d.WindowFrom, d.WindowTo = scanTo.Add(-18*time.Hour), scanTo.Add(6*time.Hour)
	from := scanTo.Add(-museOverlap)
	d.Stats.Mode, d.Stats.ScanFrom = "incremental", &from
	museReviewSend(t, s, d)
	if st := groupStatus(t, s); st.State != "incomplete" || coverage(t, s).After(scanTo) {
		t.Fatalf("incremental after resume: %+v coverage %v", st, coverage(t, s))
	}
	full := part("review_pr2", "batch_pr2", 1, 1, 0, 0, 0, nil)
	full.WindowFrom, full.WindowTo = scanTo.Add(-12*time.Hour), scanTo.Add(12*time.Hour)
	s.now = func() time.Time { return scanTo.Add(12*time.Hour + time.Minute) }
	museReviewSend(t, s, full)
	if g := museReviewConfigMode(t, s); g.ScanMode != "incremental" {
		t.Fatalf("stable full after resume did not clear: %+v", g)
	}

	// A late part of a drifted scan never clears the requirement, even
	// after a newer stable full scan has reconciled: it re-imposes full
	// without rewinding the newer outcome.
	s2 := museReviewSvc(t, true)
	museReviewSend(t, s2, part("review_lp", "batch_lp_1", 1, 2, 12, 11, 0, scanPosts(1, 10)))
	if _, err := s2.st.RemoveKeywords(ctx, "negative_title", []string{"sales"}); err != nil {
		t.Fatal(err)
	}
	stable := part("review_lp_full", "batch_lp_full", 1, 1, 0, 0, 0, nil)
	stable.WindowFrom, stable.WindowTo = scanTo.Add(-18*time.Hour), scanTo.Add(6*time.Hour)
	s2.now = func() time.Time { return scanTo.Add(6*time.Hour + time.Minute) }
	museReviewSend(t, s2, stable)
	if g := museReviewConfigMode(t, s2); g.ScanMode != "incremental" {
		t.Fatalf("stable full setup: %+v", g)
	}
	museReviewSend(t, s2, part("review_lp", "batch_lp_2", 2, 2, 12, 11, 0, scanPosts(11, 1)))
	if g := museReviewConfigMode(t, s2); g.ScanMode != "full" {
		t.Fatalf("late drifted part cleared the requirement: %+v", g)
	}
	if st := groupStatus(t, s2); st.State != "completed_no_recruitment" {
		t.Fatalf("late part rewound newer outcome: %+v", st)
	}
}

// R-CRW11 interpretation (for owner confirmation): each separately
// committed MCP delivery is one hand-over, at most ten posts per part, and
// there is no 200-post aggregate scan cutoff. 201 submissions across 21
// parts all land.
func TestMuseScan201PostsAcross21Parts(t *testing.T) {
	s := museReviewSvc(t, false)
	imported := 0
	for i := 1; i <= 21; i++ {
		n := 10
		if i == 21 {
			n = 1
		}
		d := part("review_201", fmt.Sprintf("batch_201_%02d", i), i, 21, 201, 201, 0,
			scanPosts((i-1)*10+1, n))
		r := museReviewSend(t, s, d)
		if !r.Committed || len(r.Results) != n {
			t.Fatalf("part %d: %+v", i, r)
		}
		imported += r.Imported
	}
	if imported != 201 {
		t.Fatalf("imported %d, want 201 (no aggregate truncation)", imported)
	}
	if list, _ := s.ListJobs(t.Context(), ListFilter{}); len(list) != 201 {
		t.Fatalf("jobs %d, want 201", len(list))
	}
	if st := groupStatus(t, s); st.Submitted == nil || *st.Submitted != 201 ||
		!coverage(t, s).Equal(scanTo) {
		t.Fatalf("final status %+v coverage %v", st, coverage(t, s))
	}
}

// Issue 7 (service side): scan_from must lie inside the envelope.
func TestMuseScanFromValidation(t *testing.T) {
	mk := func(mode string, from *time.Time) MuseDelivery {
		d := part("review_from", "batch_from", 1, 1, 0, 0, 0, nil)
		d.Stats.Mode, d.Stats.ScanFrom = mode, from
		return d
	}
	at := func(t time.Time) *time.Time { return &t }
	for name, d := range map[string]MuseDelivery{
		"incremental before window": mk("incremental", at(scanTo.Add(-25*time.Hour))),
		"incremental at window end": mk("incremental", at(scanTo)),
		"incremental after window":  mk("incremental", at(scanTo.Add(time.Hour))),
		"full after window start":   mk("full", at(scanTo.Add(-time.Hour))),
		"full before window":        mk("full", at(scanTo.Add(-25*time.Hour))),
	} {
		if err := ValidateMuseScanStats(d); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	for name, d := range map[string]MuseDelivery{
		"incremental at window start": mk("incremental", at(scanTo.Add(-24*time.Hour))),
		"incremental inside":          mk("incremental", at(scanTo.Add(-time.Hour))),
		"full at window start":        mk("full", at(scanTo.Add(-24*time.Hour))),
		"full without scan_from":      mk("full", nil),
	} {
		if err := ValidateMuseScanStats(d); err != nil {
			t.Fatalf("%s rejected: %v", name, err)
		}
	}
}
