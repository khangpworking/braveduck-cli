package service

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/store"
)

func TestMuseOnlyVisibilityAndHealth(t *testing.T) {
	ctx := t.Context()
	s := newSvc(t)
	configuredMuse(t, s, false)
	s.SetHosted(HostedInfo{Owner: true, MuseConfig: true, MuseOnly: true})
	start := scanTo
	now := start
	s.now = func() time.Time { return now }
	set := func(vis string, at time.Time) {
		if err := s.st.SetFBGroupStatus(ctx, MuseGroup, "test", vis, "", at); err != nil {
			t.Fatal(err)
		}
	}
	cfg := func(want bool) {
		t.Helper()
		got, err := s.MuseFacebookConfig(ctx)
		if err != nil || got.Enabled != want || (len(got.Groups) == 1) != want {
			t.Fatalf("eligible want %v got %+v err %v", want, got, err)
		}
	}
	health := func(want bool) {
		t.Helper()
		if s.MuseHealthy(ctx) != want {
			t.Fatalf("monitor health want %v", want)
		}
		v, err := s.CrawlStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range v.Sources {
			if r.Name == "facebook" {
				if r.Healthy != want || r.LastError == "legacy failure" {
					t.Fatalf("health want %v got %+v", want, r)
				}
				return
			}
		}
		t.Fatal("missing Facebook health row")
	}
	set(FBPublic, start)
	cfg(true)
	if err := s.ReportCrawl(ctx, "facebook", false, "legacy failure"); err != nil {
		t.Fatal(err)
	}
	d := part("only_scan_1", "only_batch_1", 1, 1, 1, 1, 0, scanPosts(1, 1))
	first, err := s.DeliverMuseScan(ctx, d)
	if err != nil || first.Imported != 1 {
		t.Fatalf("import %+v %v", first, err)
	}
	health(true)
	now = start.Add(11 * time.Hour)
	health(true)
	now = start.Add(12*time.Hour + time.Second)
	health(false)
	now = start.Add(24 * time.Hour)
	cfg(false)
	health(false)
	if r, err := s.DeliverMuseScan(ctx, d); err != nil || !reflect.DeepEqual(r, first) {
		t.Fatalf("committed replay %+v %v", r, err)
	}
	next := part("only_scan_2", "only_batch_2", 1, 1, 0, 0, 0, nil)
	next.WindowFrom, next.WindowTo = start, now
	for _, vis := range []string{FBPublic, FBPrivate, FBChecking, FBUnavailable} {
		set(vis, start)
		cfg(false)
		if _, err := s.DeliverMuseScan(ctx, next); !errors.Is(err, ErrMuseBlocked) {
			t.Fatalf("visibility %s allowed: %v", vis, err)
		}
	}
	set(FBPublic, now.Add(time.Minute))
	cfg(false)
	set(FBPublic, now)
	cfg(true)
	next.Complete = false
	next.Reason = "rate_limited"
	if _, err := s.DeliverMuseScan(ctx, next); err != nil {
		t.Fatal(err)
	}
	health(false)
	if err := s.st.SetCrawlSchedule(ctx, "facebook", 0); err != nil {
		t.Fatal(err)
	}
	cfg(false)
	health(true)
}

func TestMuseOnlyRechecksFreshnessOnCommit(t *testing.T) {
	s := newSvc(t)
	configuredMuse(t, s, false)
	ctx := t.Context()
	if err := s.st.SetFBGroupStatus(ctx, MuseGroup, "test", FBPublic, "", scanTo.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	d := store.FBDelivery{Group: MuseGroup, SourceSetting: sourcesOffKey, ReceiptKey: "muse.receipt.v1.stale_pub", Receipt: "{}", VerifyPublicAt: scanTo}
	if _, err := s.st.CommitFBDelivery(ctx, d, nil); !errors.Is(err, store.ErrDeliveryChanged) {
		t.Fatalf("stale check %v", err)
	}
	if _, ok, _ := s.st.Setting(ctx, d.ReceiptKey); ok {
		t.Fatal("stale receipt retained")
	}
}
