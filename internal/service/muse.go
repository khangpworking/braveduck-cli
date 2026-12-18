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

var (
	ErrMuseConflict = errors.New("batch_id already used with different content")
	ErrMuseBlocked  = errors.New("Facebook delivery unavailable: check followed public group, pause state, source and search terms")
)

type MusePostResult struct {
	Permalink string `json:"permalink"`
	Status    string `json:"status"`
	MarkSeen  bool   `json:"mark_seen"`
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
	Reason     string
	Receipt    MuseReceipt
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

// DeliverMuse accepts an already validated envelope. The digest covers the
// entire request, including its scan window and publication timestamps.
func (s *Service) DeliverMuse(ctx context.Context, group string, windowEnd time.Time, id string, digest [sha256.Size]byte, complete bool, reason string, posts []GroupPost) (MuseReceipt, error) {
	var zero MuseReceipt
	if len(id) < 8 || len(id) > 96 || len(posts) > 10 {
		return zero, ErrInvalid
	}
	s.museMu.Lock()
	defer s.museMu.Unlock()
	key := "muse.receipt.v1." + id
	if raw, ok, err := s.st.Setting(ctx, key); err != nil {
		return zero, err
	} else if ok {
		return replayMuse(raw, digest)
	}

	if !s.museConfigured() && group != MuseGroup {
		return zero, ErrMuseBlocked
	}
	g, ok, err := s.st.FBGroup(ctx, group)
	if err != nil {
		return zero, err
	}
	if !ok || g.Visibility != FBPublic || g.Paused {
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
		d.ScanEnd = windowEnd
	}
	receipt := MuseReceipt{BatchID: id, Complete: complete, Validated: len(posts), MarkSeen: len(posts) > 0, Committed: true}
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
			if !ok || !strings.HasPrefix(url, "https://www.facebook.com/groups/"+group+"/posts/") || len(p.Text) > maxPostChars || strings.TrimSpace(p.Text) == "" {
				return zero, ErrInvalid
			}
			item := MusePostResult{Permalink: url}
			j, keep := facebookJob(g, d.Keywords, terms, p)
			switch {
			case !keep:
				item.Status = "filtered"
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
	d.Now = s.now().UTC()
	raw, err := json.Marshal(museRecord{GroupID: group, Digest: digest, ReceivedAt: d.Now, Reason: reason, Receipt: receipt})
	if err != nil {
		return zero, err
	}
	d.Receipt = string(raw)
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
