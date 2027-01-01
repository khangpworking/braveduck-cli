package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/core/keyword"
	"github.com/khangpworking/braveduck-cli/internal/core/scrape"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Facebook groups: the user pastes a group's link to follow it. braveduck
// never opens Facebook itself; a scanner (fb-watcher) reads the groups and
// reports each one's name and whether it's public, then hands over its new
// posts. Only a public group's posts become jobs: anyone may read those,
// while a private group's posts are for its members, and braveduck can't
// tell who is one. Each user's own search terms and filters pick the posts.

// FBGroup is a followed group, as the board shows it.
type FBGroup = store.FBGroup

// Group visibility, as the scanner reports it. A followed group starts in
// FBChecking (the column's default) and leaves it on the first report;
// SetGroupStatus is the one writer after that. The board's union type
// (store.FBGroup's tstype) is tied to FBVisibilities by a test.
const (
	FBChecking    = "checking"
	FBPublic      = "public"
	FBPrivate     = "private"
	FBUnavailable = "unavailable" // gone, renamed, or the scanner couldn't read it
)

// FBVisibilities are every visibility, FBChecking first.
var FBVisibilities = []string{FBChecking, FBPublic, FBPrivate, FBUnavailable}

// fbReported reports whether v is a visibility the scanner may report
// (anything but FBChecking).
func fbReported(v string) bool {
	return v == FBPublic || v == FBPrivate || v == FBUnavailable
}

// MaxFBGroups caps the groups one board follows (every group is a scan).
const MaxFBGroups = 30

// GroupPost is one post the scanner read from a group.
type GroupPost struct {
	URL  string `json:"url"`  // its permalink
	Text string `json:"text"` // the post's text
	// Images are the post's picture URLs, optional: a scanner that doesn't
	// send them (every older client) behaves exactly as before. Only
	// public-group posts reach here, and only fbcdn URLs are accepted
	// (ValidatePostingImages); braveduck never fetches them itself.
	Images []string `json:"images,omitempty"`
	// ImageText is the scanner's transcription of the post's images
	// (machine-read). Optional and omitempty: a scanner that doesn't
	// send it behaves exactly as before, and legacy batch digests stay
	// byte-identical. The server never fetches the images itself.
	ImageText string `json:"image_text,omitempty"`
}

// MaxImageTextBytes bounds one post's transcribed image text, the same
// bound as the caption.
const MaxImageTextBytes = 20_000

// ValidateImageText checks scanner-transcribed image text: bounded,
// valid UTF-8, and only alongside the images it came from. It returns
// the text with outer whitespace trimmed; accents and line breaks are
// preserved exactly.
func ValidateImageText(imageText string, images []string) (string, error) {
	text := strings.TrimSpace(imageText)
	if text == "" {
		return "", nil
	}
	if len(images) == 0 {
		return "", fmt.Errorf("image_text requires images")
	}
	if len(text) > MaxImageTextBytes || !utf8.ValidString(text) {
		return "", fmt.Errorf("image_text must be at most %d UTF-8 bytes", MaxImageTextBytes)
	}
	return text, nil
}

// MaxPostingImages caps the pictures kept for one posting.
const MaxPostingImages = 10

