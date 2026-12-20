package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/khangpworking/braveduck-cli/internal/core/cvassist"
	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
)

// AI Tailor CV service (R-DOC06 narrow exception, approved 2026-12-20).
// Off by default: BRAVEDUCK_CV_AI_ENABLED must be exactly "1" and a key
// alone never enables it. Hosted pilot access is owner-only
// (OnOwnComputer). Generation never mutates a CV, creates a version,
// changes a job or sends email; accepted edits go through the ordinary
// draft autosave and Save version paths.

const (
	cvAIDailyLimit   = 20
	cvAIPreviewTTL   = 5 * time.Minute
	cvAIMaxPreviews  = 32
	cvAICallsKey     = "cv_ai_calls"
	cvAIPromptVerKey = "cv_ai_prompt_version"
)

// globalCVAI bounds concurrent generations across boards on one server.
var globalCVAI = make(chan struct{}, 2)

// AIError is a localized-code failure the API maps to a status. Codes:
// disabled, forbidden, stale, oversized, budget, busy, rejected,
// unavailable, timeout, invalid.
type AIError struct {
	Code   string
	Status int
	Msg    string
}

func (e *AIError) Error() string { return e.Msg }

func aiErr(code string, status int, format string, args ...any) *AIError {
	return &AIError{Code: code, Status: status, Msg: fmt.Sprintf(format, args...)}
}

type cvAIState struct {
	mu         sync.Mutex
	enabled    bool
	model      string
	provider   cvassist.Provider
	dailyCap   int
	previews   map[string]*cvAIPreview
	reviews    [cvAIMaxPreviews]cvAIReview
	nextReview int
	running    chan struct{} // one active generation per board
	quotaMu    sync.Mutex
	callCount  int // dispatched, for tests/diagnostics; no text stored
}

// Successful reviews retain only scope and comparisons, never CV or JD text.
// Per-board ring bounds memory independently of pending single-use previews.
type cvAIReview struct {
	id             string
	scope          cvassist.Scope
	jobID          int64
	source         string
	revision       int64
	currentVersion int
	docFingerprint string
	jdFingerprint  string
}

type cvAIPreview struct {
	cvAIReview
	expires          time.Time
	action           cvassist.Action
	language         cvassist.Language
	model            string
	selection        []string
	bulletTarget     *cvassist.TargetBinding
	itemsFingerprint string
}

// ConfigureCVAssistFromEnv reads the operator configuration. Missing
// configuration is a calm unavailable state, never a startup failure.
// Call only for eligible services (local, or the hosted owner).
func (s *Service) ConfigureCVAssistFromEnv() {
	st := &cvAIState{
		model:    cvassist.DefaultModel,
		dailyCap: cvAIDailyLimit,
		previews: map[string]*cvAIPreview{},
		running:  make(chan struct{}, 1),
	}
	if m := strings.TrimSpace(os.Getenv("BRAVEDUCK_CV_AI_MODEL")); m != "" {
		st.model = m
	}
	if os.Getenv("BRAVEDUCK_CV_AI_ENABLED") == "1" && cvassist.AllowedModels[st.model] {
		if key := os.Getenv("CLIPROXY_API_KEY"); key != "" {
			st.enabled = true
			st.provider = &cvassist.CLIProxyProvider{APIKey: key}
		}
	}
	s.cvAI = st
}

// SetCVAssistProvider injects a provider (tests use the fake by
// default; a key in the shell never enables tests).
func (s *Service) SetCVAssistProvider(p cvassist.Provider, model string) {
	if model == "" {
		model = cvassist.DefaultModel
	}
	s.cvAI = &cvAIState{
		enabled: p != nil, model: model, provider: p,
		dailyCap: cvAIDailyLimit, previews: map[string]*cvAIPreview{},
		running: make(chan struct{}, 1),
	}
}

