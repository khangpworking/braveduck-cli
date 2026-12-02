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

// cv_status has two values: none until SaveCV, ready after.
func TestCVStatusNoneThenReady(t *testing.T) {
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
	if j, _ := s.Get(ctx, id); j.CVStatus != jobs.CVNone {
		t.Fatalf("new job cv_status = %q", j.CVStatus)
	}
	j, err := s.SaveCV(ctx, id, 30, now, func(int) (string, error) { return filepath.Join(t.TempDir(), "cv.md"), nil })
	if err != nil {
		t.Fatal(err)
	}
	if j.CVStatus != jobs.CVReady {
		t.Fatalf("after SaveCV cv_status = %q", j.CVStatus)
	}
}

// company_geo_status takes only a declared status, and a distance only with
// GeoOK; a refused write leaves the job as it was.
func TestSetJobDistanceTakesOnlyDeclared(t *testing.T) {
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
	if err := s.SetJobDistance(ctx, id, 7, true, jobs.GeoOK); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		km     bool
		status string
	}{{true, "pending"}, {false, jobs.GeoOK}, {true, jobs.GeoNoAddress}, {false, ""}} {
		if err := s.SetJobDistance(ctx, id, 3, bad.km, bad.status); err == nil {
			t.Errorf("SetJobDistance(hasKM %v, %q) was written", bad.km, bad.status)
		}
	}
	if j, _ := s.Get(ctx, id); j.CompanyGeoStatus != jobs.GeoOK || j.CompanyDistanceKM != 7 {
		t.Fatalf("job = %q %v km", j.CompanyGeoStatus, j.CompanyDistanceKM)
	}
}
