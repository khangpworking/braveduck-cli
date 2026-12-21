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
//
// Health ordering is one rule for both formats: a delivery is the current
// outcome only if its (effective end, scan_id, batch_id) tuple is at least
// the stored outcome's, where a legacy delivery has an empty scan_id and a
// reported scan an empty batch_id. The effective end is the window end
// clamped to the server time the delivery (or the scan's first part) first
// arrived, so a window accepted within the MuseClockSkew tolerance never
// orders, covers or succeeds in the future, and at an equal effective end
// a skewed outcome loses to a real one. Equal effective ends otherwise
// resolve deterministically (a reported scan beats a legacy one, then the
// larger ID wins) regardless of arrival order. Older deliveries still commit
// their receipt and eligible posts, and a completing older scan may still
// advance the monotonic coverage cursor, but they never rewind the newer
// outcome, streak, pending fields or filter metadata. The one conservative
// exception: a late part that proves filters drifted during its scan sets
// the full-reconciliation requirement; it can never clear it.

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
	// scan_from is the actual lower bound of the scanned interval
	// [scan_from, window_to). It must lie inside the envelope: an
	// incremental bound before the window start would claim coverage the
	// envelope cannot carry posts for, and a full scan reads from the
	// window start exactly.
	if st.Mode == "incremental" && st.ScanFrom == nil {
		return fmt.Errorf("%w: an incremental scan must record scan_from", ErrInvalid)
	}
	if st.ScanFrom != nil {
		if st.ScanFrom.Before(d.WindowFrom) || !st.ScanFrom.Before(d.WindowTo) {
			return fmt.Errorf("%w: scan_from outside the window", ErrInvalid)
		}
		if st.Mode == "full" && !st.ScanFrom.Equal(d.WindowFrom) {
			return fmt.Errorf("%w: a full scan must read from the window start", ErrInvalid)
		}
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

// Reasons were absent on older receipts. Never infer them from today's filters.
func (r MuseReceipt) filterReasons() map[string]int {
	var counts map[string]int
	for _, result := range r.Results {
		if result.Status == "filtered" && result.FilterReason != "" {
			if counts == nil {
				counts = make(map[string]int)
			}
			counts[result.FilterReason]++
		}
	}
	return counts
}

// museScanPart is one committed part of a scan.
type museScanPart struct {
	BatchID       string         `json:"batch_id"`
	PostIDs       []string       `json:"post_ids,omitempty"`
	Submitted     int            `json:"submitted"`
	Imported      int            `json:"imported"`
	Duplicate     int            `json:"duplicate"`
	Filtered      int            `json:"filtered"`
	FilterReasons map[string]int `json:"filter_reasons,omitempty"`
}

// museScanRecord is the durable state of one logical scan.
type museScanRecord struct {
	Group      string    `json:"group"`
	ScanID     string    `json:"scan_id"`
	WindowFrom time.Time `json:"window_from"`
	WindowTo   time.Time `json:"window_to"`
	Complete   bool      `json:"complete"`
	// FailureCategory is the classified form of the client's reason; the
	// raw reason text is never persisted. Reason is read-only legacy state
	// from before categories existed and is cleared on the next write.
	FailureCategory string `json:"failure_category,omitempty"`
	Reason          string `json:"reason,omitempty"`
	// FiltersHash is the filter generation in force when the first part
	// arrived; FilterDrift records that a later part arrived under
	// different filters, so posts filtered early in the scan may have
	// become eligible mid-scan.
	FiltersHash string `json:"filters_hash,omitempty"`
	FilterDrift bool   `json:"filter_drift,omitempty"`
	// InvalidCategory is set at scan start when an incremental scan does
	// not satisfy the server-side conditions (switch off, coverage gap,
	// shortened overlap, daily reconciliation outstanding, filter drift).
	// Its posts still commit, but it earns no coverage or success credit
	// and a full scan is required next.
	InvalidCategory string               `json:"invalid_category,omitempty"`
	Mode            string               `json:"mode"`
	ScanFrom        *time.Time           `json:"scan_from,omitempty"`
	Discovered      int                  `json:"discovered"`
	Recruitment     int                  `json:"recruitment"`
	AlreadySeen     int                  `json:"already_seen"`
	BatchCount      int                  `json:"batch_count"`
	PageRequests    *int                 `json:"page_requests,omitempty"`
	Parts           map[int]museScanPart `json:"parts"`
	FirstSeenAt     time.Time            `json:"first_seen_at"`
	LastPartAt      time.Time            `json:"last_part_at"`
	Finalized       bool                 `json:"finalized"` // every part committed; totals counted once, here
	Covered         bool                 `json:"covered"`   // coverage cursor advanced by this scan
}

func (r *museScanRecord) totals() (submitted, imported, duplicate, filtered int, reasons map[string]int) {
	for _, p := range r.Parts {
		submitted += p.Submitted
		imported += p.Imported
		duplicate += p.Duplicate
		filtered += p.Filtered
		for code, count := range p.FilterReasons {
			if reasons == nil {
				reasons = make(map[string]int)
			}
			reasons[code] += count
		}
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
	FailureCategory     string     `json:"failure_category,omitempty"`
	FailureReason       string     `json:"failure_reason,omitempty"` // legacy raw text; classified and cleared on read, never emitted
	// Outcome* is the ordering key of the delivery the summary describes.
	OutcomeEnd     *time.Time `json:"outcome_end,omitempty"`
	OutcomeScanID  string     `json:"outcome_scan_id,omitempty"`
	OutcomeBatchID string     `json:"outcome_batch_id,omitempty"`
	// OutcomeSkewed marks an outcome whose window ended after it first
	// arrived (accepted within MuseClockSkew); it loses equal-end ties.
	OutcomeSkewed   bool           `json:"outcome_skewed,omitempty"`
	ScanID          string         `json:"scan_id,omitempty"`
	Mode            string         `json:"mode,omitempty"`
	ScanFrom        *time.Time     `json:"scan_from,omitempty"`
	Discovered      *int           `json:"discovered,omitempty"`
	Recruitment     *int           `json:"recruitment,omitempty"`
	AlreadySeen     *int           `json:"already_seen,omitempty"`
	Submitted       int            `json:"submitted"`
	Imported        int            `json:"imported"`
	Duplicate       int            `json:"duplicate"`
	Filtered        int            `json:"filtered"`
	FilterReasons   map[string]int `json:"filter_reasons,omitempty"`
	PendingScanID   string         `json:"pending_scan_id,omitempty"`
	PendingSince    *time.Time     `json:"pending_since,omitempty"`
	PendingReceived int            `json:"pending_received,omitempty"`
	PendingTotal    int            `json:"pending_total,omitempty"`
	// FiltersHash is the filter generation of the last stable full
	// reconciliation; only such a scan may update it.
	FiltersHash string `json:"filters_hash,omitempty"`
	ForceFull   bool   `json:"force_full,omitempty"` // reactivation/incomplete/invalid: next scan is full
	// FilterDrift requires a full scan under stable filters before
	// incremental scanning may resume.
	FilterDrift bool `json:"filter_drift,omitempty"`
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

// Safe failure categories. The client's free-text reason is classified into
// one of these at the boundary and then dropped: raw error text (which may
// carry credentials or post content) is never persisted in telemetry or
// receipts, returned by the API, or logged. The request digest still covers
// the original payload, so retry identity is unchanged.
const (
	failRateLimited         = "rate_limited"
	failAccessLost          = "access_lost"
	failPagingIncomplete    = "paging_incomplete"
	failNetwork             = "network_error"
	failCoverageGap         = "coverage_gap"
	failIncrementalDisabled = "incremental_disabled"
	failFilterChanged       = "filter_changed"
	failUnknown             = "unknown"
)

var museFailureCategories = map[string]bool{
	failRateLimited: true, failAccessLost: true, failPagingIncomplete: true,
	failNetwork: true, failCoverageGap: true, failIncrementalDisabled: true,
	failFilterChanged: true, failUnknown: true,
}

func classifyFailure(reason string) string {
	r := strings.ToLower(strings.TrimSpace(reason))
	if museFailureCategories[r] {
		return r
	}
	switch {
	case r == "":
		return failUnknown
	case strings.Contains(r, "rate") || strings.Contains(r, "429") ||
		strings.Contains(r, "too many") || strings.Contains(r, "throttl"):
		return failRateLimited
	case strings.Contains(r, "login") || strings.Contains(r, "log in") ||
		strings.Contains(r, "checkpoint") || strings.Contains(r, "access") ||
		strings.Contains(r, "permission") || strings.Contains(r, "private") ||
		strings.Contains(r, "unavailable") || strings.Contains(r, "blocked") ||
		strings.Contains(r, "suspended") || strings.Contains(r, "captcha"):
		return failAccessLost
	case strings.Contains(r, "paging") || strings.Contains(r, "pagination") ||
		strings.Contains(r, "boundary") || strings.Contains(r, "scroll") ||
		strings.Contains(r, "page"):
		return failPagingIncomplete
	case strings.Contains(r, "timeout") || strings.Contains(r, "timed out") ||
		strings.Contains(r, "network") || strings.Contains(r, "connection") ||
		strings.Contains(r, "dns") || strings.Contains(r, "offline"):
		return failNetwork
	default:
		return failUnknown
	}
}

// failureCategoryOf is the category stored for a delivery: complete scans
// carry none, whatever reason text accompanied them.
func failureCategoryOf(d MuseDelivery) string {
	if d.Complete {
		return ""
	}
	return classifyFailure(d.Reason)
}

// normalizeSummary classifies any legacy raw failure text in a stored
// summary and drops it, so it can never reach the API.
func normalizeSummary(sum *museGroupSummary) {
	if sum.FailureCategory == "" && sum.FailureReason != "" {
		sum.FailureCategory = classifyFailure(sum.FailureReason)
	} else if sum.FailureCategory != "" && !museFailureCategories[sum.FailureCategory] {
		sum.FailureCategory = classifyFailure(sum.FailureCategory)
	}
	sum.FailureReason = ""
	if sum.OutcomeEnd == nil && sum.HasReport && sum.LastAttemptEnd != nil {
		// Summary written before outcome keys existed.
		sum.OutcomeEnd = sum.LastAttemptEnd
		sum.OutcomeScanID = sum.ScanID
	}
}

// outcomeKey orders deliveries for health purposes; see the file header.
type outcomeKey struct {
	end    time.Time
	skewed bool
	scan   string
	batch  string
}

func (k outcomeKey) before(o outcomeKey) bool {
	if !k.end.Equal(o.end) {
		return k.end.Before(o.end)
	}
	if k.skewed != o.skewed {
		return k.skewed // a skewed outcome never outranks a real one
	}
	if k.scan != o.scan {
		return k.scan < o.scan
	}
	return k.batch < o.batch
}

// effectiveScanEnd is the latest instant a scan may order, cover or
// succeed at: its window end, but never after the server time it first
// arrived. A normal or delayed scan keeps its window end; one accepted
// within the clock-skew tolerance is credited only up to its arrival, so
// the next real outcome (or the next incremental scan's overlap) still
// sees everything after that instant.
func effectiveScanEnd(windowTo, firstArrived time.Time) time.Time {
	if windowTo.IsZero() || windowTo.After(firstArrived) {
		return firstArrived
	}
	return windowTo
}

func deliveryOutcomeKey(d MuseDelivery, arrived time.Time) outcomeKey {
	k := outcomeKey{end: effectiveScanEnd(d.WindowTo, arrived),
		skewed: !d.WindowTo.IsZero() && d.WindowTo.After(arrived)}
	if d.Stats != nil {
		k.scan = d.Stats.ScanID
	} else {
		k.batch = d.BatchID
	}
	return k
}

// incrementalInvalidCategory judges a newly starting incremental scan
// against the server-side conditions at its first part. It returns "" when
// the scan may earn coverage, or the failure category to record when it may
// not: the rollout switch gates new incremental starts here, not only in
// config hints, and the actual lower bound must reach the previous coverage
// end minus the full overlap (clamped to the window start). A scan that
// fails this check still commits its posts and receipt; it is recorded
// incomplete with a full scan required, and it neither advances coverage or
// success nor resets the failure streak. Parts of an already-started scan
// are never re-judged, so a multipart delivery started while the switch was
// on can finish during a rollback; identical committed retries replay their
// receipt before any of this runs.
func incrementalInvalidCategory(get func(string) (string, bool, error), d MuseDelivery, sum museGroupSummary, filtersHash string, incremental bool, now time.Time) (string, error) {
	if !incremental {
		return failIncrementalDisabled, nil
	}
	if sum.FilterDrift || sum.FiltersHash == "" || filtersHash != sum.FiltersHash {
		return failFilterChanged, nil
	}
	coverage, err := getTimeSetting(get, museCoverageKey+d.Group)
	if err != nil {
		return "", err
	}
	lastFull, err := getTimeSetting(get, museLastFullKey+d.Group)
	if err != nil {
		return "", err
	}
	required := coverage.Add(-museOverlap)
	if required.Before(d.WindowFrom) {
		required = d.WindowFrom
	}
	switch {
	case sum.ForceFull:
		return failCoverageGap, nil // a full recovery scan is outstanding
	case sum.PendingScanID != "":
		return failCoverageGap, nil // another scan is still arriving
	case coverage.IsZero() || coverage.Before(d.WindowFrom):
		return failCoverageGap, nil // unproven coverage, or a gap beyond the lookback
	case lastFull.IsZero() || lastFull.In(ict).Format("2006-01-02") != effectiveScanEnd(d.WindowTo, now).In(ict).Format("2006-01-02"):
		return failCoverageGap, nil // today's full reconciliation has not run
	case d.Stats.ScanFrom == nil || d.Stats.ScanFrom.After(required):
		return failCoverageGap, nil // gap or shortened overlap
	}
	return "", nil
}

// mergeMuseScan folds one committed part into the scan record and the group
// summary. It runs inside the delivery transaction (see
// store.FBDelivery.Merge): get reads settings as the transaction sees them,
// and the returned map is written in the same transaction. A conflicting
// part (same scan and index, different batch or posts; a post ID repeated
// across parts; metadata that disagrees with earlier parts) fails the whole
// delivery with ErrMuseConflict and no side effects.
func mergeMuseScan(d MuseDelivery, receipt MuseReceipt, postIDs []string, filtersHash string, incremental bool, now time.Time) func(func(string) (string, bool, error)) (map[string]string, error) {
	return func(get func(string) (string, bool, error)) (map[string]string, error) {
		out := map[string]string{}
		sumKey := museSummaryPrefix + d.Group
		var sum museGroupSummary
		if raw, ok, err := get(sumKey); err != nil {
			return nil, err
		} else if ok {
			_ = json.Unmarshal([]byte(raw), &sum) // a corrupt summary restarts; receipts still govern replay
		}
		normalizeSummary(&sum)
		sum.Group = d.Group
		// One ordering rule for both formats (see the file header): only a
		// current delivery may replace the summary outcome. For a reported
		// scan this key is provisional until the scan record below gives
		// the first part's arrival; it is then recomputed and the header
		// reapplied, so a late part cannot gain precedence from the
		// passage of time.
		prevOutcomeEnd, prevOutcomeScan := sum.OutcomeEnd, sum.OutcomeScanID
		prevOutcomeBatch, prevOutcomeSkewed := sum.OutcomeBatchID, sum.OutcomeSkewed
		prevAttemptEnd := sum.LastAttemptEnd
		key := deliveryOutcomeKey(d, now)
		current := prevOutcomeEnd == nil ||
			!key.before(outcomeKey{end: *prevOutcomeEnd, skewed: prevOutcomeSkewed, scan: prevOutcomeScan, batch: prevOutcomeBatch})
		sum.HasReport = true
		if sum.LastAttemptAt == nil || now.After(*sum.LastAttemptAt) {
			t := now
			sum.LastAttemptAt = &t
		}
		if !d.WindowTo.IsZero() && (sum.LastAttemptEnd == nil || key.end.After(*sum.LastAttemptEnd)) {
			t := key.end
			sum.LastAttemptEnd = &t
		}
		if current {
			end := key.end
			sum.OutcomeEnd, sum.OutcomeScanID, sum.OutcomeBatchID, sum.OutcomeSkewed = &end, key.scan, key.batch, key.skewed
		}

		if d.Stats == nil {
			// Legacy delivery: attempt and outcome are known, the funnel
			// and coverage are not. Never invent either, and never let it
			// satisfy a full-reconciliation requirement.
			if current {
				sum.LastComplete = d.Complete
				sum.ScanID, sum.Mode, sum.ScanFrom = "", "", nil
				sum.Discovered, sum.Recruitment, sum.AlreadySeen = nil, nil, nil
				sum.Submitted = receipt.Validated
				sum.Imported = receipt.Imported
				sum.Duplicate, sum.Filtered = 0, 0
				sum.FilterReasons = receipt.filterReasons()
				for _, r := range receipt.Results {
					switch r.Status {
					case "duplicate":
						sum.Duplicate++
					case "filtered":
						sum.Filtered++
					}
				}
				// A newer legacy report supersedes any pending multipart
				// scan in the summary; its remaining parts may still
				// commit, but as an older scan they cannot mask this.
				sum.PendingScanID, sum.PendingSince, sum.PendingReceived, sum.PendingTotal = "", nil, 0, 0
				if d.Complete {
					sum.ConsecutiveFailures = 0
					sum.FailureCategory = ""
					if !d.WindowTo.IsZero() && (sum.LastSuccessEnd == nil || key.end.After(*sum.LastSuccessEnd)) {
						t := key.end
						sum.LastSuccessEnd = &t
					}
				} else {
					sum.ConsecutiveFailures++
					sum.FailureCategory = failureCategoryOf(d)
					sum.ForceFull = true
				}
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
			if rec.FailureCategory == "" && rec.Reason != "" {
				rec.FailureCategory = classifyFailure(rec.Reason)
			}
			rec.Reason = ""
			if rec.Group != d.Group || !rec.WindowFrom.Equal(d.WindowFrom) || !rec.WindowTo.Equal(d.WindowTo) ||
				rec.Complete != d.Complete || rec.Mode != st.Mode || rec.Discovered != st.Discovered ||
				rec.Recruitment != st.Recruitment || rec.AlreadySeen != st.AlreadySeen || rec.BatchCount != st.BatchCount ||
				rec.FailureCategory != failureCategoryOf(d) || !sameIntPtr(rec.PageRequests, st.PageRequests) ||
				!sameTimePtr(rec.ScanFrom, st.ScanFrom) {
				return nil, fmt.Errorf("%w: scan %s was already reported with different metadata", ErrMuseConflict, st.ScanID)
			}
			if rec.FiltersHash != "" && filtersHash != "" && filtersHash != rec.FiltersHash {
				// Filters changed between parts: posts filtered under the
				// earlier generation may now be eligible, and an
				// incremental scan would never revisit them.
				rec.FilterDrift = true
			}
		} else {
			rec = museScanRecord{
				Group: d.Group, ScanID: st.ScanID, WindowFrom: d.WindowFrom, WindowTo: d.WindowTo,
				Complete: d.Complete, FailureCategory: failureCategoryOf(d), Mode: st.Mode, ScanFrom: st.ScanFrom,
				Discovered: st.Discovered, Recruitment: st.Recruitment, AlreadySeen: st.AlreadySeen,
				BatchCount: st.BatchCount, PageRequests: st.PageRequests, Parts: map[int]museScanPart{}, FirstSeenAt: now,
				FiltersHash: filtersHash,
			}
			if st.Mode == "incremental" {
				invalid, err := incrementalInvalidCategory(get, d, sum, filtersHash, incremental, now)
				if err != nil {
					return nil, err
				}
				rec.InvalidCategory = invalid
			}
		}
		// The scan's effective end is fixed by its first part's arrival,
		// not by this part's: recompute the outcome key and reapply the
		// summary header from the stored outcome.
		key = deliveryOutcomeKey(d, rec.FirstSeenAt)
		current = prevOutcomeEnd == nil ||
			!key.before(outcomeKey{end: *prevOutcomeEnd, skewed: prevOutcomeSkewed, scan: prevOutcomeScan, batch: prevOutcomeBatch})
		sum.OutcomeEnd, sum.OutcomeScanID = prevOutcomeEnd, prevOutcomeScan
		sum.OutcomeBatchID, sum.OutcomeSkewed = prevOutcomeBatch, prevOutcomeSkewed
		sum.LastAttemptEnd = prevAttemptEnd
		if !d.WindowTo.IsZero() && (sum.LastAttemptEnd == nil || key.end.After(*sum.LastAttemptEnd)) {
			t := key.end
			sum.LastAttemptEnd = &t
		}
		if current {
			end := key.end
			sum.OutcomeEnd, sum.OutcomeScanID, sum.OutcomeBatchID, sum.OutcomeSkewed = &end, key.scan, key.batch, key.skewed
		}
		part := museScanPart{FilterReasons: receipt.filterReasons(), BatchID: d.BatchID, PostIDs: postIDs, Submitted: len(d.Posts), Imported: receipt.Imported}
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
		submitted, imported, duplicate, filtered, reasons := rec.totals()
		if submitted > st.Recruitment-st.AlreadySeen {
			return nil, fmt.Errorf("%w: parts submit more posts than recruitment minus already_seen", ErrMuseConflict)
		}
		allParts := len(rec.Parts) == rec.BatchCount
		if allParts && d.Complete && submitted != st.Recruitment-st.AlreadySeen {
			return nil, fmt.Errorf("%w: complete scan submitted %d posts, totals say %d", ErrMuseConflict, submitted, st.Recruitment-st.AlreadySeen)
		}
		// A scan earns coverage and success credit only when it is
		// complete, its range was valid at scan start, and filters were
		// stable throughout.
		earned := d.Complete && rec.InvalidCategory == "" && !rec.FilterDrift

		if current {
			sum.ScanID, sum.Mode = st.ScanID, st.Mode
			sum.ScanFrom = st.ScanFrom
			if sum.ScanFrom != nil && sum.ScanFrom.After(key.end) {
				from := key.end // never display a future scan range
				sum.ScanFrom = &from
			}
			sum.Discovered = intPtr(st.Discovered)
			sum.Recruitment = intPtr(st.Recruitment)
			sum.AlreadySeen = intPtr(st.AlreadySeen)
			sum.Submitted, sum.Imported, sum.Duplicate, sum.Filtered = submitted, imported, duplicate, filtered
			sum.FilterReasons = reasons
			sum.LastComplete = earned && allParts
			if allParts {
				sum.PendingScanID, sum.PendingSince, sum.PendingReceived, sum.PendingTotal = "", nil, 0, 0
			} else {
				sum.PendingScanID = st.ScanID
				since := rec.FirstSeenAt
				sum.PendingSince = &since
				sum.PendingReceived, sum.PendingTotal = len(rec.Parts), rec.BatchCount
			}
		}
		if rec.FilterDrift {
			// Conservative in both directions of arrival order: drift
			// proven by any part requires a stable full reconciliation,
			// and no late part can clear that requirement.
			sum.FilterDrift = true
			sum.ForceFull = true
		}

		if allParts && !rec.Finalized {
			rec.Finalized = true
			if earned {
				// Coverage advances only now. The range was validated at
				// scan start; the cursor itself is monotonic, so a late
				// older scan can fill it but never rewind it.
				prevCoverage, err := getTimeSetting(get, museCoverageKey+d.Group)
				if err != nil {
					return nil, err
				}
				if key.end.After(prevCoverage) {
					rec.Covered = true
					out[museCoverageKey+d.Group] = key.end.UTC().Format(time.RFC3339)
				}
				if st.Mode == "full" {
					prevFull, err := getTimeSetting(get, museLastFullKey+d.Group)
					if err != nil {
						return nil, err
					}
					if key.end.After(prevFull) {
						out[museLastFullKey+d.Group] = key.end.UTC().Format(time.RFC3339)
					}
				}
			}
			if current {
				switch {
				case earned:
					sum.ConsecutiveFailures = 0
					sum.FailureCategory = ""
					if sum.LastSuccessEnd == nil || key.end.After(*sum.LastSuccessEnd) {
						t := key.end
						sum.LastSuccessEnd = &t
					}
					if st.Mode == "full" {
						// Only a stable full reconciliation clears the
						// recovery requirements and stamps the filter
						// generation it ran under.
						sum.ForceFull = false
						sum.FilterDrift = false
						sum.FiltersHash = rec.FiltersHash
					}
				case d.Complete:
					// Complete paging, but the range or filter generation
					// does not prove coverage: record incomplete, keep
					// the failure state, require a full scan.
					category := rec.InvalidCategory
					if category == "" {
						category = failFilterChanged
					}
					sum.FailureCategory = category
					sum.ForceFull = true
					if category != failFilterChanged {
						sum.ConsecutiveFailures++
					}
				default:
					sum.ConsecutiveFailures++
					sum.FailureCategory = failureCategoryOf(d)
					sum.ForceFull = true // an incomplete scan is followed by a full one
				}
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
			normalizeSummary(&st.summary)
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
	if !incremental || st.coverage.IsZero() || st.summary.ForceFull || st.summary.FilterDrift {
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
		FailureCategory:     sum.FailureCategory,
		FailureReason:       sum.FailureCategory, // deprecated alias, same safe code
		Mode:                sum.Mode,
		Discovered:          sum.Discovered,
		Recruitment:         sum.Recruitment,
		AlreadySeen:         sum.AlreadySeen,
		PendingReceived:     sum.PendingReceived,
		PendingTotal:        sum.PendingTotal,
	}
	if sum.HasReport {
		// Counts describe a real reported scan; without one they stay nil
		// (unavailable) rather than showing invented zeros.
		out.NewJobs = intPtr(sum.Imported)
		out.Submitted = intPtr(sum.Submitted)
		out.Imported = intPtr(sum.Imported)
		out.Duplicate = intPtr(sum.Duplicate)
		out.Filtered = intPtr(sum.Filtered)
		out.FilterReasons = sum.FilterReasons
	}
	if sum.LastSuccessEnd != nil {
		out.LastSuccessAt = sum.LastSuccessEnd.In(ict).Format(time.RFC3339)
	}
	if sum.LastAttemptAt != nil {
		out.LastAttemptAt = sum.LastAttemptAt.In(ict).Format(time.RFC3339)
	} else if !st.attempt.IsZero() {
		// Pre-upgrade attempt: its window end is known, its outcome is not.
		out.LastAttemptAt = st.attempt.In(ict).Format(time.RFC3339)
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
	case !sum.HasReport:
		// An attempt cursor from before scan reporting existed: due time
		// is preserved, but success, failure and counts are unknown, not
		// a verified failure.
		out.State = "history_unknown"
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
