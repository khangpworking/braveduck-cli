package service

import (
	"context"
	"strings"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
)

const testImageURL = "https://scontent.fhan2-5.fna.fbcdn.net/v/t39.30808-6/poster_n.jpg?oh=abc"

func imageTextSetup(t *testing.T, terms ...string) (*Service, string) {
	t.Helper()
	ctx := context.Background()
	s := newSvc(t)
	g, _, err := s.FollowGroup(ctx, "https://www.facebook.com/groups/TuyenDungAI/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetGroupStatus(ctx, g.Key, "Tuyển dụng AI", FBPublic, ""); err != nil {
		t.Fatal(err)
	}
	addTerms(t, s, "search_queries", terms...)
	return s, g.Key
}

// An image-only post (empty caption) imports from its transcribed text,
// keeps the original images, and board search finds it by that text.
func TestImageOnlyPostImportsAndSearches(t *testing.T) {
	ctx := context.Background()
	s, key := imageTextSetup(t, "ai automation")
	post := GroupPost{
		URL:       "https://www.facebook.com/groups/tuyendungai/posts/111/",
		Text:      "",
		Images:    []string{testImageURL},
		ImageText: "Tuyển AI Automation Engineer\nLàm remote tại Đà Nẵng\nLương 20 triệu",
	}
	added, err := s.IngestGroupPosts(ctx, key, []GroupPost{post})
	if err != nil || added != 1 {
		t.Fatalf("image-only ingest = %d, %v", added, err)
	}
	list, _ := s.ListJobs(ctx, ListFilter{})
	if len(list) != 1 {
		t.Fatalf("jobs = %+v", list)
	}
	j := list[0]
	if j.ImageText != post.ImageText || len(j.Images) != 1 || j.Images[0] != testImageURL {
		t.Fatalf("stored image_text/images = %q %+v", j.ImageText, j.Images)
	}
	if j.FullJD != "" {
		t.Fatalf("caption jd_full = %q, want empty (provenance kept apart)", j.FullJD)
	}
	// Board search is accent-insensitive over the transcribed text.
	found, _ := s.ListJobs(ctx, ListFilter{Query: "da nang"})
	if len(found) != 1 {
		t.Fatalf("search by image_text = %d jobs", len(found))
	}
	// Rating JD carries the labelled machine-read section.
	if jd := toRatingJob(j).Description; !strings.Contains(jd, "Text from images (machine-read)") ||
		!strings.Contains(jd, "Đà Nẵng") {
		t.Fatalf("rating JD = %q", jd)
	}
	// Another board importing the same post without transcription sees none.
	two, key2 := imageTextSetup(t, "ai automation")
	plain := post
	plain.Text = "Tuyển AI automation engineer"
	plain.ImageText = ""
	if added, err := two.IngestGroupPosts(ctx, key2, []GroupPost{plain}); err != nil || added != 1 {
		t.Fatalf("other board ingest = %d, %v", added, err)
	}
	list, _ = two.ListJobs(ctx, ListFilter{})
	if len(list) != 1 || list[0].ImageText != "" {
		t.Fatalf("other board image_text leaked: %+v", list)
	}
}

// OCR absence/failure never blocks import: images without image_text
// behave exactly as before, and an empty caption without transcription
// is still rejected.
func TestImageTextAbsenceNeverBlocks(t *testing.T) {
	ctx := context.Background()
	s, key := imageTextSetup(t, "ai automation")
	withImages := GroupPost{
		URL:    "https://www.facebook.com/groups/tuyendungai/posts/111/",
		Text:   "Tuyển AI automation engineer, remote",
		Images: []string{testImageURL},
	}
	if added, err := s.IngestGroupPosts(ctx, key, []GroupPost{withImages}); err != nil || added != 1 {
		t.Fatalf("no-OCR ingest = %d, %v", added, err)
	}
	empty := GroupPost{
		URL:    "https://www.facebook.com/groups/tuyendungai/posts/222/",
		Text:   "  ",
		Images: []string{testImageURL},
	}
	if added, err := s.IngestGroupPosts(ctx, key, []GroupPost{empty}); err != nil || added != 0 {
		t.Fatalf("empty caption without transcription = %d, %v", added, err)
	}
}

// Bounds: oversized, non-UTF-8, or orphaned transcription is invalid;
// accents and line breaks survive validation.
func TestValidateImageTextBounds(t *testing.T) {
	imgs := []string{testImageURL}
	if got, err := ValidateImageText("  Kỹ sư AI\nĐà Nẵng  ", imgs); err != nil || got != "Kỹ sư AI\nĐà Nẵng" {
		t.Fatalf("valid = %q, %v", got, err)
	}
	if got, err := ValidateImageText("", nil); err != nil || got != "" {
		t.Fatalf("absent = %q, %v", got, err)
	}
	for name, tc := range map[string]struct {
		text   string
		images []string
	}{
		"oversized": {strings.Repeat("a", MaxImageTextBytes+1), imgs},
		"orphan":    {"chữ trong ảnh", nil},
		"non-utf8":  {string([]byte{0xff, 0xfe}), imgs},
	} {
		if _, err := ValidateImageText(tc.text, tc.images); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := ValidateImageText(strings.Repeat("a", MaxImageTextBytes), imgs); err != nil {
		t.Errorf("at bound rejected: %v", err)
	}
}

// Negative filter terms inside the transcribed text filter the post,
// exactly like caption text.
func TestImageTextNegativeFilter(t *testing.T) {
	ctx := context.Background()
	s, key := imageTextSetup(t, "ai automation")
	addTerms(t, s, "negative_content", "đa cấp")
	post := GroupPost{
		URL:       "https://www.facebook.com/groups/tuyendungai/posts/111/",
		Text:      "Tuyển AI automation",
		Images:    []string{testImageURL},
		ImageText: "Thu nhập không giới hạn, mô hình đa cấp",
	}
	if added, err := s.IngestGroupPosts(ctx, key, []GroupPost{post}); err != nil || added != 0 {
		t.Fatalf("negative image_text ingest = %d, %v", added, err)
	}
}

// jobJDText labels provenance and keeps caption-only jobs unchanged.
func TestJobJDTextLabelling(t *testing.T) {
	if got := jobJDText(jobs.Job{FullJD: "caption"}); got != "caption" {
		t.Fatalf("caption only = %q", got)
	}
	got := jobJDText(jobs.Job{FullJD: "caption", ImageText: "poster"})
	want := "caption\n\nText from images (machine-read):\nposter"
	if got != want {
		t.Fatalf("composed = %q, want %q", got, want)
	}
}
