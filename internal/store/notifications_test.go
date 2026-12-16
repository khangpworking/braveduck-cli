package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
)

func TestMigration16FreshAndUpgradeFromV15(t *testing.T) {
	ctx := context.Background()

	// Fresh DB reaches the current schema and exposes sent_closing_reminders.
	freshPath := filepath.Join(t.TempDir(), "fresh.db")
	fresh, err := Open(freshPath)
	if err != nil {
		t.Fatalf("Open fresh: %v", err)
	}
	v, err := fresh.SchemaVersion(ctx)
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if v != len(migrations) {
		t.Fatalf("version = %d (len=%d), want %d", v, len(migrations), len(migrations))
	}
	ids, err := fresh.SentClosingReminderIDs(ctx)
	if err != nil || ids == nil || len(ids) != 0 {
		t.Fatalf("SentClosingReminderIDs fresh = %v, %v", ids, err)
	}
	fresh.Close()

	// Upgrade from v15 preserves existing jobs and applies migration 16 once.
	v15Path := filepath.Join(t.TempDir(), "v15.db")
	raw, err := sql.Open("sqlite", v15Path)
	if err != nil {
		t.Fatalf("sql.Open v15: %v", err)
	}
	for i, m := range migrations[:15] {
		if _, err := raw.Exec(m); err != nil {
			raw.Close()
			t.Fatalf("exec migration %d: %v", i+1, err)
		}
	}
	res, err := raw.Exec(`INSERT INTO jobs (title, company, status, saved_at, created_at, updated_at, deadline_before_applied)
		VALUES ('Go Engineer', 'Acme', 'saved', '2026-11-05T08:00:00Z', '2026-11-05T08:00:00Z', '2026-11-05T08:00:00Z', 'expire:2026-11-10')`)
	if err != nil {
		raw.Close()
		t.Fatalf("seed v15 job: %v", err)
	}
	jobID, err := res.LastInsertId()
	if err != nil {
		raw.Close()
		t.Fatalf("LastInsertId: %v", err)
	}
	if _, err := raw.Exec("PRAGMA user_version = 15"); err != nil {
		raw.Close()
		t.Fatalf("set user_version: %v", err)
	}
	if err := raw.Close(); err != nil {
		t.Fatalf("close v15: %v", err)
	}

	s, err := Open(v15Path)
	if err != nil {
		t.Fatalf("Open upgraded v15: %v", err)
	}
	if v, err := s.SchemaVersion(ctx); err != nil || v != len(migrations) {
		s.Close()
		t.Fatalf("upgraded version = %d, %v; want %d", v, err, len(migrations))
	}
	gotJob, err := s.Get(ctx, jobID)
	if err != nil || gotJob.Title != "Go Engineer" || gotJob.DeadlineBeforeApplied != "expire:2026-11-10" {
		s.Close()
		t.Fatalf("existing job after upgrade = %+v, %v", gotJob, err)
	}
	if err := s.MarkClosingRemindersSent(ctx, []ClosingReminderMark{
		{JobID: jobID, ExpiresAt: "expire:2026-11-10", SentAt: "2026-11-05T09:00:00Z"},
	}); err != nil {
		s.Close()
		t.Fatalf("MarkClosingRemindersSent: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Reopening preserves recorded reminders.
	reopened, err := Open(v15Path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	ids, err = reopened.SentClosingReminderIDs(ctx)
	if err != nil || !ids[jobID] || len(ids) != 1 {
		t.Fatalf("SentClosingReminderIDs after reopen = %v, %v", ids, err)
	}
}

func TestClosingRemindersIdempotentAndEmpty(t *testing.T) {
	s := open(t)
	ctx := context.Background()

	if err := s.MarkClosingRemindersSent(ctx, nil); err != nil {
		t.Fatalf("nil slice: %v", err)
	}
	if err := s.MarkClosingRemindersSent(ctx, []ClosingReminderMark{}); err != nil {
		t.Fatalf("empty slice: %v", err)
	}

	id1, err := s.Add(ctx, jobs.Job{Title: "Job 1", URL: "https://example.com/1"}, now)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := s.Add(ctx, jobs.Job{Title: "Job 2", URL: "https://example.com/2"}, now)
	if err != nil {
		t.Fatal(err)
	}
	id3, err := s.Add(ctx, jobs.Job{Title: "Job 3", URL: "https://example.com/3"}, now)
	if err != nil {
		t.Fatal(err)
	}

	if err := s.MarkClosingRemindersSent(ctx, []ClosingReminderMark{
		{JobID: id1, ExpiresAt: "expire:2026-11-10", SentAt: "2026-11-05T09:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}

	// Conflict on id1 keeps original row; empty SentAt on id2 is backfilled with UTC RFC3339.
	if err := s.MarkClosingRemindersSent(ctx, []ClosingReminderMark{
		{JobID: id1, ExpiresAt: "expire:2026-11-12", SentAt: "2026-11-06T09:00:00Z"},
		{JobID: id2, ExpiresAt: "expire:2026-11-11"},
	}); err != nil {
		t.Fatalf("second MarkClosingRemindersSent: %v", err)
	}

	ids, err := s.SentClosingReminderIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !ids[id1] || !ids[id2] || len(ids) != 2 {
		t.Fatalf("SentClosingReminderIDs = %v, want {%d, %d}", ids, id1, id2)
	}

	var exp1, sent1 string
	if err := s.db.QueryRowContext(ctx, "SELECT expires_at, sent_at FROM sent_closing_reminders WHERE job_id = ?", id1).Scan(&exp1, &sent1); err != nil {
		t.Fatal(err)
	}
	if exp1 != "expire:2026-11-10" || sent1 != "2026-11-05T09:00:00Z" {
		t.Fatalf("conflict overwrote row: expires_at=%q sent_at=%q", exp1, sent1)
	}

	var sent2 string
	if err := s.db.QueryRowContext(ctx, "SELECT sent_at FROM sent_closing_reminders WHERE job_id = ?", id2).Scan(&sent2); err != nil {
		t.Fatal(err)
	}
	if _, err := time.Parse(time.RFC3339, sent2); err != nil {
		t.Fatalf("default sent_at = %q, invalid RFC3339: %v", sent2, err)
	}

	// Nonexistent job_id triggers FK error and rolls back the entire batch.
	err = s.MarkClosingRemindersSent(ctx, []ClosingReminderMark{
		{JobID: id3, ExpiresAt: "expire:2026-11-12", SentAt: "2026-11-05T10:00:00Z"},
		{JobID: 999999, ExpiresAt: "expire:2026-11-12", SentAt: "2026-11-05T10:00:00Z"},
	})
	if err == nil {
		t.Fatal("expected FK error for nonexistent job_id, got nil")
	}
	idsAfter, err := s.SentClosingReminderIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if idsAfter[id3] || len(idsAfter) != 2 {
		t.Fatalf("batch did not roll back cleanly: %v", idsAfter)
	}
}

func TestClosingRemindersCascadeOnJobDelete(t *testing.T) {
	s := open(t)
	ctx := context.Background()

	id1, err := s.Add(ctx, jobs.Job{Title: "Job 1", URL: "https://example.com/1"}, now)
	if err != nil {
		t.Fatal(err)
	}
	id2, err := s.Add(ctx, jobs.Job{Title: "Job 2", URL: "https://example.com/2"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MarkClosingRemindersSent(ctx, []ClosingReminderMark{
		{JobID: id1, ExpiresAt: "expire:2026-11-10", SentAt: "2026-11-05T09:00:00Z"},
		{JobID: id2, ExpiresAt: "expire:2026-11-11", SentAt: "2026-11-05T09:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}

	if err := s.Delete(ctx, id1); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	ids, err := s.SentClosingReminderIDs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ids[id1] || !ids[id2] || len(ids) != 1 {
		t.Fatalf("after Delete(%d): ids = %v, want only %d", id1, ids, id2)
	}
}

func TestCountJobsSavedBetweenBoundaries(t *testing.T) {
	s := open(t)
	ctx := context.Background()

	ict := time.FixedZone("ICT", 7*3600)
	from := time.Date(2026, 11, 5, 0, 0, 0, 0, ict) // 2026-11-04T17:00:00Z
	to := from.AddDate(0, 0, 1)                     // 2026-11-05T17:00:00Z

	cases := []struct {
		url    string
		status string
		at     time.Time
	}{
		{"https://example.com/before", jobs.StageSaved, from.Add(-time.Second)},
		{"https://example.com/start", jobs.StageSaved, from},
		{"https://example.com/mid", jobs.StageApplied, from.Add(12 * time.Hour)},
		{"https://example.com/end-1s", jobs.StageClosed, to.Add(-time.Second)},
		{"https://example.com/end", jobs.StageSaved, to},
	}
	for _, tc := range cases {
		if _, err := s.Add(ctx, jobs.Job{Title: "Job", URL: tc.url, Status: tc.status}, tc.at); err != nil {
			t.Fatalf("Add %s: %v", tc.url, err)
		}
	}

	got, err := s.CountJobsSavedBetween(ctx, from, to)
	if err != nil {
		t.Fatalf("CountJobsSavedBetween: %v", err)
	}
	if got != 3 {
		t.Fatalf("CountJobsSavedBetween = %d, want 3", got)
	}

	zero, err := s.CountJobsSavedBetween(ctx, from, from)
	if err != nil {
		t.Fatalf("CountJobsSavedBetween(from, from): %v", err)
	}
	if zero != 0 {
		t.Fatalf("CountJobsSavedBetween(from, from) = %d, want 0", zero)
	}
}
