package service

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMuseFilterReasons(t *testing.T) {
	s := newSvc(t)
	configuredMuse(t, s, false)
	ctx := t.Context()
	addTerms(t, s, "positive_title", "tuyển")
	addTerms(t, s, "negative_content", "blockword")
	addTerms(t, s, "negative_company", "acme")
	texts := []string{
		"Tuyển sales kế toán blockword",
		"Sales thiết kế blockword",
		"Tuyển sales thiết kế blockword",
		"Tuyển thiết kế\nCông ty Acme\nblockword",
		"Tuyển thiết kế\nCông ty Acme",
		"Tuyển thiết kế Hà Nội",
	}
	var posts []GroupPost
	for i, text := range texts {
		posts = append(posts, musePost(100+i, text))
	}
	d := part("reasons_1", "reasons_b1", 1, 1, 6, 6, 0, posts)
	r, err := s.DeliverMuseScan(ctx, d)
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]int{}
	for i, code := range []string{"no_search_match", "positive_title", "negative_title", "negative_content", "negative_company", ""} {
		got := r.Results[i]
		if got.FilterReason != code || (code != "" && (got.MarkSeen || got.Status != "filtered")) || (code == "" && (!got.MarkSeen || got.Status != "imported")) {
			t.Fatalf("item %d = %+v, want %q", i, got, code)
		}
		if code != "" {
			expected[code]++
		}
	}
	st := groupStatus(t, s)
	if !reflect.DeepEqual(st.FilterReasons, expected) || *st.Filtered != 5 || *st.Imported != 1 {
		t.Fatalf("counts %+v", st)
	}
	for _, k := range []string{"muse.receipt.v1." + d.BatchID, museSummaryPrefix + MuseGroup, museScanPrefix + MuseGroup + "." + d.Stats.ScanID} {
		raw, ok, err := s.st.Setting(ctx, k)
		if err != nil || !ok || strings.Contains(strings.ToLower(raw), "blockword") || strings.Contains(strings.ToLower(raw), "acme") {
			t.Fatalf("unexpected telemetry for %s", k)
		}
	}
	// A changed filter must not reclassify an already committed batch.
	if _, err := s.st.RemoveKeywords(ctx, "negative_company", []string{"acme"}); err != nil {
		t.Fatal(err)
	}
	replay, err := s.DeliverMuseScan(ctx, d)
	if err != nil || !reflect.DeepEqual(replay, r) {
		t.Fatalf("replay changed %+v %v", replay, err)
	}
	d2 := part("reasons_2", "reasons_b2", 1, 1, 2, 2, 0, posts[4:])
	d2.Stats = nil
	d2.WindowTo = d.WindowTo.Add(time.Minute)
	d2.WindowFrom = d.WindowFrom.Add(time.Minute)
	r2, err := s.DeliverMuseScan(ctx, d2)
	if err != nil || r2.Results[0].Status != "imported" || r2.Results[1].Status != "duplicate" {
		t.Fatalf("legacy %+v %v", r2, err)
	}
	raw, _ := json.Marshal(r2)
	if strings.Contains(string(raw), "filter_reason") || len(groupStatus(t, s).FilterReasons) > 0 {
		t.Fatal("reason leaked to kept item or next scan")
	}
}

func TestMuseFilterReasonsAcrossParts(t *testing.T) {
	s := newSvc(t)
	configuredMuse(t, s, false)
	ctx := t.Context()
	p1 := part("split_filter", "split_first", 1, 2, 11, 11, 0, scanPosts(1, 10))
	p1.Posts[0] = musePost(1, "Sales thiết kế")
	p2 := part("split_filter", "split_second", 2, 2, 11, 11, 0, []GroupPost{musePost(11, "Kế toán")})
	for _, d := range []MuseDelivery{p2, p2, p1, p1} {
		if _, err := s.DeliverMuseScan(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	st := groupStatus(t, s)
	if *st.Filtered != 2 || !reflect.DeepEqual(st.FilterReasons, map[string]int{"negative_title": 1, "no_search_match": 1}) {
		t.Fatalf("split %+v", st)
	}
	// A pre-upgrade summary has no reason information, even with a known total.
	var old map[string]any
	key := museSummaryPrefix + MuseGroup
	raw, _, _ := s.st.Setting(ctx, key)
	if err := json.Unmarshal([]byte(raw), &old); err != nil {
		t.Fatal(err)
	}
	delete(old, "filter_reasons")
	encoded, _ := json.Marshal(old)
	if err := s.st.SetSetting(ctx, key, string(encoded)); err != nil {
		t.Fatal(err)
	}
	st = groupStatus(t, s)
	if *st.Filtered != 2 || len(st.FilterReasons) != 0 {
		t.Fatalf("fabricated historical reasons %+v", st)
	}
}
