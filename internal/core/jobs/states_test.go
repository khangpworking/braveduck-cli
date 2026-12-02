package jobs

import (
	"os"
	"regexp"
	"strings"
	"testing"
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
