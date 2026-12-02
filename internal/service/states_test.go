package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/core/platform"
	"github.com/khangpworking/braveduck-cli/internal/core/topcv"
)

// Marking the email draft sent is applying: it starts the reply clock like
// every other move to Applied (R-PIP03, R-DOC05).
func TestMarkDraftSentStartsReplyClock(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	if _, err := s.SubmitDraft(ctx, id, Draft{To: "hr@duck.vn", Subject: "Application", Body: "Hello, I'd like to apply for this role."}); err != nil {
		t.Fatal(err)
	}
	j, err := s.MarkDraftSent(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	want := jobs.AppliedPrefix + s.now().Format("2006-01-02")
	if j.Status != jobs.StageApplied || j.ExpiresAt != want {
		t.Fatalf("after draft sent: status %q, expires_at %q (want %q)", j.Status, j.ExpiresAt, want)
	}
	if j.Clock == nil || j.Clock.Kind != "applied" {
		t.Fatalf("no reply clock after the draft was sent: %+v", j.Clock)
	}
}

// A TopCV application with no date that isn't on the board yet is added in
// Applied with today's applied date, like the existing-job branch.
func TestSyncNewApplicationWithoutDateGetsClock(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	orig := fetchApplications
	t.Cleanup(func() { fetchApplications = orig })
	fetchApplications = func(context.Context, *Service) ([]topcv.Application, error) {
		return []topcv.Application{{JobID: "2176177", Title: "Content Writer", Company: "Duck",
			URL: "https://www.topcv.vn/viec-lam/content-writer/2176177.html"}}, nil
	}
	if res, err := s.SyncTopCV(ctx); err != nil || res.Added != 1 {
		t.Fatalf("sync = %+v, %v", res, err)
	}
	list, _ := s.ListJobs(ctx, ListFilter{Status: "applied"})
	if len(list) != 1 || list[0].ExpiresAt != jobs.AppliedPrefix+s.now().Format("2006-01-02") {
		t.Fatalf("added application = %+v", list)
	}
}

// After TopCV lists the application, the apply is finished: the job no longer
// shows "Applying in the window…".
func TestAssistApplyTopCVSuccessEndsFilling(t *testing.T) {
	s, id := applySvc(t)
	ctx := context.Background()
	openApplyWindow = func(context.Context, *Service, platform.Platform, string) error { return nil }
	fetchApplications = func(context.Context, *Service) ([]topcv.Application, error) {
		return []topcv.Application{{JobID: "2200001", Title: "Data Analyst"}}, nil
	}
	if res, err := s.AssistApply(ctx, id); err != nil || !res.Submitted {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	j, _ := s.GetJob(ctx, id)
	if j.ApplyState != jobs.ApplySent || j.Status != jobs.StageApplied {
		t.Fatalf("after TopCV listed it: apply_state %q, status %q", j.ApplyState, j.Status)
	}
}

// When TopCV can't be checked after the window closes, the job must not stay
// "filling" (a disabled button with no way out).
func TestAssistApplyTopCVCheckErrorEndsFilling(t *testing.T) {
	s, id := applySvc(t)
	ctx := context.Background()
	openApplyWindow = func(context.Context, *Service, platform.Platform, string) error { return nil }
	fetchApplications = func(context.Context, *Service) ([]topcv.Application, error) {
		return nil, errors.New("timeout")
	}
	res, err := s.AssistApply(ctx, id)
	if err != nil || !strings.Contains(res.Message, "Couldn't check TopCV") {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	if j, _ := s.GetJob(ctx, id); j.ApplyState != jobs.ApplyNone {
		t.Fatalf("after a failed check: apply_state %q", j.ApplyState)
	}
}

// A window can stay open 20 minutes at most. An apply still "filling" long
// after that (the board restarted, the process died) is cleared by the sweep.
func TestStaleFillingIsCleared(t *testing.T) {
	s, id := applySvc(t)
	ctx := context.Background()
	start := time.Now()
	s.now = func() time.Time { return start }
	if err := s.setApplyState(ctx, id, jobs.ApplyFilling, "window open"); err != nil {
		t.Fatal(err)
	}
	s.SweepExpired(ctx)
	if j, _ := s.GetJob(ctx, id); j.ApplyState != jobs.ApplyFilling {
		t.Fatalf("a fresh window was cleared: %q", j.ApplyState)
	}
	s.now = func() time.Time { return start.Add(applyStaleAfter + time.Minute) }
	if j, _ := s.GetJob(ctx, id); j.ApplyState != jobs.ApplyNone {
		t.Fatalf("stale filling shown: %q", j.ApplyState)
	}
	s.SweepExpired(ctx)
	if j, _ := s.st.Get(ctx, id); j.ApplyState != jobs.ApplyNone {
		t.Fatalf("stale filling left in the database: %q", j.ApplyState)
	}
}

// A second apply can't open another window while one is open or a question
// is waiting for the user's answer.
func TestApplyRefusedWhileOneIsOpen(t *testing.T) {
	s, id := applySvc(t)
	ctx := context.Background()
	for _, st := range []string{jobs.ApplyFilling, jobs.ApplyConfirm} {
		if err := s.st.SetApplyState(ctx, id, st, "", s.now()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.PrepareApply(ctx, id); !errors.Is(err, ErrInvalid) {
			t.Fatalf("apply while %q = %v", st, err)
		}
	}
}

// "Not yet" only answers an open question: it doesn't wipe a recorded
// application. "Yes" never moves an interview or offer back to Applied.
func TestConfirmAppliedGuards(t *testing.T) {
	s, id := applySvc(t)
	ctx := context.Background()
	if err := s.st.SetApplyState(ctx, id, jobs.ApplySent, "email", s.now()); err != nil {
		t.Fatal(err)
	}
	if j, _ := s.ConfirmApplied(ctx, id, false); j.ApplyState != jobs.ApplySent {
		t.Fatalf("not yet cleared a sent application: %q", j.ApplyState)
	}
	s.SetStatus(ctx, id, jobs.StageInterview)
	if j, err := s.ConfirmApplied(ctx, id, true); err != nil || j.Status != jobs.StageInterview {
		t.Fatalf("yes moved an interview back: %q, %v", j.Status, err)
	}
}

// Every apply_state the service writes is declared, and every declared one
// is reachable by a transition.
func TestApplyStatesDeclared(t *testing.T) {
	for _, st := range jobs.ApplyStates {
		reached := st == jobs.ApplyNone
		for _, from := range jobs.ApplyStates {
			if jobs.ApplyMoveOK(from, st) && from != st {
				reached = true
			}
		}
		if !reached {
			t.Errorf("apply_state %q can't be entered", st)
		}
		if st != jobs.ApplyNone && !jobs.ApplyMoveOK(st, jobs.ApplyNone) && !jobs.ApplyMoveOK(st, jobs.ApplySent) {
			t.Errorf("apply_state %q can't be left", st)
		}
	}
	if jobs.ApplyMoveOK(jobs.ApplySent, jobs.ApplyNone) {
		t.Error("a recorded application can be wiped")
	}
}

// A new application starts a new follow-up cycle: a follow-up recorded for an
// earlier one doesn't carry over (Today counts from the applied date again).
func TestReapplyClearsOldFollowUp(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	j, _ := s.AddJob(ctx, NewJob{Title: "Analyst"})
	s.SetStatus(ctx, j.ID, jobs.StageApplied)
	if _, err := s.MarkFollowedUp(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	s.SetStatus(ctx, j.ID, jobs.StageSaved)
	got, _ := s.SetStatus(ctx, j.ID, jobs.StageApplied)
	if got.FollowupSentAt != "" {
		t.Fatalf("old follow-up carried into a new application: %q", got.FollowupSentAt)
	}
}

// Moving a swept job out of Closed keeps it, unless the same edit says
// keep off (R-PIP05 with an explicit choice).
func TestUnsweepRespectsExplicitKeep(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	j, _ := s.AddJob(ctx, NewJob{Title: "Old"})
	notes := sweptNote + " the posting closed on 2026-01-01."
	s.UpdateJob(ctx, j.ID, Patch{Status: strPtr(jobs.StageClosed), Notes: &notes})
	off := false
	got, err := s.UpdateJob(ctx, j.ID, Patch{Status: strPtr(jobs.StageSaved), Keep: &off})
	if err != nil || got.Keep {
		t.Fatalf("keep = %v, err %v: the explicit keep off was overridden", got.Keep, err)
	}
	got, _ = s.UpdateJob(ctx, j.ID, Patch{Status: strPtr(jobs.StageClosed)})
	got, _ = s.UpdateJob(ctx, j.ID, Patch{Status: strPtr(jobs.StageWaiting)})
	if !got.Keep {
		t.Fatal("a swept job moved out of Closed wasn't kept")
	}
}

// Every face reads "follow-up due" from the job itself, computed once.
func TestJobsCarryFollowUpDue(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	j, _ := s.AddJob(ctx, NewJob{Title: "Quiet"})
	old := jobs.AppliedPrefix + s.now().AddDate(0, 0, -9).Format("2006-01-02")
	s.UpdateJob(ctx, j.ID, Patch{Status: strPtr(jobs.StageApplied), ExpiresAt: &old})
	if got, _ := s.GetJob(ctx, j.ID); !got.FollowUpDue {
		t.Fatal("a job 9 days without an answer isn't due a follow-up")
	}
	s.MarkFollowedUp(ctx, j.ID)
	if got, _ := s.GetJob(ctx, j.ID); got.FollowUpDue {
		t.Fatal("still due right after a follow-up")
	}
}

// The email draft's states: nothing to reject without a draft, and saying
// "sent" twice records one sending.
func TestDraftMoves(t *testing.T) {
	s, id := docSvc(t)
	ctx := context.Background()
	if _, err := s.RejectDraft(ctx, id); !errors.Is(err, ErrInvalid) {
		t.Fatalf("reject with no draft = %v", err)
	}
	if j, _ := s.GetJob(ctx, id); j.DraftStatus != "" {
		t.Fatalf("draft status with no draft = %q", j.DraftStatus)
	}
	s.SubmitDraft(ctx, id, Draft{To: "hr@duck.vn", Subject: "Application", Body: "Hello, I'd like to apply for this role."})
	s.MarkDraftSent(ctx, id)
	s.MarkDraftSent(ctx, id)
	evs, _ := s.Activity(ctx, 50)
	n := 0
	for _, e := range evs {
		if strings.HasPrefix(e.Message, "Application email sent") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d \"email sent\" lines for one email", n)
	}
}

// A job moved to Applied by mistake and moved back (or the move undone) gets
// its posting's closing date back, with its deadline clock (owner decision
// 2026-12-02, Q11).
func TestLeavingAppliedRestoresDeadline(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	deadline := jobs.ExpirePrefix + s.now().AddDate(0, 0, 5).Format("2006-01-02")
	for _, back := range []string{jobs.StageSaved, jobs.StageWaiting, jobs.StageClosed} {
		from := back
		id, err := s.st.Add(ctx, jobs.Job{Title: "Analyst " + back, Status: from, ExpiresAt: deadline}, s.now())
		if err != nil {
			t.Fatal(err)
		}
		applied, _ := s.SetStatus(ctx, id, jobs.StageApplied)
		if jobs.ParseExpiry(applied.ExpiresAt).Kind != jobs.KindApplied {
			t.Fatalf("%s -> applied: expires_at %q", from, applied.ExpiresAt)
		}
		got, err := s.SetStatus(ctx, id, back)
		if err != nil || got.ExpiresAt != deadline {
			t.Fatalf("applied -> %s: expires_at %q, want %q (%v)", back, got.ExpiresAt, deadline, err)
		}
		if back != jobs.StageClosed && (got.Clock == nil || got.Clock.Kind != "deadline") {
			t.Fatalf("applied -> %s: no deadline clock: %+v", back, got.Clock)
		}
	}
	// A job swept out of Applied keeps its applied date in Closed; moving it
	// to Saved still brings the closing date back.
	id, _ := s.st.Add(ctx, jobs.Job{Title: "Swept", Status: jobs.StageSaved, ExpiresAt: deadline}, s.now())
	s.SetStatus(ctx, id, jobs.StageApplied)
	cur, _ := s.st.Get(ctx, id)
	if ok, err := s.st.CloseIfUnchanged(ctx, id, cur.Status, cur.UpdatedAt, sweptNote+" no answer.", s.now()); !ok || err != nil {
		t.Fatalf("sweep close = %v %v", ok, err)
	}
	if got, _ := s.SetStatus(ctx, id, jobs.StageSaved); got.ExpiresAt != deadline {
		t.Fatalf("swept, then saved: expires_at %q, want %q", got.ExpiresAt, deadline)
	}
}

// Applying to a Closed job starts the same no-answer countdown as applying
// from Saved, so the sweep closes it again after 27 days without an answer
// (owner decision 2026-12-02, Q12).
func TestApplyFromClosedStartsCountdown(t *testing.T) {
	s := newSvc(t)
	ctx := context.Background()
	today := jobs.AppliedPrefix + s.now().Format("2006-01-02")
	old := jobs.AppliedPrefix + s.now().AddDate(0, 0, -60).Format("2006-01-02")
	for _, start := range []string{"", jobs.ExpirePrefix + "2026-01-01", old} {
		id, _ := s.st.Add(ctx, jobs.Job{Title: "Closed", Status: jobs.StageClosed, ExpiresAt: start}, s.now())
		got, err := s.SetStatus(ctx, id, jobs.StageApplied)
		if err != nil || got.ExpiresAt != today {
			t.Fatalf("closed (%q) -> applied: expires_at %q, want %q (%v)", start, got.ExpiresAt, today, err)
		}
		if got.Clock == nil || got.Clock.Kind != "applied" {
			t.Fatalf("closed -> applied: no countdown: %+v", got.Clock)
		}
		if note := sweepNote(got, s.now().AddDate(0, 0, jobs.ApplySilenceDays+jobs.ClearGraceDays+1)); note == "" {
			t.Fatalf("closed (%q) -> applied: never swept again", start)
		}
	}
	// The assisted-apply "yes, I sent it" path from Closed does the same.
	s2, aid := applySvc(t)
	s2.SetStatus(ctx, aid, jobs.StageClosed)
	if j, err := s2.ConfirmApplied(ctx, aid, true); err != nil || jobs.ParseExpiry(j.ExpiresAt).Kind != jobs.KindApplied {
		t.Fatalf("confirm from closed: %q, %v", j.ExpiresAt, err)
	}
}