// SetCVAssistDailyCap overrides the daily dispatched-request cap (tests).
func (s *Service) SetCVAssistDailyCap(n int) {
	if s.cvAI != nil {
		s.cvAI.dailyCap = n
	}
}

func (s *Service) cvAIStateOrDefault() *cvAIState {
	if s.cvAI == nil {
		s.cvAI = &cvAIState{model: cvassist.DefaultModel, dailyCap: cvAIDailyLimit,
			previews: map[string]*cvAIPreview{}, running: make(chan struct{}, 1)}
	}
	return s.cvAI
}

// CVAssistCapabilities is the local configuration/eligibility reply.
// No provider call, no secret, no model catalog.
type CVAssistCapabilities struct {
	Enabled    bool     `json:"enabled"`
	Eligible   bool     `json:"eligible"`
	Model      string   `json:"model,omitempty"`
	Actions    []string `json:"actions"`
	DailyLimit int      `json:"daily_limit"`
	Remaining  int      `json:"remaining"`
	ResetAt    string   `json:"reset_at"`
	ReasonCode string   `json:"reason_code,omitempty"`
}

func (s *Service) CVAssistCapabilities(ctx context.Context) (CVAssistCapabilities, error) {
	st := s.cvAIStateOrDefault()
	remaining, reset, err := s.cvAIRemaining(ctx)
	if err != nil {
		return CVAssistCapabilities{}, err
	}
	caps := CVAssistCapabilities{
		Eligible: s.OnOwnComputer(), DailyLimit: st.dailyCap,
		Remaining: remaining, ResetAt: reset.Format(time.RFC3339),
		Actions: []string{},
	}
	switch {
	case !caps.Eligible:
		caps.ReasonCode = "forbidden"
	case !st.enabled:
		caps.ReasonCode = "disabled"
	default:
		caps.Enabled = true
		caps.Model = st.model
		caps.Actions = []string{"tailor", "review", "improve_bullet"}
	}
	return caps, nil
}

func (s *Service) requireCVAI() (*cvAIState, error) {
	if !s.OnOwnComputer() {
		return nil, aiErr("forbidden", 403, "AI Tailor CV is owner-only in this pilot; your existing tools are unchanged")
	}
	st := s.cvAIStateOrDefault()
	if !st.enabled || st.provider == nil {
		return nil, aiErr("disabled", 503, "AI Tailor CV is not enabled on this board; Ask your AI and local checks still work")
	}
	return st, nil
}

// quotaDay is the pilot quota date: midnight Asia/Ho_Chi_Minh reset.
func quotaDay(now time.Time) (string, time.Time) {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		loc = time.FixedZone("Asia/Ho_Chi_Minh", 7*3600)
	}
	local := now.In(loc)
	reset := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, loc)
	return local.Format("2006-01-02"), reset
}

func (s *Service) cvAIRemaining(ctx context.Context) (int, time.Time, error) {
	st := s.cvAIStateOrDefault()
	day, reset := quotaDay(s.now())
	used := 0
	if v, ok, err := s.st.Setting(ctx, cvAICallsKey); err != nil {
		return 0, reset, err
	} else if date, n, found := strings.Cut(v, " "); ok && found && date == day {
		used, _ = strconv.Atoi(n)
	}
	remaining := st.dailyCap - used
	if remaining < 0 {
		remaining = 0
	}
	return remaining, reset, nil
}

// chargeCVAI counts one dispatched request. Called once at dispatch,
// including provider timeouts; never for preview, invalid input,
// cancellation before dispatch, duplicates or disabled requests. Only
// the date and count are stored, never CV/job/output text.
func (s *Service) chargeCVAI(ctx context.Context) error {
	st := s.cvAIStateOrDefault()
	st.quotaMu.Lock()
	defer st.quotaMu.Unlock()
	remaining, reset, err := s.cvAIRemaining(ctx)
	if err != nil {
		return err
	}
	if remaining <= 0 {
		return aiErr("budget", 429, "today's AI Tailor CV budget is used up; it resets at %s", reset.Format(time.RFC3339))
	}
	day, _ := quotaDay(s.now())
	used := st.dailyCap - remaining
	if err := s.st.SetSetting(ctx, cvAICallsKey, fmt.Sprintf("%s %d", day, used+1)); err != nil {
		return err
	}
	st.callCount++
	return nil
}

