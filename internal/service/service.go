// Package service is braveduck's one core: every operation the CLI, the REST
// API and the MCP server expose lives here exactly once, so the three faces
// can't drift apart (validation, duplicate checks, the activity feed). The
// faces only translate their input/output — flags, JSON, MCP tool calls — and
// map the errors below onto their own vocabulary (exit message, HTTP status,
// tool error).
package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/khangpworking/braveduck-cli/internal/core/apply"
	"github.com/khangpworking/braveduck-cli/internal/core/jobs"
	"github.com/khangpworking/braveduck-cli/internal/core/keyword"
	"github.com/khangpworking/braveduck-cli/internal/core/rating"
	"github.com/khangpworking/braveduck-cli/internal/core/scrape"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Errors every face maps. Wrapped errors carry the detail; test with errors.Is.
var (
	ErrNotFound  = errors.New("no such job")
	ErrInvalid   = errors.New("invalid input")
	ErrDuplicate = store.ErrDuplicateURL
	ErrConflict  = store.ErrCVConflict
)

// Stages are the board's lanes, in order (declared in core/jobs).
var Stages = jobs.Stages

// Service wraps the store with the business rules.
type Service struct {
	gmail gmailReviews
	st    *store.Store
	now   func() time.Time

	profilePath string         // see SetProfilePath / SetDataDir
	plat        *platformState // see SetDataDir
	crawl       *crawlState    // see SetCrawlers
	geo         geocoder       // see SetGeocoder
	jev         jevAsker       // see SetJev
	hosted      *HostedInfo    // see SetHosted
	jevDaily    int            // see SetJevDailyLimit
	maxJobs     int            // see SetMaxJobs
	fbw         fbReader       // see SetFBWatcher
	reg         companyFinder  // see SetCompanyRegister
	distRunning atomic.Bool    // an UpdateDistances pass is running
	coRunning   atomic.Bool    // an UpdateCompanies pass is running
	museMu      sync.Mutex     // serialize retries before lead checks
	jevMu       sync.Mutex     // makes checking and counting a Jev call one step
	syncTurn    chan struct{}  // one TopCV sync at a time (takeSyncTurn)
	paused      func() bool    // see SetSchedulerPaused
	backupWait  time.Duration  // after a failed daily backup: wait before the next try (backupIfDue)
	backupNext  time.Time      // no daily backup try before this
	cvAI        *cvAIState     // see ConfigureCVAssistFromEnv
	notifyCfgMu sync.Mutex     // serializes read-modify-write of notification settings and secrets
	notifyRunMu sync.Mutex     // serializes daily notification evaluation and dispatch

	// fetch extracts a JobPosting from a listing URL; swapped in tests so they
	// never touch the network.
	fetch func(ctx context.Context, url string) (scrape.JobPosting, bool, error)
}

// New returns a Service over st.
func New(st *store.Store) *Service {
	return &Service{st: st, now: time.Now, fetch: scrape.FetchJobPosting, syncTurn: make(chan struct{}, 1)}
}

// --- jobs ---

// ListFilter narrows ListJobs; empty fields don't filter.
type ListFilter = store.ListFilter

// ListJobs returns matching jobs, newest first; never nil.
func (s *Service) ListJobs(ctx context.Context, f ListFilter) ([]jobs.Job, error) {
	list, err := s.st.List(ctx, f)
	if list == nil {
		list = []jobs.Job{}
	}
	if words := strings.Fields(searchFold(f.Query)); len(words) > 0 {
		kept := list[:0]
		for _, j := range list {
			if matchesAll(j, words) {
				kept = append(kept, j)
			}
		}
		list = kept
	}
	maxKM := s.maxKM(ctx)
	for i := range list {
		decorate(&list[i], s.now(), maxKM)
	}
	return list, err
}

// decorate fills the fields computed on read: dealbreakers and the expiry
// clock, so every face shows the same ones. An apply window that can't still
// be open reads as nothing going on, even before the sweep clears it.
func decorate(j *jobs.Job, now time.Time, maxKM float64) {
	j.Dealbreakers = jobs.Dealbreakers(*j, now, maxKM)
	j.Clock = jobs.ClockOf(*j, now)
	j.FollowUpDue = jobs.FollowUpDue(*j, now)
	if j.ApplyState == jobs.ApplyFilling && applyStale(*j, now) {
		j.ApplyState, j.ApplyDetail = jobs.ApplyNone, ""
	}
}

