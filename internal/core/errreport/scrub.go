package errreport

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/getsentry/sentry-go"
)

// Scrubbing: braveduck holds CVs, job-site logins and sealed sessions, so
// every report is cleaned before it leaves the machine. Scrub keeps what a
// developer needs to fix a bug (error types, stack traces with function
// names and line numbers, the job and site tags) and removes:
//
//   - the request's body, cookies, headers, query string and client address
//     (only its method and URL path stay);
//   - the user, the IP address and the machine's name;
//   - in messages, exception values, tags, contexts, breadcrumbs and span
//     data: email addresses, phone numbers, URL query strings and
//     credentials, tokens, cookies and secrets, coordinates and IP addresses;
//   - home folders in paths (/home/<user>, /Users/<user>, C:\Users\<user>
//     become ~), which carry the user's name;
//   - text that looks like a document (a CV, a job description) or like a
//     saved session, which is replaced whole;
//   - local variables in stack frames.
//
// Limits: the rules are patterns, so personal data in an unusual shape (a
// name on its own, an address, a phone number written without a leading 0 or
// +country code) can get through; an error message's first 1000 characters
// are kept after scrubbing.

// Placeholders the scrubber writes.
const (
	redacted  = "[redacted]"
	filtered  = "[Filtered]"
	maxText   = 1000
	maxDepth  = 8
	homeTilde = "~"
)