// CVAssistPreviewRequest is the typed preview input. Document is the
// editor snapshot for comparison only; it stops at the board API and
// only the approved projection can enter the provider request.
type CVAssistPreviewRequest struct {
	Action       string                  `json:"action"`
	Language     string                  `json:"language"`
	Source       string                  `json:"source"`
	Document     cvdoc.Document          `json:"document"`
	Revision     int64                   `json:"revision"`
	Version      int                     `json:"version"`
	Selection    []string                `json:"selection"`
	BulletTarget *cvassist.TargetBinding `json:"bullet_target,omitempty"`
}

// CVAssistPreview is the exact outgoing evidence for user review.
type CVAssistPreview struct {
	PreviewID      string                  `json:"preview_id,omitempty"`
	ExpiresAt      string                  `json:"expires_at,omitempty"`
	Model          string                  `json:"model"`
	Language       string                  `json:"language"`
	Action         string                  `json:"action"`
	Items          []cvassist.EvidenceItem `json:"items"`
	Exclusions     []string                `json:"exclusions"`
	CVCodePoints   int                     `json:"cv_code_points"`
	JDCodePoints   int                     `json:"jd_code_points"`
	Oversized      bool                    `json:"oversized"`
	Remaining      int                     `json:"remaining"`
	Revision       int64                   `json:"revision"`
	CurrentVersion int                     `json:"current_version"`
	Fingerprint    string                  `json:"content_fingerprint"`
}

// resolveCVAssistDoc resolves the server-side document for a scope and
// verifies the submitted snapshot/revision against it. Previewing an
// untouched seed creates no draft.
func (s *Service) resolveCVAssistDoc(ctx context.Context, scope cvassist.Scope, jobID int64, req CVAssistPreviewRequest) (CVDocState, string, error) {
	state, jd, err := s.readCVAssistDoc(ctx, scope, jobID, req.Source)
	if err != nil {
		return state, "", err
	}
	submitted := req.Document
	submitted.Normalize()
	if err := submitted.Validate(); err != nil {
		return state, "", aiErr("invalid", 400, "the CV document is not valid: %v", err)
	}
	if cvassist.DocumentFingerprint(submitted) != cvassist.DocumentFingerprint(state.Document) {
		return state, "", aiErr("stale", 409, "the CV changed since it was loaded; review the current content and try again")
	}
	if state.Exists && req.Revision != state.Revision {
		return state, "", aiErr("stale", 409, "the draft revision changed; review the current content and try again")
	}
	if !state.Exists && req.Revision != 0 {
		return state, "", aiErr("stale", 409, "this draft was saved elsewhere; review the current content and try again")
	}
	return state, jd, nil
}

func (s *Service) readCVAssistDoc(ctx context.Context, scope cvassist.Scope, jobID int64, source string) (CVDocState, string, error) {
	var state CVDocState
	var jd string
	var err error
	if scope == cvassist.ScopeMaster {
		state, err = s.MasterCV(ctx)
		if err != nil {
			return state, "", err
		}
		if source == "blank" && !state.Exists {
			state.Document = cvdoc.Blank()
		}
	} else {
		j, jerr := s.GetJob(ctx, jobID)
		if jerr != nil {
			return state, "", jerr
		}
		jd = j.FullJD
		if jd == "" {
			jd = j.Summary
		}

		if source == "job_draft" {
			source = "master"
		}
		state, err = s.JobCVDraft(ctx, jobID, source)
		if err != nil {
			return state, "", err
		}
	}
	return state, jd, nil
}

