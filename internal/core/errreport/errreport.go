// Package errreport sends braveduck's error reports to Sentry: crashes,
// failed background jobs and server errors, after Scrub has taken the
// user's personal data out of them (see scrub.go and the README's
// "Error reports" section).
//
// It is on by default. BRAVEDUCK_SENTRY=off (or an empty SENTRY_DSN) turns
// it off; SENTRY_DSN points it at another Sentry project. Nothing here
// writes to stdout: `braveduck mcp` speaks MCP there (R-MCP01).
package errreport

import (
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
)

// DefaultDSN is braveduck's own Sentry project. A DSN only lets a client
// send events to that project; it is not a secret.
const DefaultDSN = "https://08583c9b468af6c51693a440c601e135@o4512478927847424.ingest.de.sentry.io/4512478993317968"

// flushTimeout bounds how long exiting waits for reports to be delivered.
const flushTimeout = 2 * time.Second

var enabled atomic.Bool

// Config is what Init needs to know about this build.
type Config struct {
	Release     string // e.g. braveduck@v0.3.0
	Environment string // "development" or "production"
}

// DSN resolves where reports go and whether they are on at all:
// BRAVEDUCK_SENTRY=off|0|false|no turns reports off, a set SENTRY_DSN
// replaces the built-in DSN, and an empty SENTRY_DSN turns reports off.
func DSN(lookup func(string) (string, bool)) (string, bool) {
	if v, _ := lookup("BRAVEDUCK_SENTRY"); isOff(v) {
		return "", false
	}
	if v, ok := lookup("SENTRY_DSN"); ok {
		v = strings.TrimSpace(v)
		return v, v != ""
	}
	return DefaultDSN, true
}

func isOff(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "off", "0", "false", "no", "disabled":
		return true
	}
	return false
}

// Init starts error reporting for this process unless it is turned off.
// It reports whether reports are on. A bad DSN turns reports off quietly:
// error reporting must never stop braveduck from running.
func Init(c Config) bool {
	dsn, on := DSN(os.LookupEnv)
	if !on {
		return false
	}
	if err := sentry.Init(clientOptions(dsn, c)); err != nil {
		return false
	}
	enabled.Store(true)
	return true
}

// clientOptions is the SDK configuration: no personal data collected, every
// event scrubbed, nothing written to stdout.
func clientOptions(dsn string, c Config) sentry.ClientOptions {
	env := c.Environment
	if v := strings.TrimSpace(os.Getenv("SENTRY_ENVIRONMENT")); v != "" {
		env = v
	}
	if env == "" {
		env = "production"
	}
	rate := 0.1
	if env == "development" {
		rate = 1.0
	}
	release := c.Release
	if release == "" {
		// Never empty: an empty Release makes the SDK run `git describe`
		// in the user's working directory.
		release = "braveduck@unknown"
	}
	off := sentry.CollectionOff
	return sentry.ClientOptions{
		Dsn:         dsn,
		Release:     release,
		Environment: env,
		// Debug stays off, and its writer is stderr if it is ever turned
		// on: stdout belongs to MCP.
		Debug:       false,
		DebugWriter: os.Stderr,
		// SendDefaultPII is left at its zero value (false); it is
		// deprecated in favour of DataCollection, which turns off
		// everything the SDK would collect about the user or the request.
		DataCollection: &sentry.DataCollection{
			UserInfo:    sentry.Set(false),
			Cookies:     &sentry.KeyValueCollectionBehavior{Mode: off},
			HTTPHeaders: &sentry.HeaderCollectionConfig{Request: &sentry.KeyValueCollectionBehavior{Mode: off}, Response: &sentry.KeyValueCollectionBehavior{Mode: off}},
			HTTPBodies:  []sentry.BodyType{},
			QueryParams: &sentry.KeyValueCollectionBehavior{Mode: off},
		},
		// A fixed name, so the SDK never fills in the machine's hostname.
		ServerName:       "braveduck",
		EnableTracing:    true,
		TracesSampleRate: rate,
		AttachStacktrace: true,
		BeforeSend: func(e *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			return Scrub(e)
		},
		BeforeSendTransaction: func(e *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			return Scrub(e)
		},
		BeforeBreadcrumb: func(b *sentry.Breadcrumb, _ *sentry.BreadcrumbHint) *sentry.Breadcrumb {
			return ScrubBreadcrumb(b)
		},
	}
}

// Enabled reports whether Init turned reports on.
func Enabled() bool { return enabled.Load() }

// Flush waits briefly for queued reports to be delivered; call it before
// the process exits.
func Flush() {
	if Enabled() {
		sentry.Flush(flushTimeout)
	}
}

// Capture reports err with tags (for example job=crawl, site=vietnamworks).
// It does nothing when reports are off or err is nil.
func Capture(err error, tags map[string]string) {
	if err == nil || !Enabled() {
		return
	}
	sentry.WithScope(func(scope *sentry.Scope) {
		scope.SetTags(tags)
		sentry.CaptureException(err)
	})
}

// CaptureJob reports a failed background job run, tagged with the job and
// the site it ran against.
func CaptureJob(err error, job, site string) {
	tags := map[string]string{"job": job}
	if site != "" {
		tags["site"] = site
	}
	Capture(err, tags)
}

// HTTPHandler wraps h so a panic in a handler is reported (and then
// re-raised, so net/http still answers and logs it as before) and requests
// are traced. With reports off it returns h unchanged.
func HTTPHandler(h http.Handler) http.Handler {
	if !Enabled() {
		return h
	}
	return sentryhttp.New(sentryhttp.Options{Repanic: true}).Handle(h)
}

// Repanic reports a panic and panics again, so the program still crashes
// the way it would have. Use it as `defer errreport.Repanic()` at the top of
// main and of long-running goroutines.
func Repanic() {
	r := recover()
	if r == nil {
		return
	}
	if Enabled() {
		sentry.CurrentHub().Recover(r)
		sentry.Flush(flushTimeout)
	}
	panic(r)
}
