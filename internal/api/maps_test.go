package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/service"
)

// The Maps Embed key comes from the environment only: unset or malformed
// means the board uses the plain Maps link, and the value is never echoed
// when malformed.
func TestMapsConfig(t *testing.T) {
	ts, _ := newTestServer(t)
	get := func() MapsConfig {
		t.Helper()
		resp := do(t, http.MethodGet, ts.URL+"/api/maps-config", "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("maps-config = %d", resp.StatusCode)
		}
		var cfg MapsConfig
		if err := json.NewDecoder(resp.Body).Decode(&cfg); err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	t.Setenv(service.MapsEmbedKeyEnv, "")
	if cfg := get(); cfg.EmbedKey != "" {
		t.Fatalf("unset key = %q, want empty (link fallback)", cfg.EmbedKey)
	}
	t.Setenv(service.MapsEmbedKeyEnv, "AIzaSyD-test_key-1234567890")
	if cfg := get(); cfg.EmbedKey != "AIzaSyD-test_key-1234567890" {
		t.Fatalf("configured key = %q", cfg.EmbedKey)
	}
	for _, bad := range []string{"short", "has spaces in it ok", "key/with/slashes123", "key?query=1&x=2"} {
		t.Setenv(service.MapsEmbedKeyEnv, bad)
		if cfg := get(); cfg.EmbedKey != "" {
			t.Errorf("malformed key %q echoed as %q", bad, cfg.EmbedKey)
		}
	}
}
