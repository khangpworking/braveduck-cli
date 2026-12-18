package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/keyword"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Scan reporting (scan_stats) and split-batch delivery.
//
// A logical scan of one group has one stable scan_id and one or more parts
// (batch_id each, at most ten posts). The server keeps, per group, a bounded
// summary (muse.group_status.v1.<group>) and one record per scan
// (muse.scan.v1.<group>.<scan_id>) in the settings table, updated in the
// same transaction as the jobs and the part's receipt. No post text is kept
// in either record: only counts, timestamps and canonical post IDs.
//
// Two cursors are kept apart on purpose:
//   - muse.last_scan.<group>: the latest attempt's window end. museDue uses
//     it, so a failed attempt still consumes its scheduled slot.
//   - muse.coverage.<group>: the latest window end a complete scan fully
//     covered (every part committed). Only this may seed an incremental
//     scan. Legacy deliveries without scan_stats never advance it: their
//     coverage is unknown and a full scan is requested first.

const (
	museScanPrefix    = "muse.scan.v1."
	museSummaryPrefix = "muse.group_status.v1."
	museCoverageKey   = "muse.coverage."
	museLastFullKey   = "muse.last_full."

	// MuseOverdueGrace is how long after the shared due time a missing or
	// unfinished report counts as overdue rather than merely pending.
	MuseOverdueGrace = 15 * time.Minute
	// museOverlap is how far before the coverage end an incremental scan
	// re-reads, so boundary posts are seen twice rather than never.
	museOverlap = 30 * time.Minute

	maxScanCount = 100000 // discovered/recruitment/already_seen bound
	maxScanParts = 1000
)

var museIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,96}$`)

// MuseScanStats is the optional scan_stats object of a configured delivery.
// Counts are over unique canonical posts in the actual scan range:
// discovered in range, recruitment candidates among them, and candidates
// Muse had already seen. Submitted posts are recruitment minus already_seen
// for a complete scan.
type MuseScanStats struct {
	ScanID       string     `json:"scan_id"`
	BatchIndex   int        `json:"batch_index"`
	BatchCount   int        `json:"batch_count"`
	Mode         string     `json:"mode"` // "full" or "incremental"
	ScanFrom     *time.Time `json:"scan_from,omitempty"`
	Discovered   int        `json:"discovered"`
	Recruitment  int        `json:"recruitment"`
	AlreadySeen  int        `json:"already_seen"`
	PageRequests *int       `json:"page_requests,omitempty"`
}

// MuseDelivery is one validated envelope handed to DeliverMuseScan.
type MuseDelivery struct {
	Group      string
	WindowFrom time.Time
	WindowTo   time.Time
	BatchID    string
	Digest     [sha256.Size]byte
	Complete   bool
	Reason     string
	Posts      []GroupPost
	Stats      *MuseScanStats // nil for a legacy client
}

// ValidateMuseScanStats checks one part against its own totals. Cross-part
// consistency is checked again inside the delivery transaction.
func ValidateMuseScanStats(d MuseDelivery) error {
	st := d.Stats
	if st == nil {
		return nil
	}
	if !museIDPattern.MatchString(st.ScanID) {
		return fmt.Errorf("%w: scan_id must be 8-96 letters, digits, - or _", ErrInvalid)
	}
	if st.Mode != "full" && st.Mode != "incremental" {
		return fmt.Errorf("%w: scan mode must be full or incremental", ErrInvalid)
	}
	if st.BatchCount < 1 || st.BatchCount > maxScanParts || st.BatchIndex < 1 || st.BatchIndex > st.BatchCount {
		return fmt.Errorf("%w: batch_index/batch_count out of range", ErrInvalid)
	}
	for _, n := range []int{st.Discovered, st.Recruitment, st.AlreadySeen} {
		if n < 0 || n > maxScanCount {
			return fmt.Errorf("%w: scan counts out of range", ErrInvalid)
		}
	}
	if st.AlreadySeen > st.Recruitment || st.Recruitment > st.Discovered {
		return fmt.Errorf("%w: expected already_seen <= recruitment <= discovered", ErrInvalid)
	}
	if st.PageRequests != nil && (*st.PageRequests < 0 || *st.PageRequests > maxScanCount) {
		return fmt.Errorf("%w: page_requests out of range", ErrInvalid)
	}
	if st.ScanFrom != nil {
		if st.ScanFrom.Before(d.WindowFrom.Add(-2*time.Hour)) || !st.ScanFrom.Before(d.WindowTo) {
			return fmt.Errorf("%w: scan_from outside the window", ErrInvalid)
		}
	}
	if st.Mode == "incremental" && st.ScanFrom == nil {
		return fmt.Errorf("%w: an incremental scan must record scan_from", ErrInvalid)
	}
	if st.Mode == "full" && st.ScanFrom != nil && st.ScanFrom.After(d.WindowFrom) {
		return fmt.Errorf("%w: a full scan must read from the window start", ErrInvalid)
	}
	submitted := st.Recruitment - st.AlreadySeen
	if d.Complete {
		want := 1
		if submitted > 0 {
			want = (submitted + 9) / 10
		}
		if st.BatchCount != want {
			return fmt.Errorf("%w: a complete scan of %d submitted posts has %d part(s), not %d", ErrInvalid, submitted, want, st.BatchCount)
		}
		wantSize := 10
		if st.BatchIndex == st.BatchCount {
			wantSize = submitted - 10*(st.BatchCount-1)
		}
		if len(d.Posts) != wantSize {
			return fmt.Errorf("%w: part %d of %d must hold %d posts, not %d", ErrInvalid, st.BatchIndex, st.BatchCount, wantSize, len(d.Posts))
		}
	} else {
		// Partial results carry observed totals; a part never holds more
		// than the observed remainder, and a quiet part is a single part.
		if len(d.Posts) > submitted {
			return fmt.Errorf("%w: part holds more posts than recruitment minus already_seen", ErrInvalid)
		}
		if submitted == 0 && (st.BatchCount != 1 || len(d.Posts) != 0) {
			return fmt.Errorf("%w: a scan with nothing to submit is one empty part", ErrInvalid)
		}
		if submitted > 0 && st.BatchCount > submitted {
			return fmt.Errorf("%w: more parts than posts to submit", ErrInvalid)
		}
		if len(d.Posts) == 0 && st.BatchCount != 1 {
			return fmt.Errorf("%w: an empty part is the only part", ErrInvalid)
		}
	}
	return nil
}

// museScanPart is one committed part of a scan.
type museScanPart struct {
	BatchID   string   `json:"batch_id"`
	PostIDs   []string `json:"post_ids,omitempty"`
	Submitted int      `json:"submitted"`
	Imported  int      `json:"imported"`
	Duplicate int      `json:"duplicate"`
	Filtered  int      `json:"filtered"`
}

// museScanRecord is the durable state of one logical scan.
type museScanRecord struct {
	Group        string               `json:"group"`
	ScanID       string               `json:"scan_id"`
	WindowFrom   time.Time            `json:"window_from"`
	WindowTo     time.Time            `json:"window_to"`
	Complete     bool                 `json:"complete"`
	Reason       string               `json:"reason,omitempty"`
	Mode         string               `json:"mode"`
	ScanFrom     *time.Time           `json:"scan_from,omitempty"`
	Discovered   int                  `json:"discovered"`
	Recruitment  int                  `json:"recruitment"`
	AlreadySeen  int                  `json:"already_seen"`
	BatchCount   int                  `json:"batch_count"`
	PageRequests *int                 `json:"page_requests,omitempty"`
	Parts        map[int]museScanPart `json:"parts"`
	FirstSeenAt  time.Time            `json:"first_seen_at"`
	LastPartAt   time.Time            `json:"last_part_at"`
	Finalized    bool                 `json:"finalized"` // every part committed; totals counted once, here
	Covered      bool                 `json:"covered"`   // coverage cursor advanced by this scan
}

func (r *museScanRecord) totals() (submitted, imported, duplicate, filtered int) {
	for _, p := range r.Parts {
		submitted += p.Submitted
		imported += p.Imported
		duplicate += p.Duplicate
		filtered += p.Filtered
	}
	return
}

// museGroupSummary is the bounded per-group status the board shows. Funnel
// counts describe the latest scan that reported stats (nil = unavailable,
// e.g. only legacy heartbeats so far).
type museGroupSummary struct {
	Group               string     `json:"group"`
	LastAttemptAt       *time.Time `json:"last_attempt_at,omitempty"` // received time
	LastAttemptEnd      *time.Time `json:"last_attempt_end,omitempty"`
	LastSuccessEnd      *time.Time `json:"last_success_end,omitempty"` // window end of last complete scan
	LastComplete        bool       `json:"last_complete"`
	HasReport           bool       `json:"has_report"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	FailureReason       string     `json:"failure_reason,omitempty"`
	ScanID              string     `json:"scan_id,omitempty"`
	Mode                string     `json:"mode,omitempty"`
	ScanFrom            *time.Time `json:"scan_from,omitempty"`
	Discovered          *int       `json:"discovered,omitempty"`
	Recruitment         *int       `json:"recruitment,omitempty"`
	AlreadySeen         *int       `json:"already_seen,omitempty"`
	Submitted           int        `json:"submitted"`
	Imported            int        `json:"imported"`
	Duplicate           int        `json:"duplicate"`
	Filtered            int        `json:"filtered"`
	PendingScanID       string     `json:"pending_scan_id,omitempty"`
	PendingSince        *time.Time `json:"pending_since,omitempty"`
	PendingReceived     int        `json:"pending_received,omitempty"`
	PendingTotal        int        `json:"pending_total,omitempty"`
	FiltersHash         string     `json:"filters_hash,omitempty"`
	ForceFull           bool       `json:"force_full,omitempty"` // reactivation: next scan is full
}

