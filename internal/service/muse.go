package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/core/scrape"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

const MuseGroup = "1092167969340374"

// MuseClockSkew is how far ahead of the server clock a new live
// submission's window may end before it is rejected as future-dated. It
// matches the two-minute allowance in the shared scan schedule and only
// absorbs a slightly fast client clock: within the tolerance the scan is
// ordered and credited as ending no later than the server time it first
// arrived (see mergeMuseScan), so allowed skew can never outrank a later
// real outcome or claim future coverage. There is no matching maximum
// age: a delayed report or retry is accepted however old its window is,
// and an identical retry of a committed batch replays its original
// receipt before this check runs, whatever either clock now says.
const MuseClockSkew = 2 * time.Minute

var (
	ErrMuseFutureWindow = fmt.Errorf("%w: scan window is more than %s in the future; check the client clock and resend with a corrected window", ErrInvalid, MuseClockSkew)
	ErrMuseConflict     = errors.New("batch_id already used with different content")
	ErrMuseBlocked      = errors.New("Facebook delivery unavailable: check followed public group, pause state, source and search terms")
)

type MusePostResult struct {
	Permalink    string `json:"permalink"`
	Status       string `json:"status"`
	MarkSeen     bool   `json:"mark_seen"`
	FilterReason string `json:"filter_reason,omitempty"`
}

type MuseReceipt struct {
	BatchID   string           `json:"batch_id"`
	DryRun    bool             `json:"dry_run"`
	Complete  bool             `json:"complete"`
	Validated int              `json:"validated"`
	Imported  int              `json:"imported"`
	MarkSeen  bool             `json:"mark_seen"`
	Results   []MusePostResult `json:"results,omitempty"`
	Committed bool             `json:"committed,omitempty"`
}

type museRecord struct {
	GroupID    string
	Digest     [sha256.Size]byte
	ReceivedAt time.Time
	// FailureCategory is the classified form of the client's reason; raw
	// reason text is never persisted. Records written before categories
	// existed carry a Reason field instead, which replay ignores. The
	// digest still covers the original payload, reason included.
	FailureCategory string `json:"FailureCategory,omitempty"`
	Receipt         MuseReceipt
	// Scan metadata for split-batch deliveries; absent on legacy receipts,
	// which still replay exactly as before.
	ScanID     string         `json:"ScanID,omitempty"`
	BatchIndex int            `json:"BatchIndex,omitempty"`
	BatchCount int            `json:"BatchCount,omitempty"`
	WindowFrom time.Time      `json:"WindowFrom,omitzero"`
	WindowTo   time.Time      `json:"WindowTo,omitzero"`
	Stats      *MuseScanStats `json:"Stats,omitempty"`
}

func replayMuse(raw string, digest [sha256.Size]byte) (MuseReceipt, error) {
	var record museRecord
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		return MuseReceipt{}, err
	}
	if record.Digest != digest {
		return MuseReceipt{}, ErrMuseConflict
	}
	if !record.Receipt.Committed {
		return MuseReceipt{}, errors.New("invalid Muse receipt")
	}
	return record.Receipt, nil
}

// DeliverMuse accepts a legacy envelope without scan_stats. It is kept for
// old clients; DeliverMuseScan is the full entry point.
func (s *Service) DeliverMuse(ctx context.Context, group string, windowEnd time.Time, id string, digest [sha256.Size]byte, complete bool, reason string, posts []GroupPost) (MuseReceipt, error) {
	return s.DeliverMuseScan(ctx, MuseDelivery{
		Group: group, WindowTo: windowEnd, BatchID: id, Digest: digest,
		Complete: complete, Reason: reason, Posts: posts,
	})
}