// maxKM is the user's maximum commute, for the "too far" dealbreaker.
func (s *Service) maxKM(ctx context.Context) float64 {
	if l, err := s.GetLocation(ctx); err == nil && l.MaxKM > 0 {
		return l.MaxKM
	}
	return DefaultMaxKM
}

// GetJob returns one job or ErrNotFound.
func (s *Service) GetJob(ctx context.Context, id int64) (jobs.Job, error) {
	j, err := s.st.Get(ctx, id)
	if err == nil {
		decorate(&j, s.now(), s.maxKM(ctx))
	}
	return j, notFound(err)
}

// NewJob is a job described field by field (the CLI's `add`, MCP's add_job).
type NewJob struct {
	Title, Company, URL, Salary, Source, JD string
}

// AddJob stores a job described field by field, unless it's already on the
// board (see duplicates.go).
func (s *Service) AddJob(ctx context.Context, in NewJob) (jobs.Job, error) {
	if strings.TrimSpace(in.Title) == "" {
		return jobs.Job{}, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	if in.Source != "" && !s.SourceOn(ctx, in.Source) {
		return jobs.Job{}, errSourceOff(in.Source) // a tool feeding the board; a pasted link has no source
	}
	j := jobs.Job{
		Title:           strings.TrimSpace(in.Title),
		Company:         in.Company,
		URL:             strings.TrimSpace(in.URL),
		Salary:          in.Salary,
		FullJD:          in.JD,
		DiscoverySource: in.Source,
	}
	if err := s.rejectDuplicates(ctx, j); err != nil {
		return jobs.Job{}, err
	}
	return s.add(ctx, j, true)
}

// AddFromContent is the board's "Add", done without any AI: content is a link
// from a supported site (scrape.Sources), optionally followed by the job's
// text, or a pasted JD on its own. Job-site links are fetched and their
// schema.org JobPosting lifted verbatim. braveduck never opens a Facebook
// link itself: its post text is read from the paste, or, with fb-watcher
// connected (SetFBWatcher), fb-watcher reads a public group's post. Pasted text is read with line/regex
// heuristics, and fields that can't be read stay empty.
func (s *Service) AddFromContent(ctx context.Context, content string) (jobs.Job, error) {
	content = strings.TrimSpace(content)
	if len(content) < 5 {
		return jobs.Job{}, fmt.Errorf("%w: paste a job link or description", ErrInvalid)
	}
	link, text := splitLink(content)
	if link == "" {
		return s.addPasted(ctx, scrape.ParsePastedJD(content), jobs.Job{DiscoverySource: "paste"})
	}

	src, canonical, ok := scrape.SupportedLink(link)
	if !ok {
		if scrape.SourceFor(link) == "nghienai" {
			return jobs.Job{}, fmt.Errorf("%w: paste an individual Nghiên AI job link (nghien.ai/v/...) or run the Nghiên AI crawler", ErrInvalid)
		}
		return jobs.Job{}, fmt.Errorf("%w: braveduck reads links from %s — for another site, paste the job's text instead",
			ErrInvalid, scrape.SourceNames())
	}
	j := jobs.Job{URL: canonical, DiscoverySource: src.ID}
	// Check the link before the (slow) fetch; addPasted checks the rest.
	if err := s.rejectDuplicates(ctx, j); err != nil {
		return jobs.Job{}, err
	}

	var jp scrape.JobPosting
	var err error
	found := false
	if src.Fetch {
		// Best-effort: a blocked/JS-only page falls back to the pasted text,
		// or a bare-URL card. A non-public address is refused outright.
		jp, found, err = s.fetch(ctx, canonical)
		if errors.Is(err, scrape.ErrNonPublicURL) {
			return jobs.Job{}, fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}
	switch {
	case found:
	case src.ID == "facebook" && text == "" && s.fbw != nil:
		// fb-watcher reads the post (public groups only), so the user
		// needn't paste its text.
		post, err := s.readFacebookPost(ctx, canonical)
		if err != nil {
			return jobs.Job{}, err
		}
		jp = scrape.ParsePost(post.Text)
		if post.GroupName != "" {
			j.Notes = "From the Facebook group " + post.GroupName
		}
	case !src.Fetch && text == "":
		jp.Title = src.Name + " post" // a bare-link card; the text can be added later
	case !src.Fetch:
		jp = scrape.ParsePost(text)
	case text != "":
		jp = scrape.ParsePastedJD(text)
	}
	return s.addPasted(ctx, jp, j)
}

// splitLink splits content into a leading http(s) link and the text after it.
// link is "" when content doesn't start with one.
func splitLink(content string) (link, text string) {
	if !strings.HasPrefix(content, "http://") && !strings.HasPrefix(content, "https://") {
		return "", content
	}
	if i := strings.IndexFunc(content, unicode.IsSpace); i >= 0 {
		return content[:i], strings.TrimSpace(content[i:])
	}
	return content, ""
}

// addPasted fills j from jp and adds it, unless it's already on the board.
// The user picked this job themselves, so it skips the lead check.
func (s *Service) addPasted(ctx context.Context, jp scrape.JobPosting, j jobs.Job) (jobs.Job, error) {
	j.Title = jp.Title
	if j.Title == "" {
		j.Title = "Untitled listing"
	}
	j.Company = jp.Company
	j.Location = jp.Location
	j.Salary = jp.Salary
	j.Skills = strings.Join(jp.Skills, ", ")
	j.FullJD = jp.Description
	j.ContactEmail = jp.Email
	if jp.Deadline != "" {
		j.ExpiresAt = jobs.ExpirePrefix + jp.Deadline
	}
	if err := s.rejectDuplicates(ctx, j); err != nil {
		return jobs.Job{}, err
	}
	return s.add(ctx, j, false)
}

// add applies the rules every new job gets, stores it, and logs it.
func (s *Service) add(ctx context.Context, j jobs.Job, leadCheck bool) (jobs.Job, error) {
	saved, err := s.save(ctx, j, leadCheck)
	if err == nil {
		s.logEvent(ctx, "added", fmt.Sprintf("Added %q", saved.Title))
	}
	return saved, err
}

// addQuiet is add without the activity line, for bulk adds (a crawl logs one
// summary line instead of one per job).
func (s *Service) addQuiet(ctx context.Context, j jobs.Job) (jobs.Job, error) {
	return s.save(ctx, j, true)
}

// save applies the rules every new job gets and stores it. leadCheck runs the
// Jev lead check for the sources it's on for.
func (s *Service) save(ctx context.Context, j jobs.Job, leadCheck bool) (jobs.Job, error) {
	j = s.prepareJob(ctx, j, leadCheck)
	id, err := s.st.AddWithLimit(ctx, j, s.now(), s.maxJobs)
	if errors.Is(err, store.ErrJobLimit) {
		return jobs.Job{}, fmt.Errorf("%w: the board is full (%d jobs) — delete some old ones first", ErrInvalid, s.maxJobs)
	}
	if err != nil {
		return jobs.Job{}, err
	}
	return s.st.Get(ctx, id)
}

// prepareJob may call the configured lead checker. Keep it outside database transactions.
func (s *Service) prepareJob(ctx context.Context, j jobs.Job, leadCheck bool) jobs.Job {
	j.Status = jobs.StageSaved
	j.ScoreStatus = jobs.ScorePending // waiting for a rater
	if j.DiscoverySource == "" && j.URL != "" {
		j.DiscoverySource = scrape.SourceFor(j.URL)
	}
	// Read the contact email / email-vs-platform method straight off the JD.
	if jd := jobJDText(j); jd != "" {
		cls := apply.ClassifyApply(jd)
		j.ApplyMethod = string(cls.Method)
		if j.ContactEmail == "" {
			j.ContactEmail = cls.ContactEmail
		}
	}

	// Jev lead check (sources like facebook): a post that clearly isn't a
	// job goes straight to Closed with the reason — kept, never dropped.
	if leadCheck {
		if note, notJob := s.leadCheck(ctx, j); notJob {
			j.Status = jobs.StageClosed
			j.Notes = strings.TrimSpace(note + "\n" + j.Notes)
		}
	}

	return j
}

// SetMaxJobs caps the jobs on this board (a shared server's disk is
// everyone's); 0 means no cap.
func (s *Service) SetMaxJobs(n int) { s.maxJobs = n }

// Patch names the board-editable fields to change; nil leaves a field as is.
type Patch = store.JobPatch

// Edit limits, in characters: generous, but a paste can't bloat the board.
var editLimits = map[string]int{"title": 200, "company": 200, "salary": 100, "location": 300, "notes": 20000}

// UpdateJob applies p and returns the updated job. Text fields are trimmed;
// a title can't be blank.
func (s *Service) UpdateJob(ctx context.Context, id int64, p Patch) (jobs.Job, error) {
	for name, v := range map[string]**string{"title": &p.Title, "company": &p.Company, "salary": &p.Salary, "location": &p.Location, "notes": &p.Notes} {
		if *v == nil {
			continue
		}
		t := strings.TrimSpace(**v)
		if name == "title" && t == "" {
			return jobs.Job{}, fmt.Errorf("%w: title can't be blank", ErrInvalid)
		}
		if n := len([]rune(t)); n > editLimits[name] {
			return jobs.Job{}, fmt.Errorf("%w: %s is %d characters (max %d)", ErrInvalid, name, n, editLimits[name])
		}
		*v = &t
	}
	if p.Status != nil {
		st := jobs.NormalizeStage(*p.Status)
		if !jobs.ValidStage(st) {
			return jobs.Job{}, fmt.Errorf("%w: unknown stage %q (%s)", ErrInvalid, *p.Status, strings.Join(Stages, "/"))
		}
		p.Status = &st
	}
	before, err := s.GetJob(ctx, id)
	if err != nil {
		return jobs.Job{}, err
	}
	if p.Status != nil {
		p = s.lanePatch(before, *p.Status, "", p)
	}
	if err := s.st.Patch(ctx, id, p, s.now()); err != nil {
		return jobs.Job{}, notFound(err)
	}
	if p.Status != nil && *p.Status != before.Status {
		s.logEvent(ctx, "moved", fmt.Sprintf("Moved %q to %s", before.Title, *p.Status))
	}
	return s.GetJob(ctx, id)
}

// SetStatus moves a job to another lane.
func (s *Service) SetStatus(ctx context.Context, id int64, stage string) (jobs.Job, error) {
	return s.UpdateJob(ctx, id, Patch{Status: &stage})
}

// MarkFollowedUp records that the user asked the company about an
// application (by email, Zalo, a call: braveduck sends nothing). Today then
// stops asking them to, until another week passes without an answer.
func (s *Service) MarkFollowedUp(ctx context.Context, id int64) (jobs.Job, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return jobs.Job{}, err
	}
	if j.Status != jobs.StageApplied {
		return jobs.Job{}, fmt.Errorf("%w: only an application still waiting for an answer can be followed up", ErrInvalid)
	}
	at := s.now().UTC().Format(time.RFC3339)
	if err := s.st.Patch(ctx, id, Patch{FollowupSentAt: &at}, s.now()); err != nil {
		return jobs.Job{}, notFound(err)
	}
	s.logEvent(ctx, "info", fmt.Sprintf("Followed up on %q", j.Title))
	return s.GetJob(ctx, id)
}

// TogglePin flips pinned and returns the updated job.
func (s *Service) TogglePin(ctx context.Context, id int64) (jobs.Job, error) {
	return s.toggle(ctx, id, "pinned")
}

// ToggleKeep flips keep (exempt from auto-clear) and returns the updated job.
func (s *Service) ToggleKeep(ctx context.Context, id int64) (jobs.Job, error) {
	return s.toggle(ctx, id, "keep")
}

// ToggleFavorite flips the star and returns the updated job. Favorite is a
// personal shortlist only: it never changes pin, keep or stage, and none of
// those change it.
func (s *Service) ToggleFavorite(ctx context.Context, id int64) (jobs.Job, error) {
	return s.toggle(ctx, id, "favorite")
}

// Favorites returns the starred jobs (every stage), newest first, narrowed
// by query with the same accent-insensitive search as the board list. total
// is the unfiltered favorite count, so a search can say "3 of 12".
func (s *Service) Favorites(ctx context.Context, query string) (list []jobs.Job, total int, err error) {
	all, err := s.ListJobs(ctx, ListFilter{})
	if err != nil {
		return nil, 0, err
	}
	list = []jobs.Job{}
	words := strings.Fields(searchFold(query))
	for _, j := range all {
		if !j.Favorite {
			continue
		}
		total++
		if len(words) == 0 || matchesAll(j, words) {
			list = append(list, j)
		}
	}
	return list, total, nil
}

func (s *Service) toggle(ctx context.Context, id int64, flag string) (jobs.Job, error) {
	if err := s.st.Toggle(ctx, id, flag, s.now()); err != nil {
		return jobs.Job{}, notFound(err)
	}
	return s.GetJob(ctx, id)
}

// DeleteJob removes a job (and its ratings) and returns what was deleted.
func (s *Service) DeleteJob(ctx context.Context, id int64) (jobs.Job, error) {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return jobs.Job{}, err
	}
	if err := s.st.Delete(ctx, id); err != nil {
		return jobs.Job{}, notFound(err)
	}
	s.removeJobFiles(id)
	s.logEvent(ctx, "removed", fmt.Sprintf("Removed %q", j.Title))
	return j, nil
}