func (s *Service) freshCVAssistInputs(ctx context.Context, ref cvAIReview) (CVDocState, string, error) {
	state, jd, err := s.readCVAssistDoc(ctx, ref.scope, ref.jobID, ref.source)
	if err != nil {
		return state, "", err
	}
	if state.Revision != ref.revision || state.CurrentVersion != ref.currentVersion ||
		cvassist.DocumentFingerprint(state.Document) != ref.docFingerprint ||
		cvassist.Fingerprint(jd) != ref.jdFingerprint {
		return state, "", aiErr("stale", 409, "the CV or job changed after preview; preview again")
	}
	return state, jd, nil
}

// CVAssistCheckReview re-reads the inputs on Apply without another generation,
// a quota charge, a draft write or a reusable dispatch token.
func (s *Service) CVAssistCheckReview(ctx context.Context, jobID int64, reviewID string) error {
	st, err := s.requireCVAI()
	if err != nil {
		return err
	}
	var ref cvAIReview
	st.mu.Lock()
	for _, r := range st.reviews {
		if r.id == reviewID && r.jobID == jobID {
			ref = r
			break
		}
	}
	st.mu.Unlock()
	if ref.id == "" {
		return aiErr("stale", 409, "this review is no longer available; preview again")
	}
	_, _, err = s.freshCVAssistInputs(ctx, ref)
	return err
}

// CVAssistPreviewFor builds a preview for job scope (jobID > 0) or
// master scope (jobID == 0). No provider call.
func (s *Service) CVAssistPreviewFor(ctx context.Context, jobID int64, req CVAssistPreviewRequest) (CVAssistPreview, error) {
	st, err := s.requireCVAI()
	if err != nil {
		return CVAssistPreview{}, err
	}
	scope := cvassist.ScopeJob
	if jobID == 0 {
		scope = cvassist.ScopeMaster
	}
	source := cvassist.Source(req.Source)
	if req.Source == "current" {
		source = cvassist.SourceCurrentVersion
	}
	if req.Source == "job_draft" {
		source = cvassist.SourceJobDraft
	}
	in := cvassist.PreviewInput{
		Action: cvassist.Action(req.Action), Language: cvassist.Language(req.Language),
		Scope: scope, Source: source, JobID: jobID, Revision: req.Revision,
		Version: req.Version, ContentFingerprint: cvassist.DocumentFingerprint(req.Document),
		Selection: req.Selection, BulletTarget: req.BulletTarget,
	}
	if err := cvassist.ValidatePreviewInput(in); err != nil {
		return CVAssistPreview{}, aiErr("invalid", 400, "%v", err)
	}
	state, jd, err := s.resolveCVAssistDoc(ctx, scope, jobID, req)
	if err != nil {
		return CVAssistPreview{}, err
	}
	if scope == cvassist.ScopeJob && req.Action == "tailor" && strings.TrimSpace(jd) == "" {
		return CVAssistPreview{}, aiErr("invalid", 400, "this job has no description saved; add one or use Review CV")
	}
	proj, err := cvassist.Project(cvassist.ProjectInput{
		Doc: state.Document, JD: jd, Action: in.Action,
		Selection: req.Selection, BulletTarget: req.BulletTarget,
	})
	if err != nil {
		return CVAssistPreview{}, aiErr("invalid", 400, "%v", err)
	}
	remaining, _, err := s.cvAIRemaining(ctx)
	if err != nil {
		return CVAssistPreview{}, err
	}
	out := CVAssistPreview{
		Model: st.model, Language: req.Language, Action: req.Action,
		Items: proj.Items, Exclusions: proj.Exclusions,
		CVCodePoints: proj.CVCodePoints, JDCodePoints: proj.JDCodePoints,
		Oversized: proj.Oversized, Remaining: remaining,
		Revision: state.Revision, CurrentVersion: state.CurrentVersion,
		Fingerprint: cvassist.DocumentFingerprint(state.Document),
	}
	if proj.Oversized {
		// No usable preview ID: narrow the selection and preview again.
		// Input is never silently truncated.
		return out, nil
	}
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return CVAssistPreview{}, err
	}
	id := hex.EncodeToString(idBytes)
	expires := s.now().Add(cvAIPreviewTTL)
	st.mu.Lock()
	for k, rec := range st.previews {
		if s.now().After(rec.expires) {
			delete(st.previews, k)
		}
	}
	if len(st.previews) >= cvAIMaxPreviews {
		st.mu.Unlock()
		return CVAssistPreview{}, aiErr("busy", 429, "too many outstanding previews; send or cancel one first")
	}
	// Retain canonical references only. Rebuild the reviewed evidence on Send.
	refs := make([]string, len(proj.Items))
	for i, item := range proj.Items {
		refs[i] = item.Ref
	}
	var bullet *cvassist.TargetBinding
	if req.BulletTarget != nil {
		target := *req.BulletTarget
		target.TargetRef = "T1"
		bullet = &target
	}
	st.previews[id] = &cvAIPreview{
		cvAIReview: cvAIReview{
			id: id, scope: scope, jobID: jobID, source: req.Source, revision: state.Revision,
			currentVersion: state.CurrentVersion, docFingerprint: out.Fingerprint, jdFingerprint: cvassist.Fingerprint(jd),
		},
		expires: expires, action: in.Action, language: in.Language,
		model: st.model, selection: refs, bulletTarget: bullet, itemsFingerprint: cvAIItemsFingerprint(proj.Items),
	}
	st.mu.Unlock()
	out.PreviewID = id
	out.ExpiresAt = expires.Format(time.RFC3339)
	return out, nil
}

