package store

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
)

// topcv_status takes only a declared status; an unknown word is refused and
// the stored one stays.
func TestSetTopcvStatusTakesOnlyDeclared(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "board.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	id, err := s.Add(ctx, jobs.Job{Title: "Engineer"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTopcvStatus(ctx, id, jobs.TopcvSeen, "seen", now); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTopcvStatus(ctx, id, "viewed", "x", now); err == nil {
		t.Fatal("an undeclared status was written")
	}
	j, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if j.TopcvStatus != jobs.TopcvSeen {
		t.Fatalf("topcv_status = %q, want %q", j.TopcvStatus, jobs.TopcvSeen)
	}
}