// DeliverMuseScan accepts an already validated envelope. The digest covers
// the entire request, including its scan window, publication timestamps and
// scan_stats when present, so an old payload still hashes to its original
// digest and replays its original receipt. Eligibility (followed public
// group, pause state, source, interval, search terms) is re-enforced here
// and again inside the delivery transaction, whatever the client filtered.
func (s *Service) DeliverMuseScan(ctx context.Context, in MuseDelivery) (MuseReceipt, error) {
	group, windowEnd, id, digest := in.Group, in.WindowTo, in.BatchID, in.Digest
	complete, posts := in.Complete, in.Posts
	var zero MuseReceipt
	if len(id) < 8 || len(id) > 96 || len(posts) > 10 {
		return zero, ErrInvalid
	}
	if err := ValidateMuseScanStats(in); err != nil {
		return zero, err
	}
	s.museMu.Lock()
	defer s.museMu.Unlock()
	key := "muse.receipt.v1." + id
	if raw, ok, err := s.st.Setting(ctx, key); err != nil {
		return zero, err
	} else if ok {
		return replayMuse(raw, digest)
	}
	// New live submissions are judged against the trusted server clock
	// after the committed-receipt lookup above (so identical retries
	// always replay) and before eligibility, lead checks or any write:
	// a materially future window is rejected atomically, leaving no
	// receipt, jobs, cursors, summary or part state behind.
	receivedAt := s.now().UTC()
	if windowEnd.After(receivedAt.Add(MuseClockSkew)) ||
		in.WindowFrom.After(receivedAt.Add(MuseClockSkew)) {
		return zero, ErrMuseFutureWindow
	}

	if !s.museConfigured() && group != MuseGroup {
		return zero, ErrMuseBlocked
	}
	g, ok, err := s.st.FBGroup(ctx, group)
	if err != nil {
		return zero, err
	}
	if !ok || !s.musePublic(g, receivedAt) || g.Paused {
		return zero, ErrMuseBlocked
	}
	off, on, err := s.museSource(ctx)
	if err != nil {
		return zero, err
	}
	if !on {
		return zero, ErrMuseBlocked
	}
	d := store.FBDelivery{Group: group, SourceSetting: sourcesOffKey, SourceValue: off, Limit: s.maxJobs, ReceiptKey: key}
	if s.museConfigured() {
		minutes, err := s.museMinutes(ctx)
		if err != nil {
			return zero, err
		}
		if minutes == 0 {
			return zero, ErrMuseBlocked
		}
		// The attempt cursor records the effective end, never a future
		// window end accepted within the skew tolerance. For a later
		// part of a reported scan that is the first part's arrival.
		d.ScanEnd = effectiveScanEnd(windowEnd, receivedAt)
		if in.Stats != nil {
			if raw, ok, err := s.st.Setting(ctx, museScanPrefix+group+"."+in.Stats.ScanID); err == nil && ok {
				var rec struct {
					FirstSeenAt time.Time `json:"first_seen_at"`
				}
				if json.Unmarshal([]byte(raw), &rec) == nil && !rec.FirstSeenAt.IsZero() {
					d.ScanEnd = effectiveScanEnd(windowEnd, rec.FirstSeenAt)
				}
			}
		}
	}
	receipt := MuseReceipt{BatchID: id, Complete: complete, Validated: len(posts), MarkSeen: len(posts) > 0, Committed: true}
	var postIDs []string
	var check func([]jobs.Job) bool
	var terms []string
	if len(posts) > 0 || s.museConfigured() {
		d.Keywords, err = s.st.AllKeywords(ctx)
		if err != nil {
			return zero, err
		}
		terms = facebookTerms(d.Keywords)
		if len(terms) == 0 {
			return zero, ErrMuseBlocked
		}
	}
	if len(posts) > 0 {
		board, err := s.loadDupIndex(ctx)
		if err != nil {
			return zero, err
		}
		var duplicates []jobs.Job
		for _, p := range posts {
			_, url, ok := scrape.SupportedLink(p.URL)
			if !ok || !strings.HasPrefix(url, "https://www.facebook.com/groups/"+group+"/posts/") || len(p.Text) > maxPostChars {
				return zero, ErrInvalid
			}
			// Oversized or orphaned transcription rejects the whole
			// batch before any write (atomic); an empty caption is
			// valid only with images and transcribed text.
			images, err := ValidatePostingImages(p.Images)
			if err != nil {
				return zero, ErrInvalid
			}
			imageText, err := ValidateImageText(p.ImageText, images)
			if err != nil || (strings.TrimSpace(p.Text) == "" && imageText == "") {
				return zero, ErrInvalid
			}
			postIDs = append(postIDs, url[strings.LastIndexByte(strings.TrimSuffix(url, "/"), '/')+1:])
			item := MusePostResult{Permalink: url}
			j, reason := facebookJob(g, d.Keywords, terms, p)
			switch {
			case reason != "":
				item.Status = "filtered"
				item.FilterReason = reason
				receipt.MarkSeen = false
			case len(board.find(j)) > 0:
				item.Status = "duplicate"
				item.MarkSeen = true
				duplicates = append(duplicates, j)
			default:
				j.FullJD = p.Text
				j = s.prepareJob(ctx, j, true)
				d.Jobs = append(d.Jobs, j)
				board.add(j)
				item.Status = "imported"
				item.MarkSeen = true
				receipt.Imported++
			}
			receipt.Results = append(receipt.Results, item)
		}
		// A scanner or user can change the board during lead checks. Compare
		// against the writer's snapshot before finalizing any decision.
		check = func(all []jobs.Job) bool {
			index := &dupIndex{keys: map[string][]jobs.Job{}}
			for _, j := range all {
				index.add(j)
			}
			for _, j := range d.Jobs {
				if len(index.find(j)) != 0 {
					return false
				}
				index.add(j)
			}
			for _, j := range duplicates {
				if len(index.find(j)) == 0 {
					return false
				}
			}
			return true
		}
	}
	if s.MuseOnly() {
		// Check again after any slow lead checks, inside the write transaction.
		d.VerifyPublicAt = s.now()
	}
	d.Now = receivedAt
	record := museRecord{GroupID: group, Digest: digest, ReceivedAt: d.Now, FailureCategory: failureCategoryOf(in), Receipt: receipt,
		WindowFrom: in.WindowFrom, WindowTo: in.WindowTo, Stats: in.Stats}
	if in.Stats != nil {
		record.ScanID, record.BatchIndex, record.BatchCount = in.Stats.ScanID, in.Stats.BatchIndex, in.Stats.BatchCount
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return zero, err
	}
	d.Receipt = string(raw)
	if s.museConfigured() {
		// Scan state, summary and coverage move in the same transaction as
		// the jobs and this part's receipt; a conflicting part rolls all
		// of it back. The attempt cursor (ScanEnd) is set by the store for
		// every configured delivery, complete or not.
		d.Merge = mergeMuseScan(in, receipt, postIDs, museFiltersHash(d.Keywords), s.hosted.MuseIncremental, d.Now)
	}
	existing, err := s.st.CommitFBDelivery(ctx, d, check)
	if err != nil {
		return zero, err
	}
	if existing != "" {
		return replayMuse(existing, digest)
	}
	if receipt.Imported > 0 {
		s.logEvent(ctx, "added", fmt.Sprintf("Muse: %d new Facebook job post(s)", receipt.Imported))
	}
	return receipt, nil
}
