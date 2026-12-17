package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
)

// Structured CV storage (migration 17): one master document, one draft per
// job, and immutable snapshots keyed by the existing CV version numbering.
// Drafts and the master use revision counters: a write must name the
// revision it based its edit on, so a stale tab can never silently
// overwrite a newer save.

// ErrCVConflict means a draft/master write or a version commit was based on
// a revision (or current version) that has since moved.
var ErrCVConflict = errors.New("the CV changed since you loaded it")

// ErrCVDraftMissing means a commit named a job with no saved draft.
var ErrCVDraftMissing = errors.New("no saved CV draft for this job")

// CVDocument is a stored structured document with its revision.
type CVDocument struct {
	Doc         string // JSON
	Revision    int64
	BaseVersion int // drafts only: committed version the draft started from
	UpdatedAt   string
	Exists      bool
}

// MasterCV returns the master document, if one was ever saved.
func (s *Store) MasterCV(ctx context.Context) (CVDocument, error) {
	var d CVDocument
	err := s.db.QueryRowContext(ctx,
		"SELECT doc, revision, updated_at FROM cv_master WHERE id = 1").
		Scan(&d.Doc, &d.Revision, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CVDocument{}, nil
	}
	d.Exists = err == nil
	return d, err
}

// SaveMasterCV writes the master only if expectedRevision still matches
// (0 means "no master yet"). Returns the new revision.
func (s *Store) SaveMasterCV(ctx context.Context, doc string, expectedRevision int64, now time.Time) (int64, error) {
	ts := now.UTC().Format(time.RFC3339)
	if expectedRevision == 0 {
		res, err := s.db.ExecContext(ctx,
			"INSERT INTO cv_master (id, doc, revision, updated_at) VALUES (1, ?, 1, ?) ON CONFLICT(id) DO NOTHING",
			doc, ts)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return 0, ErrCVConflict
		}
		return 1, nil
	}
	res, err := s.db.ExecContext(ctx,
		"UPDATE cv_master SET doc = ?, revision = revision + 1, updated_at = ? WHERE id = 1 AND revision = ?",
		doc, ts, expectedRevision)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrCVConflict
	}
	return expectedRevision + 1, nil
}

// JobCVDraft returns job id's draft, if any.
func (s *Store) JobCVDraft(ctx context.Context, id int64) (CVDocument, error) {
	var d CVDocument
	err := s.db.QueryRowContext(ctx,
		"SELECT doc, revision, base_version, updated_at FROM cv_drafts WHERE job_id = ?", id).
		Scan(&d.Doc, &d.Revision, &d.BaseVersion, &d.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CVDocument{}, nil
	}
	d.Exists = err == nil
	return d, err
}

// SaveJobCVDraft writes the draft only if expectedRevision still matches
// (0 means "no draft yet"). Returns the new revision.
func (s *Store) SaveJobCVDraft(ctx context.Context, id int64, doc string, expectedRevision int64, baseVersion int, now time.Time) (int64, error) {
	ts := now.UTC().Format(time.RFC3339)
	if expectedRevision == 0 {
		res, err := s.db.ExecContext(ctx,
			`INSERT INTO cv_drafts (job_id, doc, revision, base_version, updated_at)
			 VALUES (?, ?, 1, ?, ?) ON CONFLICT(job_id) DO NOTHING`,
			id, doc, baseVersion, ts)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return 0, ErrCVConflict
		}
		return 1, nil
	}
	res, err := s.db.ExecContext(ctx,
		"UPDATE cv_drafts SET doc = ?, revision = revision + 1, base_version = ?, updated_at = ? WHERE job_id = ? AND revision = ?",
		doc, baseVersion, ts, id, expectedRevision)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, ErrCVConflict
	}
	return expectedRevision + 1, nil
}

// CVSnapshot is one immutable structured version.
type CVSnapshot struct {
	JobID     int64  `json:"job_id"`
	Version   int    `json:"version"`
	Doc       string `json:"-"` // JSON; the service decodes it
	Renderer  string `json:"renderer"`
	CreatedAt string `json:"created_at"`
}

// CVSnapshotFor returns the snapshot for (job, version), if that version
// was committed from the builder (legacy Markdown versions have none).
func (s *Store) CVSnapshotFor(ctx context.Context, id int64, version int) (CVSnapshot, bool, error) {
	var sn CVSnapshot
	err := s.db.QueryRowContext(ctx,
		"SELECT job_id, version, doc, renderer, created_at FROM cv_snapshots WHERE job_id = ? AND version = ?",
		id, version).Scan(&sn.JobID, &sn.Version, &sn.Doc, &sn.Renderer, &sn.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return CVSnapshot{}, false, nil
	}
	return sn, err == nil, err
}