// ValidatePostingImages checks scanner-supplied image URLs against a tight
// allowlist and returns them deduplicated, order kept. Only https URLs on
// Facebook's image CDN (*.fbcdn.net) pass: no arbitrary hosts, no userinfo,
// no non-standard ports, bounded length and count. The server never
// fetches these URLs, so this is about what the board will render, not SSRF
// into braveduck — a hostile URL must not become an <img> on the board.
func ValidatePostingImages(images []string) ([]string, error) {
	if len(images) > MaxPostingImages {
		return nil, fmt.Errorf("at most %d images per posting", MaxPostingImages)
	}
	out := make([]string, 0, len(images))
	seen := make(map[string]bool, len(images))
	for _, raw := range images {
		u := strings.TrimSpace(raw)
		parsed, err := url.Parse(u)
		if err != nil {
			return nil, fmt.Errorf("invalid posting image URL")
		}
		host := strings.ToLower(parsed.Hostname())
		if parsed.Scheme != "https" || parsed.User != nil ||
			(parsed.Port() != "" && parsed.Port() != "443") ||
			!strings.HasSuffix(host, ".fbcdn.net") || parsed.Path == "" || parsed.Path == "/" ||
			len(u) > 2048 || strings.ContainsAny(u, " \t\r\n") {
			return nil, fmt.Errorf("image URL is not an https fbcdn.net URL")
		}
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out, nil
}

// FollowGroup follows the Facebook group at link. added is false when it was
// followed already.
func (s *Service) FollowGroup(ctx context.Context, link string) (g FBGroup, added bool, err error) {
	key, url, ok := scrape.FacebookGroup(link)
	if !ok {
		return FBGroup{}, false, fmt.Errorf("%w: that isn't a link to a Facebook group (facebook.com/groups/…)", ErrInvalid)
	}
	all, err := s.st.FBGroups(ctx)
	if err != nil {
		return FBGroup{}, false, err
	}
	if len(all) >= MaxFBGroups {
		return FBGroup{}, false, fmt.Errorf("%w: you follow %d groups already — unfollow one first", ErrInvalid, len(all))
	}
	if added, err = s.st.AddFBGroup(ctx, key, url, s.now()); err != nil {
		return FBGroup{}, false, err
	}
	g, _, err = s.st.FBGroup(ctx, key)
	if added {
		s.logEvent(ctx, "added", "Following the Facebook group "+url)
		s.checkGroupSoon(key, url)
	}
	return g, added, err
}

// PauseGroup turns a followed group off (paused) or back on: while it's off
// the scanner doesn't read it for this board and its posts aren't taken.
func (s *Service) PauseGroup(ctx context.Context, key string, paused bool) (FBGroup, error) {
	key = strings.ToLower(key)
	updated, err := s.st.SetFBGroupPaused(ctx, key, paused)
	if err != nil {
		return FBGroup{}, err
	}
	if updated && !paused && s.museConfigured() {
		// Reactivation forces the next scan to be a full one.
		if raw, ok, err := s.st.Setting(ctx, museSummaryPrefix+key); err == nil && ok {
			var sum museGroupSummary
			if json.Unmarshal([]byte(raw), &sum) == nil && !sum.ForceFull {
				sum.ForceFull = true
				if b, err := json.Marshal(sum); err == nil {
					_ = s.st.SetSetting(ctx, museSummaryPrefix+key, string(b))
				}
			}
		}
	}
	if !updated {
		return FBGroup{}, fmt.Errorf("%w: not following that group", ErrNotFound)
	}
	g, _, err := s.st.FBGroup(ctx, key)
	return g, err
}

// FBGroups lists the followed groups. On the configured owner's board each
// group also carries its Muse scan status; other boards (and the legacy
// scanner paths) see the plain list, with no Muse health coupled in.
func (s *Service) FBGroups(ctx context.Context) ([]FBGroup, error) {
	groups, err := s.st.FBGroups(ctx)
	if err != nil || !s.museConfigured() {
		return groups, err
	}
	minutes, err := s.museMinutes(ctx)
	if err != nil {
		return groups, nil // status is best-effort; the list itself must load
	}
	_, sourceOn, err := s.museSource(ctx)
	if err != nil {
		return groups, nil
	}
	sets, err := s.st.AllKeywords(ctx)
	if err != nil {
		return groups, nil
	}
	enabled := sourceOn && minutes > 0 && len(facebookTerms(sets)) > 0
	now := s.now()
	for i := range groups {
		if groups[i].Visibility == FBPublic && !s.musePublic(groups[i], now) {
			groups[i].Visibility = FBChecking
		}
		state, err := s.museState(ctx, groups[i].Key, MuseGroup)
		if err != nil {
			continue
		}
		groups[i].Muse = museStatusFor(groups[i], state, now, minutes, enabled && groups[i].Visibility == FBPublic)
	}
	return groups, nil
}

// UnfollowGroup stops following a group (its jobs stay on the board).
func (s *Service) UnfollowGroup(ctx context.Context, key string) error {
	deleted, err := s.st.DeleteFBGroup(ctx, strings.ToLower(key))
	if err == nil && !deleted {
		err = fmt.Errorf("%w: not following that group", ErrNotFound)
	}
	if err == nil {
		s.logEvent(ctx, "info", "Stopped following a Facebook group")
	}
	return err
}

// SetGroupStatus records what the scanner found about a followed group.
// updated is false when this board doesn't follow it.
func (s *Service) SetGroupStatus(ctx context.Context, key, name, visibility, note string) (updated bool, err error) {
	if !fbReported(visibility) {
		return false, fmt.Errorf("%w: visibility %q", ErrInvalid, visibility)
	}
	g, ok, err := s.st.FBGroup(ctx, key)
	if err != nil || !ok {
		return false, err
	}
	if len([]rune(name)) > 200 {
		name = string([]rune(name)[:200])
	}
	if len([]rune(note)) > 300 {
		note = string([]rune(note)[:300])
	}
	if err := s.st.SetFBGroupStatus(ctx, key, name, visibility, note, s.now()); err != nil {
		return false, err
	}
	// Every turn into private is told (R-CRW12), not only the first.
	if g.Visibility != visibility && visibility == FBPrivate {
		s.logEvent(ctx, "info", fmt.Sprintf("%s is a private group: only its members can see its posts, so paste the ones you want", nonEmpty(name, g.URL)))
	}
	return true, nil
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ErrGroupNotPublic means posts were offered for a group this board doesn't
// know to be public.
var ErrGroupNotPublic = errors.New("not a followed public group")

// MaxGroupPosts caps the posts taken from one group in one hand-over.
const MaxGroupPosts = 200

// IngestGroupPosts adds the posts from a followed public group that match
// the user's search terms and filters; the rest are skipped, as are posts
// already on the board.
func (s *Service) IngestGroupPosts(ctx context.Context, key string, posts []GroupPost) (added int, err error) {
	g, ok, err := s.st.FBGroup(ctx, key)
	if err != nil {
		return 0, err
	}
	if !ok || g.Visibility != FBPublic {
		return 0, ErrGroupNotPublic
	}
	if g.Paused || !s.SourceOn(ctx, "facebook") {
		return 0, nil // turned off: its posts don't come onto the board
	}
	sets, err := s.st.AllKeywords(ctx)
	if err != nil {
		return 0, err
	}
	terms := facebookTerms(sets)
	if len(terms) == 0 {
		return 0, nil // nothing to look for yet
	}
	board, err := s.loadDupIndex(ctx)
	if err != nil {
		return 0, err
	}
	if len(posts) > MaxGroupPosts {
		posts = posts[:MaxGroupPosts]
	}
	for _, p := range posts {
		j, reason := facebookJob(g, sets, terms, p)
		if reason != "" {
			continue
		}
		if len(board.find(j)) > 0 {
			continue
		}
		saved, err := s.addQuiet(ctx, j)
		if err != nil {
			if errors.Is(err, ErrInvalid) { // e.g. the board is full: stop, don't drop silently
				return added, err
			}
			continue
		}
		board.add(saved)
		added++
	}
	if added > 0 {
		s.logEvent(ctx, "added", fmt.Sprintf("%s: %d new job post(s)", nonEmpty(g.Name, "Facebook group"), added))
	}
	return added, nil
}

// maxPostChars caps one post's text.
const maxPostChars = 20_000

func facebookTerms(sets keyword.Sets) []string {
	var terms []string
	for _, t := range sets["search_queries"] {
		if t = strings.TrimSpace(searchFold(t)); t != "" {
			terms = append(terms, t)
		}
	}
	return terms
}

// facebookJob returns the first rejection category, or an empty string for a match.
// Keep matched terms and free text out of diagnostic data.
func facebookJob(g FBGroup, sets keyword.Sets, terms []string, p GroupPost) (jobs.Job, string) {
	src, link, ok := scrape.SupportedLink(p.URL)
	text := strings.TrimSpace(p.Text)
	images, err := ValidatePostingImages(p.Images)
	if err != nil {
		return jobs.Job{}, "invalid_post"
	}
	imageText, err := ValidateImageText(p.ImageText, images)
	if err != nil {
		return jobs.Job{}, "invalid_post"
	}
	// An image-only post (empty caption) is submittable when its images
	// carry transcribed text; OCR absence behaves exactly as before.
	if !ok || src.ID != "facebook" || (text == "" && imageText == "") {
		return jobs.Job{}, "invalid_post"
	}
	if len(text) > maxPostChars {
		text = text[:maxPostChars]
	}
	hay := searchFold(text + "\n" + imageText)
	matched := false
	for _, t := range terms {
		if strings.Contains(hay, t) {
			matched = true
			break
		}
	}
	if !matched {
		return jobs.Job{}, "no_search_match"
	}
	jp := scrape.ParsePost(text)
	if jp.Title == "" && imageText != "" {
		// Title/company parsing prefers the caption; an image-only post
		// parses them from the transcribed text instead.
		fromImages := scrape.ParsePost(imageText)
		jp.Title = fromImages.Title
		if jp.Company == "" {
			jp.Company = fromImages.Company
		}
		if jp.Location == "" {
			jp.Location = fromImages.Location
		}
		if jp.Salary == "" {
			jp.Salary = fromImages.Salary
		}
	}
	decision := keyword.Filter(keyword.Job{Title: jp.Title, Description: text + "\n" + imageText, Company: jp.Company}, sets)
	if !decision.Keep {
		return jobs.Job{}, decision.List
	}
	j := jobs.Job{
		Title: nonEmpty(jp.Title, "Facebook post"), Company: jp.Company, Location: jp.Location,
		Salary: jp.Salary, URL: link, FullJD: text, DiscoverySource: "facebook",
		Notes: "From the Facebook group " + nonEmpty(g.Name, g.URL), Images: images, ImageText: imageText,
	}
	return j, ""
}