func cvAIItemsFingerprint(items []cvassist.EvidenceItem) string {
	// EvidenceItem contains only strings.
	raw, _ := json.Marshal(items)
	return cvassist.Fingerprint(string(raw))
}

// CVAssistRequirement is one requirement with its excerpt and evidence.
type CVAssistRequirement struct {
	JobRef   string   `json:"job_ref"`
	Priority string   `json:"priority"`
	Status   string   `json:"status"`
	Excerpt  string   `json:"excerpt"`
	Evidence []string `json:"evidence"`
}

// CVAssistSuggestion is one applicable suggestion with original text,
// evidence and the target binding the editor applies against.
type CVAssistSuggestion struct {
	TargetRef   string                 `json:"target_ref"`
	Original    string                 `json:"original"`
	Replacement string                 `json:"replacement"`
	Reason      string                 `json:"reason"`
	Evidence    []string               `json:"evidence"`
	JobRefs     []string               `json:"job_refs"`
	Target      cvassist.TargetBinding `json:"target"`
}

// CVAssistNote is a question or finding for human review.
type CVAssistNote struct {
	Ref      string `json:"ref"`
	Text     string `json:"text"`
	Category string `json:"category,omitempty"`
}

// CVAssistResult is the reviewed suggestion set. Nothing in it has
// changed the CV; Apply selected in the editor is a separate action.
type CVAssistResult struct {
	ReviewID     string                `json:"review_id"`
	Model        string                `json:"model"`
	Requirements []CVAssistRequirement `json:"requirements"`
	Suggestions  []CVAssistSuggestion  `json:"suggestions"`
	Questions    []CVAssistNote        `json:"questions"`
	Findings     []CVAssistNote        `json:"findings"`
	Remaining    int                   `json:"remaining"`
	Fingerprint  string                `json:"content_fingerprint"`
}