// removeJobFiles deletes a deleted job's tailored CVs (cvs/job-<id>-v<n>.md
// and the PDFs made from them). Best effort: the job is gone either way.
func (s *Service) removeJobFiles(id int64) {
	if s.profilePath == "" {
		return
	}
	dir := filepath.Join(filepath.Dir(s.profilePath), "cvs")
	files, _ := filepath.Glob(filepath.Join(dir, fmt.Sprintf("job-%d-v*", id)))
	for _, f := range files {
		_ = os.Remove(f)
	}
}

// --- config, keywords, status feeds ---

// Stats computes the funnel over every job.
func (s *Service) Stats(ctx context.Context) (Stats, error) {
	all, err := s.st.List(ctx, store.ListFilter{})
	if err != nil {
		return Stats{}, err
	}
	st := Stats{Total: len(all), ByStage: map[string]int{}}
	for _, stage := range Stages {
		st.ByStage[stage] = 0
	}
	for _, j := range all {
		st.ByStage[j.Status]++
	}
	sr := jobs.SuccessRateOf(all, s.now())
	st.Resolved, st.Interviews, st.Pending, st.InterviewRate = sr.Resolved, sr.Interviews, sr.Pending, sr.Rate
	st.Morale = jobs.MoraleMessage(sr).Line
	return st, nil
}

