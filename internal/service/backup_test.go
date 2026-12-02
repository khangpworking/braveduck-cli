package service

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/store"
)

func TestDailyBackupsKeepAWeek(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "braveduck.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st)
	s.SetDataDir(dir)
	clock := time.Date(2026, 11, 5, 9, 0, 0, 0, time.Local)
	s.now = func() time.Time { return clock }
	ctx := context.Background()

	s.backupIfDue(ctx)
	s.backupIfDue(ctx) // same day: not again
	if b, _ := s.backups(); len(b) != 1 {
		t.Fatalf("%d backups after two checks on one day, want 1", len(b))
	}
	for day := 1; day <= 9; day++ {
		clock = clock.Add(backupEvery)
		s.backupIfDue(ctx)
	}
	b, _ := s.backups()
	if len(b) != backupKeep || filepath.Base(b[len(b)-1]) != "braveduck-20261114-090000.db" {
		t.Fatalf("backups = %v, want the newest %d", b, backupKeep)
	}
	if fi, err := os.Stat(filepath.Join(dir, "backups")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("backups dir: %v %v, want 0700", fi, err)
	}
}

// Manual backups have their own name: they're never pruned and never push
// the daily copies out. A failed copy leaves no file that looks like one.
func TestManualBackupsAndFailures(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "braveduck.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st)
	s.SetDataDir(dir)
	clock := time.Date(2026, 11, 5, 9, 0, 0, 0, time.Local)
	s.now = func() time.Time { return clock }
	ctx := context.Background()

	s.backupIfDue(ctx)
	for i := 0; i < backupKeep+2; i++ {
		clock = clock.Add(time.Minute)
		if _, err := s.Backup(ctx); err != nil {
			t.Fatal(err)
		}
	}
	daily, _ := s.backups()
	manual, _ := filepath.Glob(filepath.Join(dir, "backups", "braveduck-manual-*.db"))
	if len(daily) != 1 || len(manual) != backupKeep+2 {
		t.Fatalf("daily %v, manual %d: manual backups must not prune or count as daily", daily, len(manual))
	}

	// A copy that can't be written (here its temp name is taken by a
	// directory) fails without leaving a backup behind.
	clock = clock.Add(backupEvery)
	next := filepath.Join(dir, "backups", "braveduck-"+clock.Format("20060102-150405")+".db")
	os.Mkdir(next+".partial", 0o700)
	if err := s.dailyBackup(ctx); err == nil {
		t.Fatal("a failed copy reported success")
	}
	if _, err := os.Stat(next); !os.IsNotExist(err) {
		t.Fatalf("a failed copy left %s", next)
	}
}

// A .partial left by a crash is removed before the next daily copy; a fresh
// one (a copy another process may still be writing) is kept.
func TestStalePartialBackupRemoved(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "braveduck.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st)
	s.SetDataDir(dir)
	clock := time.Date(2026, 11, 5, 9, 0, 0, 0, time.Local)
	s.now = func() time.Time { return clock }
	bdir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(bdir, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(bdir, backupName(backupDailyPrefix, clock.Add(-48*time.Hour))+backupPartialSuffix)
	fresh := filepath.Join(bdir, backupName(backupManualPrefix, clock)+backupPartialSuffix)
	for _, p := range []string{stale, fresh} {
		if err := os.WriteFile(p, []byte("half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := clock.Add(-2 * backupStaleAfter)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(fresh, clock, clock); err != nil {
		t.Fatal(err)
	}
	s.backupIfDue(context.Background())
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale partial still there (%v)", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("fresh partial removed: %v", err)
	}
	if b, _ := s.backups(); len(b) != 1 {
		t.Fatalf("backups = %v, want the day's copy", b)
	}
}

// A daily backup that keeps failing (a full disk, a folder it can't write)
// is not retried every minute: the wait doubles from backupRetryFirst up to
// backupRetryMax, each failure is logged once, and a success starts over.
func TestFailingBackupBacksOff(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	failures := func() int { return strings.Count(logged.String(), "daily backup failed") }

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "braveduck.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st)
	s.SetDataDir(dir)
	clock := time.Date(2026, 11, 5, 9, 0, 0, 0, time.Local)
	s.now = func() time.Time { return clock }
	ctx := context.Background()
	blocker := filepath.Join(dir, "backups") // a file where the folder goes
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	s.backupIfDue(ctx)
	if failures() != 1 {
		t.Fatalf("first failure logged %d times, want 1", failures())
	}
	for range 4 { // the scheduler's next ticks
		clock = clock.Add(time.Minute)
		s.backupIfDue(ctx)
	}
	if failures() != 1 {
		t.Fatalf("a failing backup was retried every tick: %d tries in 5 minutes", failures())
	}
	clock = clock.Add(backupRetryFirst)
	s.backupIfDue(ctx)
	if failures() != 2 {
		t.Fatalf("no retry after the first wait: %d tries", failures())
	}
	clock = clock.Add(backupRetryFirst + time.Minute)
	s.backupIfDue(ctx)
	if failures() != 2 {
		t.Fatal("the wait did not grow after a second failure")
	}

	os.Remove(blocker)
	clock = clock.Add(backupRetryMax)
	s.backupIfDue(ctx)
	if b, _ := s.backups(); len(b) != 1 {
		t.Fatalf("backups after the problem went away = %v", b)
	}
	if s.backupWait != 0 {
		t.Fatal("a success did not reset the wait")
	}
}
