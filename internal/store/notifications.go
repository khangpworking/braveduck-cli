package store

import (
	"context"
	"time"
)

// ClosingReminderMark records that a closing-soon alert was dispatched for JobID.
type ClosingReminderMark struct {
	JobID     int64
	ExpiresAt string
	SentAt    string // UTC RFC3339; defaults to time.Now().UTC().Format(time.RFC3339) if empty
}

// SentClosingReminderIDs returns the set of job IDs already recorded in
// sent_closing_reminders.
func (s *Store) SentClosingReminderIDs(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT job_id FROM sent_closing_reminders")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// MarkClosingRemindersSent idempotently records sent closing reminders in a
// single transaction, preserving existing rows on conflict.
func (s *Store) MarkClosingRemindersSent(ctx context.Context, items []ClosingReminderMark) error {
	if len(items) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	const q = `INSERT INTO sent_closing_reminders (job_id, expires_at, sent_at)
		VALUES (?, ?, ?)
		ON CONFLICT(job_id) DO NOTHING`
	for _, item := range items {
		sentAt := item.SentAt
		if sentAt == "" {
			sentAt = time.Now().UTC().Format(time.RFC3339)
		}
		if _, err := tx.ExecContext(ctx, q, item.JobID, item.ExpiresAt, sentAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CountJobsSavedBetween returns the number of jobs whose saved_at UTC RFC3339
// timestamp falls in the half-open interval [from, to).
func (s *Store) CountJobsSavedBetween(ctx context.Context, from, to time.Time) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM jobs WHERE saved_at >= ? AND saved_at < ?",
		from.UTC().Format(time.RFC3339),
		to.UTC().Format(time.RFC3339),
	).Scan(&count)
	return count, err
}