// CVAssistSuggest consumes one user-confirmed preview. Duplicate sends
// produce at most one outbound request; there are no silent retries.
func (s *Service) CVAssistSuggest(ctx context.Context, jobID int64, previewID string, confirmed bool) (CVAssistResult, error) {
	st, err := s.requireCVAI()
	if err != nil {
		return CVAssistResult{}, err
	}
	if err := cvassist.ValidateSuggestInput(cvassist.SuggestInput{PreviewID: previewID, Confirmed: confirmed}); err != nil {
		return CVAssistResult{}, aiErr("invalid", 400, "%v", err)
	}
	// Atomically claim the single-use preview before dispatch.
	st.mu.Lock()
	rec, ok := st.previews[previewID]
	if ok {
		delete(st.previews, previewID)
	}
	st.mu.Unlock()
	if !ok {
		return CVAssistResult{}, aiErr("stale", 409, "this preview expired or was already used; preview again")
	}
	if s.now().After(rec.expires) {
		return CVAssistResult{}, aiErr("stale", 409, "this preview expired; preview again")
	}
	if rec.jobID != jobID {
		return CVAssistResult{}, aiErr("stale", 409, "this preview belongs to a different scope; preview again")
	}
	if rec.model != st.model {
		return CVAssistResult{}, aiErr("stale", 409, "the configured model changed; preview again")
	}
	// Revalidate scope and freshness against current server state.
	state, jd, err := s.freshCVAssistInputs(ctx, rec.cvAIReview)
	if err != nil {
		return CVAssistResult{}, err
	}
	proj, err := cvassist.Project(cvassist.ProjectInput{
		Doc: state.Document, JD: jd, Action: rec.action, Selection: rec.selection, BulletTarget: rec.bulletTarget,
	})
	if err != nil || proj.Oversized || cvAIItemsFingerprint(proj.Items) != rec.itemsFingerprint {
		return CVAssistResult{}, aiErr("stale", 409, "the outgoing review data changed; preview again")
	}
	// One active generation per board, two per server.
	select {
	case st.running <- struct{}{}:
		defer func() { <-st.running }()
	default:
		return CVAssistResult{}, aiErr("busy", 429, "another AI Tailor CV request is running; wait for it or cancel it")
	}
	select {
	case globalCVAI <- struct{}{}:
		defer func() { <-globalCVAI }()
	default:
		return CVAssistResult{}, aiErr("busy", 429, "the server is busy with other AI Tailor CV requests; try again shortly")
	}
	if err := s.chargeCVAI(ctx); err != nil {
		return CVAssistResult{}, err
	}
	result, err := st.provider.Suggest(ctx, cvassist.Request{
		Model: st.model, Action: rec.action, Language: rec.language,
		Projection: proj,
	})
	if err != nil {
		return CVAssistResult{}, mapProviderError(ctx, err)
	}
	// Recheck freshness after the provider returns: the CV, draft
	// revision, current version or JD may have changed during the
	// call (another tab, a job edit). Stale input returns 409 with
	// zero suggestions; the single quota charge stands.
	if !s.OnOwnComputer() {
		return CVAssistResult{}, aiErr("forbidden", 403, "AI Tailor CV is owner-only in this pilot; your existing tools are unchanged")
	}
	if _, _, err := s.freshCVAssistInputs(ctx, rec.cvAIReview); err != nil {
		return CVAssistResult{}, err
	}
	part, err := cvassist.PartitionResult(result, proj.Evidence,
		rec.scope == cvassist.ScopeMaster)
	if err != nil {
		// Structurally invalid output is rejected as a unit; no partial
		// patch is shown. The dispatch was charged; a fresh request is
		// a deliberate user action.
		return CVAssistResult{}, aiErr("rejected", 502, "the provider returned suggestions that failed validation; nothing was changed")
	}
	out := CVAssistResult{
		ReviewID: previewID, Model: st.model, Fingerprint: rec.docFingerprint,
		Requirements: []CVAssistRequirement{}, Suggestions: []CVAssistSuggestion{},
		Questions: []CVAssistNote{}, Findings: []CVAssistNote{},
	}
	ev := proj.Evidence
	for _, r := range part.Requirements {
		evidence := []string{}
		for _, ref := range r.CVRefs {
			evidence = append(evidence, ev.CV[ref])
		}
		out.Requirements = append(out.Requirements, CVAssistRequirement{
			JobRef: r.JobRef, Priority: r.Priority, Status: r.Status,
			Excerpt: ev.Job[r.JobRef], Evidence: evidence,
		})
	}
	// Guard field bounds before offering a one-click replacement: a
	// suggestion (or the combined accepted batch) that Document
	// validation would reject is never offered as applicable; it
	// becomes a question for human review instead.
	applicable := []cvassist.Suggestion{}
	for _, sug := range part.Applicable {
		candidate := append(append([]cvassist.Suggestion{}, applicable...), sug)
		if _, err := cvassist.ApplySuggestions(state.Document, proj.Targets, candidate); err != nil {
			out.Questions = append(out.Questions, CVAssistNote{
				Ref:  sug.TargetRef,
				Text: "A proposed replacement was too long to save in this field, so it was not offered as a one-click edit. Shorten it manually if you want to use the idea.",
			})
			continue
		}
		applicable = candidate
	}
	for _, sug := range applicable {
		evidence := []string{}
		for _, ref := range sug.CVRefs {
			evidence = append(evidence, ev.CV[ref])
		}
		out.Suggestions = append(out.Suggestions, CVAssistSuggestion{
			TargetRef: sug.TargetRef, Original: ev.Target[sug.TargetRef],
			Replacement: sug.Replacement, Reason: sug.Reason, Evidence: evidence,
			JobRefs: sug.JobRefs, Target: proj.Targets[sug.TargetRef],
		})
	}
	for _, q := range part.Questions {
		out.Questions = append(out.Questions, CVAssistNote{Ref: q.CVRef, Text: q.Text})
	}
	for _, f := range result.Findings {
		out.Findings = append(out.Findings, CVAssistNote{
			Ref: f.CVRef, Text: f.Text, Category: string(f.Category)})
	}
	for _, w := range part.Warnings {
		out.Findings = append(out.Findings, CVAssistNote{
			Ref: w.CVRef, Text: w.Text, Category: string(w.Category)})
	}
	// Deterministic local diagnostics ride along; they never call a model.
	for _, d := range cvassist.DiagnoseDocument(state.Document) {
		out.Findings = append(out.Findings, CVAssistNote{Text: d.Text, Category: string(d.Code)})
	}
	remaining, _, err := s.cvAIRemaining(ctx)
	if err == nil {
		out.Remaining = remaining
	}
	st.mu.Lock()
	st.reviews[st.nextReview] = rec.cvAIReview
	st.nextReview = (st.nextReview + 1) % len(st.reviews)
	st.mu.Unlock()
	return out, nil
}

func mapProviderError(ctx context.Context, err error) error {
	if errors.Is(err, context.Canceled) {
		return aiErr("unavailable", 503, "the request was cancelled; nothing was changed")
	}
	var pe *cvassist.ProviderError
	if errors.As(err, &pe) {
		switch pe.Kind {
		case "timeout":
			return aiErr("timeout", 504, "the provider timed out; nothing was changed and there was no automatic retry")
		case "rate_limited":
			msg := "the provider is rate limiting requests; nothing was changed"
			if pe.RetryAfter != "" {
				msg += "; retry after " + pe.RetryAfter
			}
			return aiErr("budget", 429, "%s", msg)
		case "auth":
			// A provider configuration problem, never a board logout.
			return aiErr("unavailable", 503, "the AI provider is not configured correctly on the server; Ask your AI still works")
		case "rejected":
			return aiErr("rejected", 502, "the provider returned an unreadable response; nothing was changed")
		}
	}
	return aiErr("unavailable", 503, "the AI provider is unavailable; Ask your AI and local checks still work")
}
