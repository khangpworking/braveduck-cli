package main

import (
	"runtime/debug"
	"testing"
)

func TestConfigFromBuild(t *testing.T) {
	cases := []struct {
		name, version string
		settings      map[string]string
		release, env  string
	}{
		{"go install of a tag", "v0.3.0", nil, "braveduck@v0.3.0", "production"},
		{"go install of a commit", "v0.0.0-20261121041328-c261b93cee16", nil, "braveduck@v0.0.0-20261121041328-c261b93cee16", "production"},
		{"local build with changes", "v0.0.0-20261121041328-c261b93cee16+dirty", map[string]string{"vcs.revision": "c261b93cee16a193b8f6", "vcs.modified": "true"}, "braveduck@c261b93cee16-dirty", "development"},
		{"go run", "(devel)", nil, "braveduck@devel", "development"},
	}
	for _, c := range cases {
		info := &debug.BuildInfo{Main: debug.Module{Version: c.version}}
		for k, v := range c.settings {
			info.Settings = append(info.Settings, debug.BuildSetting{Key: k, Value: v})
		}
		got := configFromBuild(info)
		if got.Release != c.release || got.Environment != c.env {
			t.Errorf("%s: got %+v, want %s / %s", c.name, got, c.release, c.env)
		}
	}
}