func museFiltersHash(sets keyword.Sets) string {
	keys := make([]string, 0, len(sets))
	for k := range sets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s\x00%s\x00", k, strings.Join(sets[k], "\x01"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sanitizeReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 120 {
		reason = string([]rune(reason)[:120])
	}
	return reason
}

// mergeMuseScan folds one committed part into the scan record and the group
// summary. It runs inside the delivery transaction (see
// store.FBDelivery.Merge): get reads settings as the transaction sees them,
// and the returned map is written in the same transaction. A conflicting
// part (same scan and index, different batch or posts; a post ID repeated
// across parts; metadata that disagrees with earlier parts) fails the whole
// delivery with ErrMuseConflict and no side effects.
func mergeMuseScan(d MuseDelivery, receipt MuseReceipt, postIDs []string, filtersHash string, now time.Time) func(func(string) (string, bool, error)) (map[string]string, error) {
	return func(get func(string) (string, bool, error)) (map[string]string, error) {
		out := map[string]string{}
		sumKey := museSummaryPrefix + d.Group
		var sum museGroupSummary
		if raw, ok, err := get(sumKey); err != nil {
			return nil, err
		} else if ok {
			_ = json.Unmarshal([]byte(raw), &sum) // a corrupt summary restarts; receipts still govern replay
		}
		sum.Group = d.Group
		sum.HasReport = true
		if sum.LastAttemptAt == nil || now.After(*sum.LastAttemptAt) {
			t := now
			sum.LastAttemptAt = &t
		}
		if !d.WindowTo.IsZero() && (sum.LastAttemptEnd == nil || d.WindowTo.After(*sum.LastAttemptEnd)) {
			t := d.WindowTo
			sum.LastAttemptEnd = &t
		}
		if filtersHash != "" {
			sum.FiltersHash = filtersHash
		}

		if d.Stats == nil {
			// Legacy delivery: attempt and outcome are known, the funnel
			// and coverage are not. Never invent either.
			sum.LastComplete = d.Complete
			sum.ScanID, sum.Mode, sum.ScanFrom = "", "", nil
			sum.Discovered, sum.Recruitment, sum.AlreadySeen = nil, nil, nil
			sum.Submitted = receipt.Validated
			sum.Imported = receipt.Imported
			sum.Duplicate, sum.Filtered = 0, 0
			for _, r := range receipt.Results {
				switch r.Status {
				case "duplicate":
					sum.Duplicate++
				case "filtered":
					sum.Filtered++
				}
			}
			if d.Complete {
				sum.ConsecutiveFailures = 0
				sum.FailureReason = ""
				if !d.WindowTo.IsZero() && (sum.LastSuccessEnd == nil || d.WindowTo.After(*sum.LastSuccessEnd)) {
					t := d.WindowTo
					sum.LastSuccessEnd = &t
				}
			} else {
				sum.ConsecutiveFailures++
				sum.FailureReason = sanitizeReason(d.Reason)
			}
			raw, err := json.Marshal(sum)
			if err != nil {
				return nil, err
			}
			out[sumKey] = string(raw)
			return out, nil
		}

		st := d.Stats
		scanKey := museScanPrefix + d.Group + "." + st.ScanID
		var rec museScanRecord
		if raw, ok, err := get(scanKey); err != nil {
			return nil, err
		} else if ok {
			if err := json.Unmarshal([]byte(raw), &rec); err != nil {
				return nil, errors.New("stored Muse scan state is unreadable")
			}
			if rec.Group != d.Group || !rec.WindowFrom.Equal(d.WindowFrom) || !rec.WindowTo.Equal(d.WindowTo) ||
				rec.Complete != d.Complete || rec.Mode != st.Mode || rec.Discovered != st.Discovered ||
				rec.Recruitment != st.Recruitment || rec.AlreadySeen != st.AlreadySeen || rec.BatchCount != st.BatchCount ||
				rec.Reason != sanitizeReason(d.Reason) || !sameIntPtr(rec.PageRequests, st.PageRequests) ||
				!sameTimePtr(rec.ScanFrom, st.ScanFrom) {
				return nil, fmt.Errorf("%w: scan %s was already reported with different metadata", ErrMuseConflict, st.ScanID)
			}
		} else {
			rec = museScanRecord{
				Group: d.Group, ScanID: st.ScanID, WindowFrom: d.WindowFrom, WindowTo: d.WindowTo,
				Complete: d.Complete, Reason: sanitizeReason(d.Reason), Mode: st.Mode, ScanFrom: st.ScanFrom,
				Discovered: st.Discovered, Recruitment: st.Recruitment, AlreadySeen: st.AlreadySeen,
				BatchCount: st.BatchCount, PageRequests: st.PageRequests, Parts: map[int]museScanPart{}, FirstSeenAt: now,
			}
		}
		part := museScanPart{BatchID: d.BatchID, PostIDs: postIDs, Submitted: len(d.Posts), Imported: receipt.Imported}
		for _, r := range receipt.Results {
			switch r.Status {
			case "duplicate":
				part.Duplicate++
			case "filtered":
				part.Filtered++
			}
		}
		if prev, ok := rec.Parts[st.BatchIndex]; ok {
			// The receipt replay path normally catches an identical retry
			// before this point; reaching here with the same part means a
			// different batch_id claimed it.
			if prev.BatchID != part.BatchID || !equalStrings(prev.PostIDs, part.PostIDs) {
				return nil, fmt.Errorf("%w: part %d of scan %s was already delivered", ErrMuseConflict, st.BatchIndex, st.ScanID)
			}
		} else {
			seen := map[string]bool{}
			for _, p := range rec.Parts {
				for _, id := range p.PostIDs {
					seen[id] = true
				}
			}
			for _, id := range postIDs {
				if seen[id] {
					return nil, fmt.Errorf("%w: post %s appears twice in scan %s", ErrMuseConflict, id, st.ScanID)
				}
				seen[id] = true
			}
			rec.Parts[st.BatchIndex] = part
		}
		if now.After(rec.LastPartAt) {
			rec.LastPartAt = now
		}
		submitted, imported, duplicate, filtered := rec.totals()
		if submitted > st.Recruitment-st.AlreadySeen {
			return nil, fmt.Errorf("%w: parts submit more posts than recruitment minus already_seen", ErrMuseConflict)
		}
		allParts := len(rec.Parts) == rec.BatchCount
		if allParts && d.Complete && submitted != st.Recruitment-st.AlreadySeen {
			return nil, fmt.Errorf("%w: complete scan submitted %d posts, totals say %d", ErrMuseConflict, submitted, st.Recruitment-st.AlreadySeen)
		}

		// The summary describes the newest scan (by window end, then by
		// first part seen); a late part of an older scan updates its own
		// record and coverage but does not rewind the summary.
		newest := sum.ScanID == "" || sum.ScanID == st.ScanID ||
			sum.LastAttemptEnd == nil || !d.WindowTo.Before(*sum.LastAttemptEnd)
		if newest {
			sum.ScanID, sum.Mode, sum.ScanFrom = st.ScanID, st.Mode, st.ScanFrom
			sum.Discovered = intPtr(st.Discovered)
			sum.Recruitment = intPtr(st.Recruitment)
			sum.AlreadySeen = intPtr(st.AlreadySeen)
			sum.Submitted, sum.Imported, sum.Duplicate, sum.Filtered = submitted, imported, duplicate, filtered
			sum.LastComplete = d.Complete && allParts
			if allParts {
				sum.PendingScanID, sum.PendingSince, sum.PendingReceived, sum.PendingTotal = "", nil, 0, 0
			} else {
				sum.PendingScanID = st.ScanID
				since := rec.FirstSeenAt
				sum.PendingSince = &since
				sum.PendingReceived, sum.PendingTotal = len(rec.Parts), rec.BatchCount
			}
		}

		if allParts && !rec.Finalized {
			rec.Finalized = true
			if d.Complete {
				// Coverage advances only now, and only when the scanned
				// range really reaches back to what was covered before:
				// a full scan always does; an incremental scan must start
				// at or before the previous coverage end (the overlap),
				// or at the window start.
				prevCoverage, err := getTimeSetting(get, museCoverageKey+d.Group)
				if err != nil {
					return nil, err
				}
				covered := st.Mode == "full" ||
					(st.ScanFrom != nil && (!st.ScanFrom.After(prevCoverage) || !st.ScanFrom.After(d.WindowFrom)))
				if covered && d.WindowTo.After(prevCoverage) {
					rec.Covered = true
					out[museCoverageKey+d.Group] = d.WindowTo.UTC().Format(time.RFC3339)
				}
				if st.Mode == "full" {
					prevFull, err := getTimeSetting(get, museLastFullKey+d.Group)
					if err != nil {
						return nil, err
					}
					if d.WindowTo.After(prevFull) {
						out[museLastFullKey+d.Group] = d.WindowTo.UTC().Format(time.RFC3339)
					}
				}
				if newest {
					sum.ConsecutiveFailures = 0
					sum.FailureReason = ""
					sum.ForceFull = false
					if sum.LastSuccessEnd == nil || d.WindowTo.After(*sum.LastSuccessEnd) {
						t := d.WindowTo
						sum.LastSuccessEnd = &t
					}
				}
			} else if newest {
				sum.ConsecutiveFailures++
				sum.FailureReason = sanitizeReason(d.Reason)
				sum.ForceFull = true // an incomplete scan is followed by a full one
			}
		}
		rawRec, err := json.Marshal(rec)
		if err != nil {
			return nil, err
		}
		out[scanKey] = string(rawRec)
		rawSum, err := json.Marshal(sum)
		if err != nil {
			return nil, err
		}
		out[sumKey] = string(rawSum)
		return out, nil
	}
}

func sameIntPtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameTimePtr(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func intPtr(n int) *int { return &n }

func getTimeSetting(get func(string) (string, bool, error), key string) (time.Time, error) {
	raw, ok, err := get(key)
	if err != nil || !ok || raw == "" {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339, raw)
}

// museGroupState is the durable per-group scan state the config and the
// board status are derived from.
type museGroupState struct {
	summary  museGroupSummary
	hasSum   bool
	attempt  time.Time // muse.last_scan.<group>
	coverage time.Time
	lastFull time.Time
}

func (s *Service) museState(ctx context.Context, group, original string) (museGroupState, error) {
	var st museGroupState
	if raw, ok, err := s.st.Setting(ctx, museSummaryPrefix+group); err != nil {
		return st, err
	} else if ok {
		if json.Unmarshal([]byte(raw), &st.summary) == nil {
			st.hasSum = true
		}
	}
	var err error
	if st.attempt, err = s.st.LastMuseScan(ctx, group, original); err != nil {
		return st, err
	}
	for _, kv := range []struct {
		key string
		dst *time.Time
	}{{museCoverageKey + group, &st.coverage}, {museLastFullKey + group, &st.lastFull}} {
		raw, ok, err := s.st.Setting(ctx, kv.key)
		if err != nil {
			return st, err
		}
		if ok && raw != "" {
			if *kv.dst, err = time.Parse(time.RFC3339, raw); err != nil {
				return st, err
			}
		}
	}
	return st, nil
}

var ict = time.FixedZone("ICT", 7*3600)

// museScanMode decides full vs incremental for the next scan of a group.
// Incremental is a server-side rollout switch (default off): without it, or
// without a proven coverage cursor, a full scan of the 24-hour window is
// requested. A full reconciliation runs once per Vietnam calendar day, and
// after reactivation, a filter change, an incomplete scan, or a coverage
// gap beyond the lookback. scanFrom is set only for incremental scans.
func museScanMode(now time.Time, incremental bool, st museGroupState, filtersHash string) (mode string, scanFrom time.Time) {
	if !incremental || st.coverage.IsZero() || st.summary.ForceFull {
		return "full", time.Time{}
	}
	windowFrom := now.Add(-24 * time.Hour)
	if st.coverage.Before(windowFrom) {
		return "full", time.Time{} // gap beyond the 24-hour lookback
	}
	if st.lastFull.IsZero() || st.lastFull.In(ict).Format("2006-01-02") != now.In(ict).Format("2006-01-02") {
		return "full", time.Time{} // daily full reconciliation not done yet
	}
	if filtersHash != "" && st.summary.FiltersHash != "" && filtersHash != st.summary.FiltersHash {
		return "full", time.Time{}
	}
	if st.summary.PendingScanID != "" {
		return "full", time.Time{} // finish/recover the pending scan first
	}
	scanFrom = st.coverage.Add(-museOverlap)
	if scanFrom.Before(windowFrom) {
		scanFrom = windowFrom
	}
	return "incremental", scanFrom
}

// museStatusFor derives the board status of one group. enabled means the
// source, interval and terms currently allow scanning.
func museStatusFor(g FBGroup, st museGroupState, now time.Time, minutes int, enabled bool) *store.MuseGroupStatus {
	sum := st.summary
	out := &store.MuseGroupStatus{
		ConsecutiveFailures: sum.ConsecutiveFailures,
		FailureReason:       sum.FailureReason,
		Mode:                sum.Mode,
		Submitted:           sum.Submitted,
		Imported:            sum.Imported,
		Duplicate:           sum.Duplicate,
		Filtered:            sum.Filtered,
		NewJobs:             sum.Imported,
		Discovered:          sum.Discovered,
		Recruitment:         sum.Recruitment,
		AlreadySeen:         sum.AlreadySeen,
		PendingReceived:     sum.PendingReceived,
		PendingTotal:        sum.PendingTotal,
	}
	if sum.LastSuccessEnd != nil {
		out.LastSuccessAt = sum.LastSuccessEnd.In(ict).Format(time.RFC3339)
	}
	if sum.LastAttemptAt != nil {
		out.LastAttemptAt = sum.LastAttemptAt.In(ict).Format(time.RFC3339)
	}
	if sum.ScanFrom != nil {
		out.ScanFrom = sum.ScanFrom.In(ict).Format(time.RFC3339)
	}
	if !st.coverage.IsZero() {
		out.CoverageEnd = st.coverage.In(ict).Format(time.RFC3339)
	}
	var nextDue time.Time
	if minutes > 0 {
		_, nextDue = museDue(now, st.attempt, minutes)
		if st.attempt.IsZero() {
			nextDue = now
		}
		out.NextDueAt = nextDue.In(ict).Format(time.RFC3339)
	}
	overdueAt := nextDue.Add(MuseOverdueGrace)
	switch {
	case g.Paused:
		out.State = "paused"
	case !enabled:
		out.State = "disabled"
	case sum.PendingScanID != "":
		// A scan whose parts have not all arrived: pending for the grace
		// period after its first part, overdue after that.
		if sum.PendingSince != nil && now.After(sum.PendingSince.Add(MuseOverdueGrace)) {
			out.State = "overdue"
		} else {
			out.State = "pending"
		}
	case !sum.HasReport && st.attempt.IsZero():
		out.State = "never_reported"
	case minutes > 0 && !st.attempt.IsZero() && now.After(overdueAt):
		// The shared due time plus grace passed with no new report; a
		// newer report would have moved the attempt cursor and next due.
		out.State = "overdue"
	case !sum.LastComplete:
		out.State = "incomplete"
	case sum.Recruitment != nil && *sum.Recruitment == 0:
		out.State = "completed_no_recruitment"
	case sum.Recruitment != nil && sum.AlreadySeen != nil && *sum.AlreadySeen == *sum.Recruitment && sum.Submitted == 0:
		out.State = "all_seen"
	case sum.Imported > 0:
		out.State = "imported"
	case sum.Submitted > 0 && sum.Filtered == sum.Submitted:
		out.State = "all_filtered"
	case sum.Submitted > 0 && sum.Duplicate == sum.Submitted:
		out.State = "all_duplicate"
	default:
		out.State = "completed"
	}
	return out
}
