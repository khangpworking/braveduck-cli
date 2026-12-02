package service

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Backups: the board is the user's only copy of their job hunt, so while it
// runs braveduck copies the database once a day into <data dir>/backups and
// keeps the last backupKeep copies. `braveduck backup` makes one on demand.
// To restore, stop the board and copy a backup over braveduck.db.

const (
	backupKeep  = 7
	backupEvery = 24 * time.Hour

	// A failed daily backup is tried again after backupRetryFirst, the wait
	// doubling after each further failure up to backupRetryMax.
	backupRetryFirst = 5 * time.Minute
	backupRetryMax   = 6 * time.Hour
)

// A backup's state is its file name in the backups folder:
//
//	braveduck-<stamp>.db.partial  being written (or left by a crash)
//	braveduck-<stamp>.db          a daily copy, pruned to backupKeep
//	braveduck-manual-<stamp>.db   an on-demand copy, never pruned
//
// A copy is written as .partial and renamed into place only when complete
// (backupTo). A .partial older than backupStaleAfter was left by a crash
// and is removed before the next daily copy.
const (
	backupDailyPrefix   = "braveduck-"
	backupManualPrefix  = "braveduck-manual-"
	backupExt           = ".db"
	backupPartialSuffix = ".partial"
	backupStamp         = "20060102-150405"
	backupStaleAfter    = time.Hour
)

func backupName(prefix string, t time.Time) string {
	return prefix + t.Format(backupStamp) + backupExt
}

// Backup makes an on-demand copy in the backups folder (braveduck-manual-…,
// never pruned, so it can't push the daily copies out); it returns the path.
func (s *Service) Backup(ctx context.Context) (string, error) {
	dir, err := s.backupDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, backupName(backupManualPrefix, s.now()))
	return path, s.backupTo(ctx, dir, path)
}

// dailyBackup makes the scheduler's copy and keeps the newest backupKeep.
func (s *Service) dailyBackup(ctx context.Context) error {
	dir, err := s.backupDir()
	if err != nil {
		return err
	}
	s.removeStalePartials(dir)
	if err := s.backupTo(ctx, dir, filepath.Join(dir, backupName(backupDailyPrefix, s.now()))); err != nil {
		return err
	}
	old, _ := s.backups()
	for len(old) > backupKeep {
		_ = os.Remove(old[0])
		old = old[1:]
	}
	return nil
}

// backupTo writes the copy under a temporary name and renames it into place,
// so a failed copy (a full disk) never looks like a backup.
func (s *Service) backupTo(ctx context.Context, dir, path string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path + backupPartialSuffix
	if err := s.st.Backup(ctx, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// removeStalePartials deletes .partial copies older than backupStaleAfter:
// a crash mid-copy leaves one that nothing else ever removes. A younger one
// may be a copy still being written (`braveduck backup` in another process).
func (s *Service) removeStalePartials(dir string) {
	names, _ := filepath.Glob(filepath.Join(dir, backupDailyPrefix+"*"+backupExt+backupPartialSuffix))
	for _, n := range names {
		if fi, err := os.Stat(n); err == nil && s.now().Sub(fi.ModTime()) > backupStaleAfter {
			_ = os.Remove(n)
		}
	}
}

// BackupTo copies the database to path (which must not exist yet).
func (s *Service) BackupTo(ctx context.Context, path string) error {
	return s.st.Backup(ctx, path)
}

// backups lists the daily backup files, oldest first (their names sort by
// time; manual and partial copies aren't included).
func (s *Service) backups() ([]string, error) {
	dir, err := s.backupDir()
	if err != nil {
		return nil, err
	}
	names, err := filepath.Glob(filepath.Join(dir, backupDailyPrefix+"[0-9]*"+backupExt))
	sort.Strings(names)
	return names, err
}

func (s *Service) backupDir() (string, error) {
	if s.profilePath == "" {
		return "", errors.New("no data dir configured")
	}
	return filepath.Join(filepath.Dir(s.profilePath), "backups"), nil
}

// backupIfDue makes the daily backup once backupEvery has passed since the
// newest one (on disk, so a restarted board doesn't back up again at once).
// A failure is logged and backs off (backupRetryFirst … backupRetryMax).
// Only the scheduler calls it.
func (s *Service) backupIfDue(ctx context.Context) {
	names, err := s.backups()
	if err != nil {
		return
	}
	if n := len(names); n > 0 {
		stamp := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(names[n-1]), backupDailyPrefix), backupExt)
		if t, err := time.ParseInLocation(backupStamp, stamp, s.now().Location()); err == nil && s.now().Sub(t) < backupEvery {
			return
		}
	}
	if s.now().Before(s.backupNext) {
		return // backing off after a failure
	}
	if err := s.dailyBackup(ctx); err != nil {
		s.backupWait = min(max(2*s.backupWait, backupRetryFirst), backupRetryMax)
		s.backupNext = s.now().Add(s.backupWait)
		log.Printf("daily backup failed (next try in %s): %v", s.backupWait, err)
		return
	}
	s.backupWait, s.backupNext = 0, time.Time{}
}
