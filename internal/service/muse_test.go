package service

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/store"
)

func musePost(id int, text string) GroupPost {
	return GroupPost{URL: fmt.Sprintf("https://facebook.com/groups/%s/permalink/%d/", MuseGroup, id), Text: text}
}

func allowMuse(t *testing.T, s *Service) {
	t.Helper()
	ctx := t.Context()
	if _, _, err := s.FollowGroup(ctx, "https://www.facebook.com/groups/"+MuseGroup+"/"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SetGroupStatus(ctx, MuseGroup, "KHU PHỐ FREELANCER", FBPublic, ""); !ok || err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetLeadCheck(ctx, "facebook", false); err != nil {
		t.Fatal(err)
	}
	addTerms(t, s, "search_queries", "thiet ke")
	addTerms(t, s, "negative_title", "sales")
}

func TestMuseDeliveryPolicyAndRollback(t *testing.T) {
	s := newSvc(t)
	ctx := t.Context()
	items := []GroupPost{musePost(1, "Tuyển thiết kế Hà Nội"), musePost(2, "Tuyển thiết kế Đà Nẵng")}
	send := func() (MuseReceipt, error) {
		return s.DeliverMuse(ctx, MuseGroup, time.Time{}, "batch_001", sha256.Sum256([]byte("same")), true, "", items)
	}
	blocked := func() {
		t.Helper()
		if r, err := send(); !errors.Is(err, ErrMuseBlocked) || r.Committed || r.MarkSeen {
			t.Fatalf("unexpected response %+v %v", r, err)
		}
	}
	blocked()
	if _, _, err := s.FollowGroup(ctx, "https://facebook.com/groups/"+MuseGroup+"/"); err != nil {
		t.Fatal(err)
	}
	blocked()
	for _, vis := range []string{FBPrivate, FBUnavailable, FBPublic} {
		if _, err := s.SetGroupStatus(ctx, MuseGroup, "", vis, ""); err != nil {
			t.Fatal(err)
		}
		blocked() // public still needs terms
	}
	allowMuse(t, s)
	if _, err := s.PauseGroup(ctx, MuseGroup, true); err != nil {
		t.Fatal(err)
	}
	blocked()
	if _, err := s.PauseGroup(ctx, MuseGroup, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetSourceOn(ctx, "facebook", false); err != nil {
		t.Fatal(err)
	}
	blocked()
	if _, err := s.SetSourceOn(ctx, "facebook", true); err != nil {
		t.Fatal(err)
	}
	s.SetMaxJobs(1)
	if r, err := send(); !errors.Is(err, store.ErrJobLimit) || r.Committed {
		t.Fatalf("full batch %+v %v", r, err)
	}
	if list, err := s.ListJobs(ctx, ListFilter{}); err != nil || len(list) != 0 {
		t.Fatalf("partial write: %d %v", len(list), err)
	}
	s.SetMaxJobs(2)
	if r, err := send(); err != nil || !r.Committed || r.Imported != 2 || !r.MarkSeen {
		t.Fatalf("retry %+v %v", r, err)
	}
	if n, err := s.IngestGroupPosts(ctx, MuseGroup, items); err != nil || n != 0 {
		t.Fatalf("watcher duplicate %d %v", n, err)
	}
}

func TestMuseReceiptReplayAfterRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "board.db")
	ctx := t.Context()
	connect := func() *Service {
		st, err := store.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		return New(st)
	}
	s := connect()
	allowMuse(t, s)
	known := musePost(2, "Tuyển thiết kế tại Huế")
	if n, err := s.IngestGroupPosts(ctx, MuseGroup, []GroupPost{known}); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	text := "  Tuyển thiết kế website\nHà Nội\n"
	posts := []GroupPost{musePost(1, text), known, musePost(3, "sales thiết kế"), musePost(4, "khác")}
	digest := sha256.Sum256([]byte("request"))
	send := func() (MuseReceipt, error) {
		return s.DeliverMuse(ctx, MuseGroup, time.Time{}, "batch_partial", digest, false, "rate_limited", posts)
	}
	got, err := send()
	if err != nil || !got.Committed || got.MarkSeen || got.Complete || got.Imported != 1 || len(got.Results) != 4 {
		t.Fatalf("receipt %+v %v", got, err)
	}
	for i, want := range []string{"imported", "duplicate", "filtered", "filtered"} {
		item := got.Results[i]
		if item.Status != want || item.MarkSeen != (i < 2) || item.Permalink != fmt.Sprintf("https://www.facebook.com/groups/%s/posts/%d/", MuseGroup, i+1) {
			t.Fatalf("result %+v", item)
		}
	}
	s.st.Close()
	s = connect()
	if _, err := s.PauseGroup(ctx, MuseGroup, true); err != nil {
		t.Fatal(err)
	}
	if again, err := send(); err != nil || !reflect.DeepEqual(again, got) {
		t.Fatalf("lost receipt %+v %v", again, err)
	}
	digest[0] ^= 1
	if r, err := send(); !errors.Is(err, ErrMuseConflict) || r.Committed {
		t.Fatalf("changed batch %+v %v", r, err)
	}
	list, err := s.ListJobs(ctx, ListFilter{})
	if err != nil || len(list) != 2 || list[0].FullJD != text || list[0].DiscoverySource != "facebook" {
		t.Fatalf("saved jobs %v %v", list, err)
	}
}

