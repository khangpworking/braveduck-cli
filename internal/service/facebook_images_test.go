package service

import (
	"context"
	"strings"
	"testing"
)

func TestValidatePostingImagesAllowlist(t *testing.T) {
	good := []string{
		"https://scontent.fhan2-5.fna.fbcdn.net/v/t39.30808-6/123_n.jpg?oh=abc&oe=def",
		"https://external.fhan2-1.fna.fbcdn.net/emg1/v/t13/456.jpg",
	}
	got, err := ValidatePostingImages(append(append([]string{}, good...), good[0]))
	if err != nil || len(got) != 2 {
		t.Fatalf("good images = %v, %v (want deduped 2)", got, err)
	}
	if got, err := ValidatePostingImages(nil); err != nil || len(got) != 0 {
		t.Fatalf("no images = %v, %v (legacy batches must pass)", got, err)
	}
	bad := []string{
		"https://scontent.fna.fbcdn.net/%zz",
		"http://scontent.fna.fbcdn.net/x.jpg",                         // not https
		"https://evil.example.com/x.jpg",                              // arbitrary host
		"https://fbcdn.net.evil.example.com/x.jpg",                    // suffix trick
		"https://user@scontent.fna.fbcdn.net/x.jpg",                   // userinfo
		"https://scontent.fna.fbcdn.net:8443/x.jpg",                   // odd port
		"https://scontent.fna.fbcdn.net/",                             // no picture path
		"javascript:alert(1)",                                         // scheme
		"data:image/png;base64,AAAA",                                  // inline data
		"https://scontent.fna.fbcdn.net/" + strings.Repeat("a", 2100), // too long
	}
	for _, u := range bad {
		if _, err := ValidatePostingImages([]string{u}); err == nil {
			t.Errorf("accepted %q", u)
		}
	}
	many := make([]string, MaxPostingImages+1)
	for i := range many {
		many[i] = good[0]
	}
	if _, err := ValidatePostingImages(many); err == nil {
		t.Error("accepted more than MaxPostingImages")
	}
}

// Images ride along on a public-group import, are stored on the job, and
// never appear on another account's board.
func TestFacebookImagesStoredAndIsolated(t *testing.T) {
	ctx := context.Background()
	img := "https://scontent.fhan2-5.fna.fbcdn.net/v/t39.30808-6/123_n.jpg?oh=abc"
	setup := func() (*Service, string) {
		s := newSvc(t)
		g, _, err := s.FollowGroup(ctx, "https://www.facebook.com/groups/TuyenDungAI/")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SetGroupStatus(ctx, g.Key, "Tuyển dụng AI", FBPublic, ""); err != nil {
			t.Fatal(err)
		}
		addTerms(t, s, "search_queries", "ai automation")
		return s, g.Key
	}
	one, key := setup()
	post := GroupPost{
		URL:    "https://www.facebook.com/groups/tuyendungai/posts/111/",
		Text:   "Tuyển AI automation engineer, làm remote, lương 20 triệu",
		Images: []string{img},
	}
	added, err := one.IngestGroupPosts(ctx, key, []GroupPost{post})
	if err != nil || added != 1 {
		t.Fatalf("ingest = %d, %v", added, err)
	}
	list, _ := one.ListJobs(ctx, ListFilter{})
	if len(list) != 1 || len(list[0].Images) != 1 || list[0].Images[0] != img {
		t.Fatalf("stored job images = %+v", list)
	}
	// A post whose image is off-allowlist is rejected whole, not stored.
	bad := post
	bad.URL = "https://www.facebook.com/groups/tuyendungai/posts/222/"
	bad.Images = []string{"https://evil.example.com/x.jpg"}
	if added, err := one.IngestGroupPosts(ctx, key, []GroupPost{bad}); err != nil || added != 0 {
		t.Fatalf("bad-image ingest = %d, %v", added, err)
	}
	// Another account importing the same post without images sees none.
	two, key2 := setup()
	plain := post
	plain.Images = nil
	if added, err := two.IngestGroupPosts(ctx, key2, []GroupPost{plain}); err != nil || added != 1 {
		t.Fatalf("legacy ingest = %d, %v", added, err)
	}
	list, _ = two.ListJobs(ctx, ListFilter{})
	if len(list) != 1 || len(list[0].Images) != 0 {
		t.Fatalf("other account images = %+v", list)
	}
}
