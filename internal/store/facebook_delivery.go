package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/core/keyword"
)

// ErrDeliveryChanged means a board edit raced the preliminary checks.
var ErrDeliveryChanged = errors.New("Facebook delivery conditions changed")

// FBDelivery describes the inputs used to prepare jobs outside the write lock.
// The receipt is small, namespaced board metadata. It contains no post text.
type FBDelivery struct {
	Group          string
	ScanEnd        time.Time
	VerifyPublicAt time.Time
	Keywords       keyword.Sets
	SourceSetting  string
	SourceValue    string
	Jobs           []jobs.Job
	Limit          int
	Now            time.Time
	ReceiptKey     string
	Receipt        string
	// Merge, when set, runs inside the delivery transaction after the
	// receipt is reserved: get reads settings as the transaction sees
	// them and the returned settings are written in the same transaction.
	// An error rolls the whole delivery back (jobs, receipt and state).
	Merge func(get func(key string) (string, bool, error)) (map[string]string, error)
}

// FreshPublicCheck requires a positive observation within the last day.
// Missing, malformed and future timestamps cannot authorize delivery.
func (g FBGroup) FreshPublicCheck(now time.Time) bool {
	at, err := time.Parse(time.RFC3339, g.CheckedAt)
	return err == nil && !at.After(now) && now.Sub(at) < 24*time.Hour
}

// CommitFBDelivery stores the jobs and receipt together. Reserving the receipt
// first takes SQLite's writer lock, even across different server processes.
// A concurrent retry returns the existing record for the caller to authenticate.
func (s *Store) CommitFBDelivery(ctx context.Context, d FBDelivery, checkDuplicates func([]jobs.Job) bool) (existing string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO NOTHING", d.ReceiptKey, d.Receipt)
	if err != nil {
		return "", err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", err
	}
	if n == 0 {
		err = tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", d.ReceiptKey).Scan(&existing)
		return existing, err
	}
	var enabled bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM fb_groups WHERE group_key=? AND visibility='public' AND paused=0)
    AND COALESCE((SELECT value FROM settings WHERE key=?),'')=?`, d.Group, d.SourceSetting, d.SourceValue).Scan(&enabled)
	if err != nil {
		return "", err
	}
	if !enabled {
		return "", ErrDeliveryChanged
	}
	if !d.VerifyPublicAt.IsZero() {
		var g FBGroup
		if err := tx.QueryRowContext(ctx, "SELECT checked_at FROM fb_groups WHERE group_key=?", d.Group).Scan(&g.CheckedAt); err != nil {
			return "", err
		}
		if !g.FreshPublicCheck(d.VerifyPublicAt) {
			return "", ErrDeliveryChanged
		}
	}
	if !d.ScanEnd.IsZero() {
		var disabled bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM crawl_schedule WHERE source='facebook' AND every_minutes=0)").Scan(&disabled); err != nil {
			return "", err
		}
		if disabled {
			return "", ErrDeliveryChanged
		}
		end := d.ScanEnd
		if end.After(d.Now) {
			end = d.Now
		}
		// Update in the same transaction as the receipt, never on a replay.
		_, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
          ON CONFLICT(key) DO UPDATE SET value=max(value,excluded.value)`,
			"muse.last_scan."+d.Group, end.UTC().Format(time.RFC3339))
		if err != nil {
			return "", err
		}
	}
	if d.Keywords != nil {
		rows, err := tx.QueryContext(ctx, "SELECT list_key,term FROM keyword_terms ORDER BY list_key,term")
		if err != nil {
			return "", err
		}
		defer rows.Close()
		counts := map[string]int{}
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				return "", err
			}
			if counts[k] >= len(d.Keywords[k]) || d.Keywords[k][counts[k]] != v {
				return "", ErrDeliveryChanged
			}
			counts[k]++
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		for k, terms := range d.Keywords {
			if counts[k] != len(terms) {
				return "", ErrDeliveryChanged
			}
		}
	}
	if checkDuplicates != nil {
		rows, err := tx.QueryContext(ctx, `SELECT id,title,company,COALESCE(url,''),COALESCE(jd_full,''),status FROM jobs`)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		var all []jobs.Job
		for rows.Next() {
			var j jobs.Job
			if err := rows.Scan(&j.ID, &j.Title, &j.Company, &j.URL, &j.FullJD, &j.Status); err != nil {
				return "", err
			}
			all = append(all, j)
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		if !checkDuplicates(all) {
			return "", ErrDeliveryChanged
		}
	}
	for _, j := range d.Jobs {
		if _, err := insertJob(ctx, tx, j, d.Now, d.Limit); err != nil {
			return "", err
		}
	}
	if d.Merge != nil {
		get := func(key string) (string, bool, error) {
			var v string
			err := tx.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", key).Scan(&v)
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return "", false, nil
				}
				return "", false, err
			}
			return v, true, nil
		}
		settings, err := d.Merge(get)
		if err != nil {
			return "", err
		}
		keys := make([]string, 0, len(settings))
		for k := range settings {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
          ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, settings[k]); err != nil {
				return "", err
			}
		}
	}
	return "", tx.Commit()
}

// LastMuseScan reads the last accepted window. Only the original group has
// receipts from before the per-group scan cursor existed.
func (s *Store) LastMuseScan(ctx context.Context, group, original string) (time.Time, error) {
	raw, ok, err := s.Setting(ctx, "muse.last_scan."+group)
	if err != nil {
		return time.Time{}, err
	}
	if !ok && group == original {
		err = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(json_extract(value,'$.ReceivedAt')),'')
        FROM settings WHERE key GLOB 'muse.receipt.v1.*' AND json_extract(value,'$.GroupID') IS NULL`).Scan(&raw)
		if err != nil {
			return time.Time{}, err
		}
	}
	if raw == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, raw)
}