// CVSnapshots lists a job's structured snapshots, oldest first.
func (s *Store) CVSnapshots(ctx context.Context, id int64) ([]CVSnapshot, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT job_id, version, doc, renderer, created_at FROM cv_snapshots WHERE job_id = ? ORDER BY version", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CVSnapshot
	for rows.Next() {
		var sn CVSnapshot
		if err := rows.Scan(&sn.JobID, &sn.Version, &sn.Doc, &sn.Renderer, &sn.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	return out, rows.Err()
}

// SaveCVSnapshot commits the job's saved draft as its next CV version,
// sharing SaveCV's lock, cap and version allocation: the snapshot row, the
// current pointer and the compatibility Markdown file (written by prepare)
// publish together or not at all.
//
// The checks and the allocation are one transaction, in this order:
//
//  1. A completed requestID returns its original version (created=false),
//     before any current-draft check — so a retry after a lost response
//     still succeeds even if the draft was edited after the commit.
//  2. The draft row is read inside the transaction and its revision must
//     equal draftRevision, the revision the user reviewed. A tab that
//     autosaved in between makes this ErrCVConflict, and the snapshot is
//     built from the draft read here — never from a copy read earlier.
//  3. The job's current version must equal expectedCurrent (and be under
//     limit), checked before the next version is allocated.
//
// prepare receives that draft's JSON and the allocated version and returns
// the snapshot JSON and the Markdown file's path; an error from prepare
// (e.g. the draft has no visible content) rolls the allocation back, so a
// refused commit consumes no version. prepare must not use the store: the
// transaction holds the only connection.
func (s *Store) SaveCVSnapshot(ctx context.Context, id int64, limit int, now time.Time,
	expectedCurrent int, draftRevision int64, requestID, renderer string,
	prepare func(draftDoc string, version int) (doc, path string, err error)) (job jobs.Job, version int, created bool, err error) {
	tx, err := s.db.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		return jobs.Job{}, 0, false, err
	}
	defer tx.Rollback()

	if requestID != "" {
		var v int
		var jid int64
		err = tx.QueryRowContext(ctx,
			"SELECT job_id, version FROM cv_snapshots WHERE request_id = ?", requestID).Scan(&jid, &v)
		if err == nil {
			if jid != id {
				return jobs.Job{}, 0, false, ErrCVConflict
			}
			j, err := scanJob(tx.QueryRowContext(ctx, "SELECT "+selectCols+" FROM jobs WHERE id = ?", id))
			if err != nil {
				return jobs.Job{}, 0, false, err
			}
			if err := tx.Commit(); err != nil {
				return jobs.Job{}, 0, false, err
			}
			return j, v, false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return jobs.Job{}, 0, false, err
		}
	}

	var draftDoc string
	var revision int64
	err = tx.QueryRowContext(ctx,
		"SELECT doc, revision FROM cv_drafts WHERE job_id = ?", id).Scan(&draftDoc, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return jobs.Job{}, 0, false, ErrCVDraftMissing
	}
	if err != nil {
		return jobs.Job{}, 0, false, err
	}
	if revision != draftRevision {
		return jobs.Job{}, 0, false, ErrCVConflict
	}

	var cur sql.NullInt64
	if err := tx.QueryRowContext(ctx, "SELECT cv_version FROM jobs WHERE id = ?", id).Scan(&cur); err != nil {
		return jobs.Job{}, 0, false, err
	}
	if int(cur.Int64) >= limit {
		return jobs.Job{}, 0, false, ErrCVLimit
	}
	if int(cur.Int64) != expectedCurrent {
		return jobs.Job{}, 0, false, ErrCVConflict
	}

	// Allocate under the write lock, exactly like SaveCV, but only from the
	// current version the caller reviewed.
	err = tx.QueryRowContext(ctx, `UPDATE jobs SET cv_version = COALESCE(cv_version, 0) + 1
		WHERE id = ? AND COALESCE(cv_version, 0) = ? AND COALESCE(cv_version, 0) < ?
		RETURNING cv_version`, id, expectedCurrent, limit).Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return jobs.Job{}, 0, false, ErrCVConflict
	}
	if err != nil {
		return jobs.Job{}, 0, false, err
	}
	doc, path, err := prepare(draftDoc, version)
	if err != nil {
		return jobs.Job{}, 0, false, err
	}
	ts := now.UTC().Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO cv_snapshots (job_id, version, doc, renderer, request_id, created_at) VALUES (?, ?, ?, ?, ?, ?)",
		id, version, doc, renderer, requestID, ts); err != nil {
		return jobs.Job{}, 0, false, err
	}
	if _, err := tx.ExecContext(ctx,
		"UPDATE jobs SET cv_path = ?, cv_status = ?, cv_generated_at = ?, updated_at = ? WHERE id = ?",
		path, jobs.CVReady, ts, ts, id); err != nil {
		return jobs.Job{}, 0, false, err
	}
	j, err := scanJob(tx.QueryRowContext(ctx, "SELECT "+selectCols+" FROM jobs WHERE id = ?", id))
	if err != nil {
		return jobs.Job{}, 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return jobs.Job{}, 0, false, err
	}
	list := []jobs.Job{j}
	if err := s.loadRatings(ctx, list); err != nil {
		return jobs.Job{}, 0, false, err
	}
	return list[0], version, true, nil
}
