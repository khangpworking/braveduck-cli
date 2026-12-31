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
