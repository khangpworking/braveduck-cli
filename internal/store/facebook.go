package store

import (
	"context"
	"time"
)

// FBGroup is a Facebook group the user follows.
type FBGroup struct {
	Key        string `json:"key"` // the id or name in facebook.com/groups/<key>
	URL        string `json:"url"`
	Name       string `json:"name"` // "" until the scanner has seen it
	Visibility string `json:"visibility" tstype:"'checking' | 'public' | 'private' | 'unavailable'"`
	Note       string `json:"note"` // why it can't be read, if it can't
	AddedAt    string `json:"added_at"`
	CheckedAt  string `json:"checked_at"`
	Paused     bool   `json:"paused"` // the user turned it off: not scanned, its posts not taken
	// Muse is the owner-only scan status, filled by the service when the
	// Muse connector is configured for this board; absent otherwise.
	Muse *MuseGroupStatus `json:"muse,omitempty"`
}

// MuseGroupStatus is what the last Muse scan of a group did, as the board
// shows it. Counts are pointers: nil means unavailable (for example a
// pre-upgrade attempt whose outcome was never recorded, or a legacy
// heartbeat without funnel totals), never zero-by-default. FailureCategory
// is one of a small set of safe codes the board localizes; raw client error
// text is never stored or returned.
type MuseGroupStatus struct {
	State           string         `json:"state" tstype:"'never_reported' | 'history_unknown' | 'disabled' | 'paused' | 'pending' | 'overdue' | 'incomplete' | 'completed_no_recruitment' | 'all_seen' | 'all_filtered' | 'all_duplicate' | 'imported' | 'completed'"`
	LastSuccessAt   string         `json:"last_success_at,omitempty"` // window end of the last complete scan
	LastAttemptAt   string         `json:"last_attempt_at,omitempty"`
	NextDueAt       string         `json:"next_due_at,omitempty"`
	CoverageEnd     string         `json:"coverage_end,omitempty"`
	Mode            string         `json:"mode,omitempty" tstype:"'full' | 'incremental' | ''"`
	ScanFrom        string         `json:"scan_from,omitempty"`
	NewJobs         *int           `json:"new_jobs,omitempty"`
	Discovered      *int           `json:"discovered,omitempty"`
	Recruitment     *int           `json:"recruitment,omitempty"`
	AlreadySeen     *int           `json:"already_seen,omitempty"`
	Submitted       *int           `json:"submitted,omitempty"`
	Imported        *int           `json:"imported,omitempty"`
	Duplicate       *int           `json:"duplicate,omitempty"`
	Filtered        *int           `json:"filtered,omitempty"`
	FilterReasons   map[string]int `json:"filter_reasons,omitempty"`
	FailureCategory string         `json:"failure_category,omitempty" tstype:"'rate_limited' | 'access_lost' | 'paging_incomplete' | 'network_error' | 'coverage_gap' | 'incremental_disabled' | 'filter_changed' | 'unknown' | ''"`
	// FailureReason is a deprecated alias of FailureCategory, kept so older
	// board builds keep compiling against the API; it carries the same safe
	// category code, never raw client text.
	FailureReason       string `json:"failure_reason,omitempty"`
	ConsecutiveFailures int    `json:"consecutive_failures"`
	PendingReceived     int    `json:"pending_received,omitempty"`
	PendingTotal        int    `json:"pending_total,omitempty"`
}

// AddFBGroup follows a group; added is false if it was followed already.
func (s *Store) AddFBGroup(ctx context.Context, key, url string, now time.Time) (added bool, err error) {
	res, err := s.db.ExecContext(ctx,
		"INSERT OR IGNORE INTO fb_groups (group_key, url, added_at) VALUES (?, ?, ?)",
		key, url, now.UTC().Format(time.RFC3339))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// FBGroups lists the followed groups, oldest first.
func (s *Store) FBGroups(ctx context.Context) ([]FBGroup, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT group_key, url, name, visibility, note, added_at, checked_at, paused FROM fb_groups ORDER BY added_at, group_key")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FBGroup{}
	for rows.Next() {
		var g FBGroup
		var paused int
		if err := rows.Scan(&g.Key, &g.URL, &g.Name, &g.Visibility, &g.Note, &g.AddedAt, &g.CheckedAt, &paused); err != nil {
			return nil, err
		}
		g.Paused = paused != 0
		out = append(out, g)
	}
	return out, rows.Err()
}

// FBGroup returns one followed group; ok is false if it isn't followed.
func (s *Store) FBGroup(ctx context.Context, key string) (g FBGroup, ok bool, err error) {
	all, err := s.FBGroups(ctx)
	for _, x := range all {
		if x.Key == key {
			return x, true, err
		}
	}
	return FBGroup{}, false, err
}

// DeleteFBGroup unfollows a group; deleted is false if it wasn't followed.
func (s *Store) DeleteFBGroup(ctx context.Context, key string) (deleted bool, err error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM fb_groups WHERE group_key = ?", key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// SetFBGroupStatus records what the scanner found about a group. An empty
// name keeps the one already known.
func (s *Store) SetFBGroupStatus(ctx context.Context, key, name, visibility, note string, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE fb_groups SET name = CASE WHEN ? = '' THEN name ELSE ? END,
		   visibility = ?, note = ?, checked_at = ? WHERE group_key = ?`,
		name, name, visibility, note, now.UTC().Format(time.RFC3339), key)
	return err
}

// SetFBGroupPaused turns a followed group off or back on; updated is false
// if it isn't followed.
func (s *Store) SetFBGroupPaused(ctx context.Context, key string, paused bool) (updated bool, err error) {
	res, err := s.db.ExecContext(ctx, "UPDATE fb_groups SET paused = ? WHERE group_key = ?", b2i(paused), key)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
