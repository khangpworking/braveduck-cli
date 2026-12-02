package jobs

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The board's Status union is typed by hand in tygo.yaml; it must list the
// same lanes, in the same order, as Stages.
func TestTygoStatusMatchesStages(t *testing.T) {
	b, err := os.ReadFile("../../../tygo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`export type Status = (.+)`).FindSubmatch(b)
	if m == nil {
		t.Fatal("no Status union in tygo.yaml")
	}
	var got []string
	for _, p := range strings.Split(string(m[1]), "|") {
		got = append(got, strings.Trim(strings.TrimSpace(p), "'"))
	}
	if strings.Join(got, ",") != strings.Join(Stages, ",") {
		t.Fatalf("tygo.yaml Status = %v, Stages = %v", got, Stages)
	}
}

func TestIsOpen(t *testing.T) {
	for _, st := range Stages {
		want := st == StageSaved || st == StageWaiting
		if IsOpen(st) != want {
			t.Errorf("IsOpen(%q) = %v", st, !want)
		}
	}
}

// "Follow-up due" has one rule (R-PIP07): a week after applying, or a week
// after the last follow-up when one was recorded.
func TestFollowUpDue(t *testing.T) {
	now := time.Date(2026, 11, 20, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		j    Job
		days int
		due  bool
	}{
		{Job{Status: StageApplied, ExpiresAt: "applied:2026-11-15"}, 5, false},
		{Job{Status: StageApplied, ExpiresAt: "applied:2026-11-13"}, 7, true},
		{Job{Status: StageApplied, ExpiresAt: "applied:2026-10-01", FollowupSentAt: "2026-11-18T09:00:00Z"}, 2, false},
		{Job{Status: StageApplied, ExpiresAt: "applied:2026-10-01", FollowupSentAt: "2026-11-10T09:00:00Z"}, 10, true},
		{Job{Status: StageSaved, ExpiresAt: "applied:2026-10-01"}, 0, false},
	}
	for _, c := range cases {
		d, _, ok := FollowUpQuietDays(c.j, now)
		if (ok && d != c.days) || FollowUpDue(c.j, now) != c.due {
			t.Errorf("%+v: days %d (ok %v), due %v; want %d, %v", c.j, d, ok, FollowUpDue(c.j, now), c.days, c.due)
		}
	}
}
