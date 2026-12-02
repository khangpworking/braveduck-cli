package service

import (
	"context"
	"errors"
	"testing"

	"github.com/khangpworking/braveduck-cli/internal/core/browser"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// A check that can't load the page at all (network down) learns nothing: an
// expired login must stay expired, not turn "unknown", which counts as
// usable for crawls and applies.
func TestCheckErrorKeepsExpired(t *testing.T) {
	s, fb := newPlatformSvc(t)
	ctx := context.Background()
	s.Connect(ctx, "topcv", LoginHooks{})
	fb.probeState = store.SessionExpired
	s.CheckPlatform(ctx, "topcv")

	fb.probeErr = errors.New("net::ERR_INTERNET_DISCONNECTED")
	if _, err := s.CheckPlatform(ctx, "topcv"); err == nil {
		t.Fatal("a check that couldn't load the page reported success")
	}
	if st := statusOf(t, s, "topcv"); st.Status != store.SessionExpired {
		t.Fatalf("check error turned an expired login into %q", st.Status)
	}
	if s.platformConnected(ctx, "topcv") {
		t.Fatal("expired login counted as connected after a failed check")
	}
}

// A session the vault can't open is marked expired wherever it is used
// (sync, apply), not only by an explicit check (R-SES04).
func TestUnopenableSessionMarkedExpiredOnUse(t *testing.T) {
	s, _ := newPlatformSvc(t)
	ctx := context.Background()
	s.Connect(ctx, "topcv", LoginHooks{})
	raw, _ := s.st.GetSession(ctx, "topcv")
	raw.Enc[len(raw.Enc)-1] ^= 1
	s.st.SaveSession(ctx, raw)

	if _, _, err := s.PlatformSession(ctx, "topcv"); err == nil {
		t.Fatal("tampered session opened")
	}
	if st := statusOf(t, s, "topcv"); st.Status != store.SessionExpired {
		t.Fatalf("tampered session after use = %q, want expired", st.Status)
	}
}

// The browser's probe results are the store's session statuses.
func TestProbeStatesAreSessionStates(t *testing.T) {
	if browser.LoggedIn != store.SessionConnected || browser.LoggedOut != store.SessionExpired || browser.Unknown != store.SessionUnknown {
		t.Fatal("core/browser probe results drifted from store session statuses")
	}
}