func TestMuseConcurrentRetries(t *testing.T) {
	file := filepath.Join(t.TempDir(), "board.db")
	ctx := t.Context()
	services := make([]*Service, 2)
	for i := range services {
		st, err := store.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		services[i] = New(st)
	}
	allowMuse(t, services[0])
	done := make(chan error, 12)
	for i := range 12 {
		go func() {
			r, err := services[i%2].DeliverMuse(ctx, MuseGroup, time.Time{}, "one_batch", sha256.Sum256([]byte("retry")), true, "", []GroupPost{musePost(23, "Tuyển thiết kế remote")})
			if err == nil && (!r.Committed || r.Imported != 1 || !r.MarkSeen) {
				err = fmt.Errorf("receipt %+v", r)
			}
			done <- err
		}()
	}
	for range 12 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	if list, err := services[0].ListJobs(ctx, ListFilter{}); err != nil || len(list) != 1 {
		t.Fatalf("saved %d %v", len(list), err)
	}
}

func TestMuseConfigScheduleAndGroupChanges(t *testing.T) {
	ctx := t.Context()
	s := newSvc(t)
	allowMuse(t, s)
	s.SetHosted(HostedInfo{User: "owner", Owner: true, MuseConfig: true})
	now := time.Date(2026, 12, 18, 7, 58, 52, 0, time.FixedZone("ICT", 7*3600))
	s.now = func() time.Time { return now }
	cfg := func(enabled bool, minutes, groups int) MuseConfig {
		t.Helper()
		v, err := s.MuseFacebookConfig(ctx)
		if err != nil || v.Enabled != enabled || v.EveryMinutes != minutes || len(v.Groups) != groups {
			t.Fatalf("config %+v %v", v, err)
		}
		return v
	}
	schedules, err := s.CrawlSchedules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	for _, sc := range schedules {
		if sc.Muse {
			count++
			if sc.Source != "facebook" || sc.EveryMinutes != 360 || sc.Configured || sc.Builtin {
				t.Fatal(sc)
			}
		}
	}
	if count != 1 {
		t.Fatal(schedules)
	}
	v := cfg(true, 360, 1)
	if !v.Groups[0].Due || len(v.Filters["negative_title"]) != 1 {
		t.Fatal(v)
	}
	send := func(id string) (MuseReceipt, error) {
		return s.DeliverMuse(ctx, MuseGroup, now, id, sha256.Sum256([]byte(id)), true, "", nil)
	}
	if _, err := send("first_window"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(3 * time.Minute)
	v = cfg(true, 360, 1)
	if v.Groups[0].Due || v.Groups[0].NextDueAt != "2026-12-18T14:00:00+07:00" {
		t.Fatal(v)
	}
	now = now.Add(time.Hour)
	if _, err := s.SetCrawlSchedule(ctx, "facebook", 60); err != nil {
		t.Fatal(err)
	}
	if !cfg(true, 60, 1).Groups[0].Due {
		t.Fatal("shorter interval was not picked up")
	}
	if _, err := s.SetCrawlSchedule(ctx, "facebook", 0); err != nil {
		t.Fatal(err)
	}
	cfg(false, 0, 0)
	if _, err := send("blocked_now"); !errors.Is(err, ErrMuseBlocked) {
		t.Fatal(err)
	}
	if _, err := send("first_window"); err != nil {
		t.Fatal("committed retry failed", err)
	}
	if _, err := s.SetCrawlSchedule(ctx, "facebook", 720); err != nil {
		t.Fatal(err)
	}
	if cfg(true, 720, 1).Groups[0].Due {
		t.Fatal("longer interval ignored")
	}
	for _, vis := range []string{FBPrivate, FBUnavailable, FBPublic} {
		if _, err := s.SetGroupStatus(ctx, MuseGroup, "", vis, ""); err != nil {
			t.Fatal(err)
		}
		if vis == FBPrivate || vis == FBUnavailable {
			cfg(false, 720, 0)
		}
	}
	if _, err := s.SetSourceOn(ctx, "facebook", false); err != nil {
		t.Fatal(err)
	}
	cfg(false, 720, 0)
	if _, err := s.SetSourceOn(ctx, "facebook", true); err != nil {
		t.Fatal(err)
	}
	if err := s.UnfollowGroup(ctx, MuseGroup); err != nil {
		t.Fatal(err)
	}
	cfg(false, 720, 0)
}

func TestMuseConfigPriorSingleGroupReceipt(t *testing.T) {
	s := newSvc(t)
	ctx := t.Context()
	allowMuse(t, s)
	s.SetHosted(HostedInfo{Owner: true, MuseConfig: true})
	s.now = func() time.Time { return time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC) }
	if err := s.st.SetSetting(ctx, "muse.receipt.v1.old_0001", `{"ReceivedAt":"2026-12-18T00:58:54.321Z"}`); err != nil {
		t.Fatal(err)
	}
	c, err := s.MuseFacebookConfig(ctx)
	if err != nil || len(c.Groups) != 1 || c.Groups[0].Due || c.Groups[0].NextDueAt != "2026-12-18T14:00:00+07:00" {
		t.Fatalf("%+v %v", c, err)
	}
}