// RatingConfig returns the A/B rater config (normalized, never blocked).
func (s *Service) RatingConfig(ctx context.Context) (rating.Config, error) {
	return s.st.GetRatingConfig(ctx)
}

// SetRatingConfig validates strictly and saves. Picking Jev or Clef as the
// default rater also switches the rating model to it (R-RAT09), so the badge
// and the model that rates agree on every face.
func (s *Service) SetRatingConfig(ctx context.Context, c rating.Config) (rating.Config, error) {
	if err := c.Validate(); err != nil {
		return rating.Config{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if d := c.DefaultModel; IsDecisionModel(d) && d != s.decisionModel(ctx) {
		if err := s.useDecisionModel(ctx, d); err != nil {
			return rating.Config{}, err
		}
	}
	return s.st.SetRatingConfig(ctx, c)
}

// Keywords returns every crawler keyword list.
func (s *Service) Keywords(ctx context.Context) (keyword.Sets, error) {
	return s.st.AllKeywords(ctx)
}

// SetKeywords replaces the named keyword lists (lists not mentioned are left
// alone) and returns every list afterwards.
// Keyword list limits: every search term is one request per crawl, and a
// crawl holds its site's turn (shared by every user on a shared server).
const (
	MaxTermsPerList = 200
	MaxTermChars    = 100
)

func (s *Service) SetKeywords(ctx context.Context, sets keyword.Sets) (keyword.Sets, error) {
	for key, terms := range sets {
		if _, ok := keyword.ListByKey(key); !ok {
			return nil, fmt.Errorf("%w: unknown keyword list %q (lists: %s)", ErrInvalid, key, strings.Join(keyword.Keys(), ", "))
		}
		if len(terms) > MaxTermsPerList {
			return nil, fmt.Errorf("%w: %s has %d terms; at most %d", ErrInvalid, key, len(terms), MaxTermsPerList)
		}
		for _, t := range terms {
			if len([]rune(t)) > MaxTermChars {
				return nil, fmt.Errorf("%w: %q is over %d characters", ErrInvalid, t, MaxTermChars)
			}
		}
	}
	for key, want := range sets {
		have, err := s.st.ListKeywords(ctx, key)
		if err != nil {
			return nil, err
		}
		keep := map[string]bool{}
		var add []string
		for _, t := range want {
			if t = strings.TrimSpace(t); t != "" && !keep[t] {
				keep[t] = true
				add = append(add, t)
			}
		}
		var drop []string
		for _, t := range have {
			if !keep[t] {
				drop = append(drop, t)
			}
		}
		if len(drop) > 0 {
			if _, err := s.st.RemoveKeywords(ctx, key, drop); err != nil {
				return nil, err
			}
		}
		if len(add) > 0 {
			if _, err := s.st.AddKeywords(ctx, key, add); err != nil {
				return nil, err
			}
		}
	}
	return s.Keywords(ctx)
}

// CrawlStatus reports per-source crawl health and today's find count.
func (s *Service) CrawlStatus(ctx context.Context) (store.CrawlStatusView, error) {
	now := s.now()
	var muse *store.CrawlSource
	if s.MuseOnly() {
		row, err := s.museCrawlHealth(ctx, now)
		if err != nil {
			return store.CrawlStatusView{}, err
		}
		muse = &row
	}
	builtin := s.builtinSources()
	v, err := s.st.CrawlStatusWithMuse(ctx, now, builtin, muse)
	noTerms := s.noSearchTerms(ctx)
	for i, src := range v.Sources {
		v.Sources[i].Task = isTaskSource(src.Name)
		switch _, ok := builtin[src.Name]; {
		case !s.SourceOn(ctx, src.Name):
			v.Sources[i].Healthy = true // turned off on the board: its silence is expected
		case ok && src.LastError == "" && s.skipReason(ctx, src.Name, noTerms) != "":
			// Skipped on purpose (R-CRW05): going quiet isn't a failure,
			// but a failed last run still shows.
			v.Sources[i].Healthy = true
		}
	}
	return v, err
}

// crawlSourceRE is what a source name may look like: the board shows it and
// jobs carry it as discovery_source, so keep it a plain id.
var crawlSourceRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// ReportCrawl records one run of an external crawler (fb-watcher, …) so the
// board's crawl panel shows it and flags it when it fails or goes quiet. A
// failure that follows a success is also put in the activity feed, once.
func (s *Service) ReportCrawl(ctx context.Context, source string, ok bool, reason string) error {
	source = strings.ToLower(strings.TrimSpace(source))
	if !crawlSourceRE.MatchString(source) {
		return fmt.Errorf("%w: source %q: use lowercase letters, digits, - or _", ErrInvalid, source)
	}
	reason = strings.TrimSpace(reason)
	if !ok && reason == "" {
		reason = "failed (no reason given)" // a failure must read as one (R-CRW08)
	}
	if len(reason) > 300 {
		reason = reason[:300]
	}
	wasFailing := false
	if v, err := s.st.CrawlStatus(ctx, s.now(), nil); err == nil {
		for _, src := range v.Sources {
			if src.Name == source && src.LastError != "" {
				wasFailing = true
			}
		}
	}
	if err := s.st.RecordCrawlRun(ctx, source, ok, reason, s.now()); err != nil {
		return err
	}
	if !ok && !wasFailing {
		msg := fmt.Sprintf("%s crawl failed", source)
		if reason != "" {
			msg += ": " + reason
		}
		s.logEvent(ctx, "error", msg)
	}
	return nil
}

// Activity returns the newest activity-feed events.
func (s *Service) Activity(ctx context.Context, limit int) ([]store.Event, error) {
	return s.st.RecentEvents(ctx, limit)
}

// --- helpers ---

// notFound maps the store's not-found to ErrNotFound; other errors pass.
func notFound(err error) error {
	if store.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}

// logEvent records an activity-feed entry best-effort: a logging failure must
// never fail the mutation that triggered it. A cancelled context is ignored
// too, so a client hanging up mid-request doesn't lose the log line.
func (s *Service) logEvent(ctx context.Context, typ, message string) {
	_ = s.st.LogEvent(context.WithoutCancel(ctx), typ, message, s.now())
}

// matchesAll: every search word appears in the job's title, company,
// location, skills, salary, notes or source — the board's search box rule.
func matchesAll(j jobs.Job, words []string) bool {
	hay := searchFold(strings.Join([]string{j.Title, j.Company, j.Location, j.Skills, j.Salary, j.Notes, j.DiscoverySource, j.ImageText}, " "))
	for _, w := range words {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// searchFold lowercases and drops Vietnamese accents, so "ky su" finds
// "Kỹ sư" and "da nang" finds "Đà Nẵng".
func searchFold(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if r == 'đ' || r == 'Đ' {
			r = 'd'
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
