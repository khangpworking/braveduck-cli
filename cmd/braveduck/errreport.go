package main

import (
	"runtime/debug"
	"strings"

	"github.com/khangpworking/braveduck-cli/internal/core/errreport"
)

// reportConfig names this build for error reports: its release, and whether
// it is a development build (go run, a local build with uncommitted changes,
// no version stamped) or a released one.
func reportConfig() errreport.Config {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return errreport.Config{Release: "braveduck@unknown", Environment: "development"}
	}
	return configFromBuild(info)
}

func configFromBuild(info *debug.BuildInfo) errreport.Config {
	v := info.Main.Version
	var rev string
	modified := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if v != "" && v != "(devel)" && !strings.Contains(v, "+dirty") {
		return errreport.Config{Release: "braveduck@" + v, Environment: "production"}
	}
	release := "braveduck@devel"
	if rev != "" {
		if len(rev) > 12 {
			rev = rev[:12]
		}
		release = "braveduck@" + rev
		if modified {
			release += "-dirty"
		}
	}
	return errreport.Config{Release: release, Environment: "development"}
}
