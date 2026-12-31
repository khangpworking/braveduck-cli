package store

import (
	"context"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
)

// A sending row remains a durable stop if the process dies during delivery.
type GmailSend struct {
	PreviewKey, ContentHash, Status, MessageID, SentAt string
	JobID                                              int64
}

func (s *Store) GetGmailSend(ctx context.Context, key string) (GmailSend, error) {
	var g GmailSend
	err := s.db.QueryRowContext(ctx, "SELECT preview_key, job_id, content_hash, status, message_id, sent_at FROM gmail_sends WHERE preview_key=?", key).Scan(&g.PreviewKey, &g.JobID, &g.ContentHash, &g.Status, &g.MessageID, &g.SentAt)
	return g, err
}

func (s *Store) GmailBlocked(ctx context.Context, id int64, hash string) (bool, error) {
	var blocked bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM gmail_sends WHERE job_id=? AND (status='sending' OR (status='sent' AND content_hash=?)))", id, hash).Scan(&blocked)
	return blocked, err
}

// The conditional insert is the commit point for the user's decision. The
// two unique indexes cover other tabs, including independently issued keys.
func (s *Store) ReserveGmailSend(ctx context.Context, key, hash string, j jobs.Job, token []byte) (bool, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO gmail_sends(preview_key,job_id,content_hash,status)
 SELECT ?,id,?,'sending' FROM jobs WHERE id=? AND draft_email=? AND draft_status=?
 AND status=? AND coalesce(cv_version,0)=? AND coalesce(contact_email,'')=?
 AND EXISTS(SELECT 1 FROM gmail_connection WHERE id=1 AND token_enc=?)
 ON CONFLICT DO NOTHING`, key, hash, j.ID, j.DraftEmail, j.DraftStatus, j.Status, j.CVVersion, j.ContactEmail, token)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Store the receipt even if another tab replaced the draft during delivery.
// Never apply a receipt to a new draft or overwrite a more recent lane move.
func (s *Store) CompleteGmailSend(ctx context.Context, key, messageID string, now time.Time, j jobs.Job, p JobPatch) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	at := now.UTC().Format(time.RFC3339)
	res, err := tx.ExecContext(ctx, "UPDATE gmail_sends SET status='sent', message_id=?, sent_at=? WHERE preview_key=? AND job_id=? AND status='sending'", messageID, at, key, j.ID)
	if err != nil {
		return false, err
	}
	if err = affectedOne(res); err != nil {
		return false, err
	}
	res, err = tx.ExecContext(ctx, `UPDATE jobs SET draft_status='sent',draft_status_at=?,status=?,apply_state=?,apply_detail='email',
 apply_updated_at=?,updated_at=?,expires_at=coalesce(?,expires_at),deadline_before_applied=coalesce(?,deadline_before_applied),
 followup_sent_at=coalesce(?,followup_sent_at)
 WHERE id=? AND draft_email=? AND draft_status=? AND status=? AND coalesce(expires_at,'')=?`,
		at, p.Status, jobs.ApplySent, at, at, p.ExpiresAt, p.DeadlineBeforeApplied, p.FollowupSentAt, j.ID, j.DraftEmail, j.DraftStatus, j.Status, j.ExpiresAt)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, tx.Commit()
}

func (s *Store) RejectGmailSend(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE gmail_sends SET status='rejected' WHERE preview_key=? AND status='sending'", key)
	return err
}
