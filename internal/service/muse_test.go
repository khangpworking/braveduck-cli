package service

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"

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
		return s.DeliverMuse(ctx, "batch_001", sha256.Sum256([]byte("same")), true, "", items)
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
		return s.DeliverMuse(ctx, "batch_partial", digest, false, "rate_limited", posts)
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
			r, err := services[i%2].DeliverMuse(ctx, "one_batch", sha256.Sum256([]byte("retry")), true, "", []GroupPost{musePost(23, "Tuyển thiết kế remote")})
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
