package hosted

import (
	"encoding/json"
	"strings"
	"testing"
)

// Images are optional in the Muse contract: a legacy batch (no images
// field) validates and marshals without the key, so its digest — and
// therefore its replayed receipt — is unchanged. An off-allowlist image
// URL is refused before import, dry or live.
func TestMuseImagesOptionalAndAllowlisted(t *testing.T) {
	b := museReviewBatch(t)
	if err := validateMuse(b); err != nil {
		t.Fatalf("legacy batch without images rejected: %v", err)
	}
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"images"`) {
		t.Fatal("legacy batch marshals an images key; digest would change")
	}

	b.Posts[0].Images = []string{"https://scontent.fhan2-5.fna.fbcdn.net/v/t39/1_n.jpg?oh=x"}
	if err := validateMuse(b); err != nil {
		t.Fatalf("fbcdn image rejected: %v", err)
	}
	for _, bad := range []string{
		"https://evil.example.com/x.jpg",
		"http://scontent.fna.fbcdn.net/x.jpg",
		"https://fbcdn.net.evil.example.com/x.jpg",
	} {
		b.Posts[0].Images = []string{bad}
		if err := validateMuse(b); err == nil {
			t.Errorf("accepted image %q", bad)
		}
	}
	// The schemas declare images optional (never required) on post items.
	for name, schema := range map[string]json.RawMessage{"legacy": museSchema, "groups": museGroupsSchema} {
		var doc struct {
			Properties struct {
				Posts struct {
					Items struct {
						Properties map[string]json.RawMessage `json:"properties"`
						Required   []string                   `json:"required"`
					} `json:"items"`
				} `json:"posts"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(schema, &doc); err != nil {
			t.Fatal(err)
		}
		items := doc.Properties.Posts.Items
		if _, ok := items.Properties["images"]; !ok {
			t.Errorf("%s schema has no images property", name)
		}
		for _, r := range items.Required {
			if r == "images" {
				t.Errorf("%s schema requires images; legacy batches would break", name)
			}
		}
	}
}

// image_text is optional and omitempty (legacy digests unchanged), an
// empty caption is valid only with images + transcription, and oversized
// or orphaned transcription rejects the batch before any write.
func TestMuseImageTextContract(t *testing.T) {
	b := museReviewBatch(t)
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"image_text"`) {
		t.Fatal("legacy batch marshals an image_text key; digest would change")
	}
	img := []string{"https://scontent.fhan2-5.fna.fbcdn.net/v/t39/1_n.jpg?oh=x"}

	// Image-only post: empty caption, images and transcription.
	b.Posts[0].Text = ""
	b.Posts[0].Images = img
	b.Posts[0].ImageText = "Tuyển AI Automation Engineer\nĐà Nẵng"
	if err := validateMuse(b); err != nil {
		t.Fatalf("image-only post rejected: %v", err)
	}
	// Empty caption without transcription still rejects.
	b.Posts[0].ImageText = ""
	if err := validateMuse(b); err == nil {
		t.Fatal("empty caption without image_text accepted")
	}
	// Oversized transcription rejects the whole batch.
	b.Posts[0].Text = "caption"
	b.Posts[0].ImageText = strings.Repeat("a", 20001)
	if err := validateMuse(b); err == nil {
		t.Fatal("oversized image_text accepted")
	}
	// Transcription without images rejects.
	b.Posts[0].Images = nil
	b.Posts[0].ImageText = "chữ trong ảnh"
	if err := validateMuse(b); err == nil {
		t.Fatal("orphan image_text accepted")
	}
	// OCR absence never blocks: caption + images, no image_text.
	b.Posts[0].Images = img
	b.Posts[0].ImageText = ""
	if err := validateMuse(b); err != nil {
		t.Fatalf("images without OCR rejected: %v", err)
	}
	// Both schemas declare image_text optional.
	for name, schema := range map[string]json.RawMessage{"legacy": museSchema, "groups": museGroupsSchema} {
		if !strings.Contains(string(schema), `"image_text"`) {
			t.Errorf("%s schema has no image_text property", name)
		}
	}
}