var (
	reEmail = regexp.MustCompile(`[\p{L}\p{N}._%+\-…*]+@[\p{L}\p{N}.\-]+\.[A-Za-z]{2,}`)
	// Phone numbers as Vietnamese and international numbers are written:
	// a leading 0 or +country code, then 8–11 more digits with optional
	// spaces, dots or dashes. Plain long numbers (ids, timestamps) are left.
	rePhone = regexp.MustCompile(`(?:\+\d{1,3}[ .\-]?|\(\+?\d{1,3}\)[ .\-]?|\b0)\d(?:[ .\-]?\d){7,10}\b`)
	reURL   = regexp.MustCompile(`(?i)\b(?:https?|wss?|ftp)://[^\s"'<>\x60]+`)
	reJWT   = regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+`)
	reAuth  = regexp.MustCompile(`(?i)\b(bearer|basic|token)\s+[A-Za-z0-9._~+/=\-]{8,}`)
	// key=value or key: value where the key names a secret.
	reSecretKV = regexp.MustCompile(`(?i)\b((?:proxy-)?authorization|set-cookie|cookies?|x-api-key|x-braveduck-proxy-secret|cf-access-jwt-assertion|cf_authorization|api[_-]?key|access[_-]?token|refresh[_-]?token|id[_-]?token|token|session(?:[_-]?id)?|sid|secret|password|passwd|pwd|passphrase|client[_-]?secret)("?\s*[:=]\s*)("[^"]*"|'[^']*'|[^\s,;&]+)`)
	// A Cookie or Set-Cookie header: everything up to the end of the line.
	reCookieHeader = regexp.MustCompile(`(?i)\b(set-cookie|cookies?)(\s*[:=]\s*)[^\n"]*`)
	// A cookie header's shape: two or more name=value pairs joined by "; ".
	reCookieList = regexp.MustCompile(`(?:[\w.\-]+=[^;\s]*;\s*){2,}[\w.\-]+=[^;\s]*`)
	reWSLHome    = regexp.MustCompile(`(?i)/mnt/[a-z]/Users/[^/\\\s"'\x60:;]+`)
	reUnixHome   = regexp.MustCompile(`/(?:home|Users)/[^/\\\s"'\x60:;]+|/root\b`)
	reWinHome    = regexp.MustCompile(`(?i)\b[a-z]:(?:\\\\|\\|/)Users(?:\\\\|\\|/)[^/\\\s"'\x60:;]+`)
	reCoords     = regexp.MustCompile(`-?\d{1,3}\.\d{3,}\s*,\s*-?\d{1,3}\.\d{3,}`)
	reLatLng     = regexp.MustCompile(`(?i)\b(lat|lng|lon|latitude|longitude)(\s*[=:]\s*)-?\d+(?:\.\d+)?`)
	reIPv4       = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	// A long run of token characters: session ids, API keys, base64 blobs.
	reBlob = regexp.MustCompile(`[A-Za-z0-9_\-+]{32,}={0,2}`)
	// Words a CV or a job description is made of (English and Vietnamese).
	reDocWord = regexp.MustCompile(`(?i)\b(experience|education|skills|summary|objective|curriculum vitae|resume|references|certifications?|responsibilities|requirements|benefits|kinh nghiệm|học vấn|kỹ năng|mục tiêu|yêu cầu|quyền lợi|mô tả công việc)\b`)
	// Map keys whose values are never sent.
	// (The SDK's own context keys, such as name, version, arch and
	// trace_id, are not among them.)
	reSensitiveKey = regexp.MustCompile(`(?i)^(ip|lat|lng|lon|latitude|longitude|user|username|address|body|query|query_string|headers|env|location)$|auth|cookie|session|token|secret|passw|api[_-]?key|credential|e-?mail|phone|cv|resume|profile|\.body|\.query|ip_address|remote_addr|localstorage`)
)

// homeDir is this user's home folder, replaced wherever it appears even
// when it is not under /home or C:\Users.
var homeDir = func() string {
	h, err := os.UserHomeDir()
	if err != nil || len(h) < 4 {
		return ""
	}
	return strings.TrimRight(h, `/\`)
}()

// Scrub cleans an event (an error or a transaction) in place and returns it.
func Scrub(e *sentry.Event) *sentry.Event {
	if e == nil {
		return nil
	}
	e.User = sentry.User{}
	e.ServerName = ""
	if e.Request != nil {
		e.Request = &sentry.Request{Method: e.Request.Method, URL: scrubRequestURL(e.Request.URL)}
	}
	e.Message = ScrubText(e.Message)
	e.Transaction = ScrubText(e.Transaction)
	for i := range e.Fingerprint {
		e.Fingerprint[i] = ScrubText(e.Fingerprint[i])
	}
	for k, v := range e.Tags {
		e.Tags[k] = ScrubText(v)
	}
	for name, c := range e.Contexts {
		e.Contexts[name] = scrubMap(c, 0)
	}
	for i := range e.Exception {
		x := &e.Exception[i]
		x.Type = ScrubText(x.Type)
		x.Value = ScrubText(x.Value)
		scrubStack(x.Stacktrace)
		if x.Mechanism != nil {
			x.Mechanism.Description = ScrubText(x.Mechanism.Description)
			x.Mechanism.Data = scrubMap(x.Mechanism.Data, 0)
		}
	}
	for i := range e.Threads {
		e.Threads[i].Name = ScrubText(e.Threads[i].Name)
		scrubStack(e.Threads[i].Stacktrace)
	}
	kept := e.Breadcrumbs[:0]
	for _, b := range e.Breadcrumbs {
		if b = ScrubBreadcrumb(b); b != nil {
			kept = append(kept, b)
		}
	}
	e.Breadcrumbs = kept
	for _, s := range e.Spans {
		if s == nil {
			continue
		}
		s.Name = ScrubText(s.Name)
		s.Description = ScrubText(s.Description)
		for k, v := range s.Tags {
			s.Tags[k] = ScrubText(v)
		}
		s.Data = scrubMap(s.Data, 0)
	}
	return e
}

// ScrubBreadcrumb cleans a breadcrumb's message and data.
func ScrubBreadcrumb(b *sentry.Breadcrumb) *sentry.Breadcrumb {
	if b == nil {
		return nil
	}
	b.Message = ScrubText(b.Message)
	b.Data = scrubMap(b.Data, 0)
	return b
}

// scrubStack keeps each frame's function, module and line, takes the home
// folder out of its file paths and drops its local variables.
func scrubStack(st *sentry.Stacktrace) {
	if st == nil {
		return
	}
	for i := range st.Frames {
		f := &st.Frames[i]
		f.Filename = ScrubPath(f.Filename)
		f.AbsPath = ScrubPath(f.AbsPath)
		f.Vars = nil
		f.ContextLine = ScrubText(f.ContextLine)
		for j := range f.PreContext {
			f.PreContext[j] = ScrubText(f.PreContext[j])
		}
		for j := range f.PostContext {
			f.PostContext[j] = ScrubText(f.PostContext[j])
		}
	}
}

// scrubRequestURL keeps only a request URL's path.
func scrubRequestURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return ScrubText(u.EscapedPath())
}

// ScrubPath replaces the home folder in a file path with ~.
func ScrubPath(s string) string {
	if s == "" {
		return s
	}
	if homeDir != "" {
		s = strings.ReplaceAll(s, homeDir, homeTilde)
	}
	s = reWSLHome.ReplaceAllString(s, homeTilde)
	s = reWinHome.ReplaceAllString(s, homeTilde)
	return reUnixHome.ReplaceAllString(s, homeTilde)
}

// ScrubText applies every text rule to s.
func ScrubText(s string) string {
	if s == "" {
		return s
	}
	if looksLikeSession(s) {
		return fmt.Sprintf("[session data removed, %d chars]", len(s))
	}
	if looksLikeDocument(s) {
		return fmt.Sprintf("[document text removed, %d chars]", len(s))
	}
	s = reURL.ReplaceAllStringFunc(s, scrubURL)
	s = reJWT.ReplaceAllString(s, redacted)
	s = reAuth.ReplaceAllString(s, "$1 "+redacted)
	s = reCookieHeader.ReplaceAllString(s, "$1$2"+redacted)
	s = reSecretKV.ReplaceAllString(s, "$1$2"+redacted)
	s = reCookieList.ReplaceAllString(s, "[cookies]")
	s = reEmail.ReplaceAllString(s, "[email]")
	s = ScrubPath(s)
	s = reCoords.ReplaceAllString(s, "[location]")
	s = reLatLng.ReplaceAllString(s, "$1$2"+redacted)
	s = rePhone.ReplaceAllString(s, "[phone]")
	s = reIPv4.ReplaceAllStringFunc(s, func(ip string) string {
		if strings.HasPrefix(ip, "127.") || ip == "0.0.0.0" {
			return ip
		}
		return "[ip]"
	})
	s = reBlob.ReplaceAllStringFunc(s, func(b string) string {
		if hasLetterAndDigit(b) {
			return redacted
		}
		return b
	})
	if len(s) > maxText {
		s = s[:maxText] + "…[truncated]"
	}
	return s
}

// scrubURL drops a URL's credentials and query string and any token-like
// path segment.
func scrubURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "[url]"
	}
	u.User = nil
	hadQuery := u.RawQuery != "" || u.ForceQuery || u.Fragment != ""
	u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", ""
	segs := strings.Split(u.EscapedPath(), "/")
	for i, seg := range segs {
		if len(seg) >= 24 && hasLetterAndDigit(seg) {
			segs[i] = redacted
		}
	}
	out := u.Scheme + "://" + u.Host + strings.Join(segs, "/")
	if hadQuery {
		out += "?" + redacted
	}
	return out
}

// looksLikeDocument reports whether s reads like a CV or a job description
// rather than an error message: long, several lines, or full of CV words.
func looksLikeDocument(s string) bool {
	if len(s) < 200 {
		return false
	}
	if strings.Count(s, "\n") >= 3 {
		return true
	}
	seen := map[string]bool{}
	for _, m := range reDocWord.FindAllString(s, -1) {
		seen[strings.ToLower(m)] = true
	}
	return len(seen) >= 2
}

// looksLikeSession reports whether s looks like a saved browser session or
// a cookie jar (JSON with cookies or local storage).
func looksLikeSession(s string) bool {
	l := strings.ToLower(s)
	if strings.Contains(l, `"cookies"`) || strings.Contains(l, `"localstorage"`) || strings.Contains(l, `"origins"`) {
		return true
	}
	return strings.Contains(l, `"domain"`) && strings.Contains(l, `"value"`)
}

func hasLetterAndDigit(s string) bool {
	var letter, digit bool
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			letter = true
		}
	}
	return letter && digit
}

// scrubMap cleans every value in m; values under a sensitive key are
// replaced whole.
func scrubMap(m map[string]any, depth int) map[string]any {
	for k, v := range m {
		if reSensitiveKey.MatchString(k) {
			m[k] = filtered
			continue
		}
		m[k] = scrubValue(v, depth+1)
	}
	return m
}

func scrubValue(v any, depth int) any {
	if depth > maxDepth {
		return filtered
	}
	switch x := v.(type) {
	case string:
		return ScrubText(x)
	case []string:
		for i := range x {
			x[i] = ScrubText(x[i])
		}
		return x
	case map[string]string:
		for k, s := range x {
			if reSensitiveKey.MatchString(k) {
				x[k] = filtered
			} else {
				x[k] = ScrubText(s)
			}
		}
		return x
	case map[string]any:
		return scrubMap(x, depth)
	case []any:
		for i := range x {
			x[i] = scrubValue(x[i], depth+1)
		}
		return x
	case nil, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return x
	default:
		// Anything else (structs, errors) is sent as scrubbed text.
		return ScrubText(fmt.Sprint(x))
	}
}
