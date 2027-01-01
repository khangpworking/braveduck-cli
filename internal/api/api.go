// Package api is the HTTP face over the shared core and store: a small JSON
// REST surface plus the embedded web board. It's what `braveduck serve` boots,
// and the contract the (separately built, then vendored) front-end talks to.
//
// The router is stdlib net/http with Go 1.22 method+path patterns — no
// framework, matching the CLI's dependency-free stance. Every handler is a thin
// translation between JSON and the store; all real logic lives in the core.
package api

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/khangpworking/braveduck-cli/internal/core/errreport"
	"github.com/khangpworking/braveduck-cli/internal/core/keyword"
	"github.com/khangpworking/braveduck-cli/internal/core/rating"
	"github.com/khangpworking/braveduck-cli/internal/core/scrape"
	"github.com/khangpworking/braveduck-cli/internal/service"
	"github.com/khangpworking/braveduck-cli/internal/store"
)

// Handler builds the http.Handler serving the API and the embedded board.
//
// token is a per-run secret (ARCHITECTURE.md §1.3) that every /api/ request
// must present as "Authorization: Bearer <token>". The board page gets it
// injected at serve time; other sites can't read it (same-origin policy) and
// can't send a custom header cross-origin without a CORS preflight we never
// grant — so neither a malicious page nor a CSRF form can drive the API. The
// Host check closes the remaining hole: a DNS-rebinding page *is* same-origin
// with us, but its Host header names the attacker's domain, not localhost.
//
// svc is the configured service (data dir set, so sessions and the profile
// resolve); st is its store, which the live-update watcher polls.
func Handler(st *store.Store, svc *service.Service, token string) http.Handler {
	if token == "" {
		panic("api.Handler: empty token")
	}
	s := &server{svc: svc, hub: newHub(st)}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/jobs", s.listJobs)
	mux.HandleFunc("POST /api/jobs", s.createJob)
	mux.HandleFunc("GET /api/jobs/{id}", s.getJob)
	mux.HandleFunc("PATCH /api/jobs/{id}", s.patchJob)
	mux.HandleFunc("DELETE /api/jobs/{id}", s.deleteJob)
	mux.HandleFunc("POST /api/jobs/{id}/rate", s.rateRequest)
	mux.HandleFunc("POST /api/jobs/{id}/cv", s.cvRequest)
	mux.HandleFunc("PUT /api/jobs/{id}/cv", s.putCV)
	mux.HandleFunc("GET /api/jobs/{id}/cv", s.getCV)
	mux.HandleFunc("GET /api/jobs/{id}/cv.pdf", s.cvPDF)
	mux.HandleFunc("GET /api/cv/master", s.getMasterCV)
	mux.HandleFunc("PUT /api/cv/master", s.putMasterCV)
	mux.HandleFunc("GET /api/cv/master.pdf", s.masterCVPDF)
	mux.HandleFunc("POST /api/cv/preview.pdf", s.previewCVDoc)
	mux.HandleFunc("POST /api/cv/export", s.exportCVDoc)
	mux.HandleFunc("POST /api/cv/import", s.importCVText)
	mux.HandleFunc("POST /api/cv/import-json", s.importCVJSON)
	mux.HandleFunc("POST /api/cv/import-uploaded", s.importUploadedCV)
	mux.HandleFunc("POST /api/cv/pdf-text", s.cvPDFText)
	mux.HandleFunc("GET /api/jobs/{id}/cv/draft", s.getJobCVDraft)
	mux.HandleFunc("PUT /api/jobs/{id}/cv/draft", s.putJobCVDraft)
	mux.HandleFunc("GET /api/jobs/{id}/cv/draft.pdf", s.jobCVDraftPDF)
	mux.HandleFunc("POST /api/jobs/{id}/cv/commit", s.commitCVDraft)
	mux.HandleFunc("GET /api/jobs/{id}/cv/versions", s.listCVVersions)
	mux.HandleFunc("GET /api/jobs/{id}/cv/versions/{version}", s.getCVVersion)
	mux.HandleFunc("GET /api/jobs/{id}/cv/versions/{version}/pdf", s.jobCVVersionPDF)
	mux.HandleFunc("POST /api/jobs/{id}/cv/keywords", s.cvKeywords)
	mux.HandleFunc("GET /api/cv/ai/capabilities", s.cvAICapabilities)
	mux.HandleFunc("POST /api/jobs/{id}/cv/ai/preview", s.cvAIPreviewJob)
	mux.HandleFunc("POST /api/jobs/{id}/cv/ai/suggest", s.cvAISuggestJob)
	mux.HandleFunc("POST /api/jobs/{id}/cv/ai/check", s.cvAICheckReview)
	mux.HandleFunc("POST /api/cv/master/ai/preview", s.cvAIPreviewMaster)
	mux.HandleFunc("POST /api/cv/master/ai/suggest", s.cvAISuggestMaster)
	mux.HandleFunc("POST /api/cv/master/ai/check", s.cvAICheckReview)
	mux.HandleFunc("POST /api/jobs/{id}/draft", s.draftRequest)
	mux.HandleFunc("PUT /api/jobs/{id}/draft", s.putDraft)
	mux.HandleFunc("POST /api/jobs/{id}/draft/sent", s.draftSent)
	mux.HandleFunc("POST /api/jobs/{id}/draft/reject", s.draftReject)
	mux.HandleFunc("GET /api/gmail/status", s.getGmailStatus)
	mux.HandleFunc("DELETE /api/gmail/connection", s.disconnectGmail)
	mux.HandleFunc("GET /api/jobs/{id}/gmail-preview", s.getGmailPreview)
	mux.HandleFunc("GET /api/jobs/{id}/gmail-preview.pdf", s.gmailAttachment)
	mux.HandleFunc("POST /api/jobs/{id}/gmail-send", s.sendGmailPreview)
	mux.HandleFunc("POST /api/jobs/{id}/apply", s.applyJob)
	mux.HandleFunc("POST /api/jobs/{id}/apply/confirm", s.applyConfirm)
	mux.HandleFunc("POST /api/jobs/{id}/pin", s.togglePin)
	mux.HandleFunc("POST /api/jobs/{id}/keep", s.toggleKeep)
	mux.HandleFunc("POST /api/jobs/{id}/favorite", s.toggleFavorite)
	mux.HandleFunc("GET /api/favorites", s.listFavorites)
	mux.HandleFunc("POST /api/jobs/{id}/followup", s.followedUp)
	mux.HandleFunc("GET /api/profile", s.getProfile)
	mux.HandleFunc("PUT /api/profile", s.putProfile)
	mux.HandleFunc("GET /api/profile/form", s.getProfileForm)
	mux.HandleFunc("PUT /api/profile/form", s.putProfileForm)
	mux.HandleFunc("GET /api/setup", s.getSetup)
	mux.HandleFunc("GET /api/today", s.getToday)
	mux.HandleFunc("GET /api/export.csv", s.exportCSV)
	mux.HandleFunc("GET /api/cv", s.getBaseCV)
	mux.HandleFunc("POST /api/cv", s.uploadBaseCV)
	mux.HandleFunc("GET /api/cv/file", s.baseCVFile)
	mux.HandleFunc("GET /api/stats", s.getStats)
	mux.HandleFunc("GET /api/facebook-groups", s.listFBGroups)
	mux.HandleFunc("DELETE /api/facebook-groups/{key}", s.unfollowFBGroup)
	mux.HandleFunc("PATCH /api/facebook-groups/{key}", s.pauseFBGroup)
	mux.HandleFunc("GET /api/agent-key", s.getAgentKey)
	mux.HandleFunc("POST /api/agent-key", s.newAgentKey)
	mux.HandleFunc("DELETE /api/agent-key", s.revokeAgentKey)
	mux.HandleFunc("GET /api/location", s.getLocation)
	mux.HandleFunc("GET /api/maps-config", s.getMapsConfig)
	mux.HandleFunc("PUT /api/location", s.putLocation)
	mux.HandleFunc("DELETE /api/location", s.deleteLocation)
	mux.HandleFunc("GET /api/places", s.searchPlaces)
	mux.HandleFunc("GET /api/platforms", s.listPlatforms)
	mux.HandleFunc("POST /api/platforms/{name}/login", s.connectPlatform)
	mux.HandleFunc("DELETE /api/platforms/{name}/login", s.disconnectPlatform)
	mux.HandleFunc("POST /api/platforms/{name}/sync", s.syncPlatform)
	mux.HandleFunc("GET /api/keywords", s.getKeywords)
	mux.HandleFunc("PUT /api/keywords", s.putKeywords)
	mux.HandleFunc("GET /api/sources", s.listSources)
	mux.HandleFunc("PUT /api/sources/{source}", s.putSourceOn)
	mux.HandleFunc("GET /api/crawl-schedule", s.getCrawlSchedule)
	mux.HandleFunc("PUT /api/crawl-schedule/{source}", s.putCrawlSchedule)
	mux.HandleFunc("GET /api/rating-config", s.getRatingConfig)
	mux.HandleFunc("PUT /api/rating-config", s.putRatingConfig)
	mux.HandleFunc("GET /api/jev", s.getJev)
	mux.HandleFunc("PUT /api/jev", s.putJev)
	mux.HandleFunc("GET /api/decision", s.getDecision)
	mux.HandleFunc("PUT /api/decision", s.putDecision)
	mux.HandleFunc("GET /api/notifications", s.getNotifications)
	mux.HandleFunc("PUT /api/notifications", s.putNotifications)
	mux.HandleFunc("POST /api/notifications/test", s.testNotification)
	mux.HandleFunc("GET /api/crawl-status", s.getCrawlStatus)
	mux.HandleFunc("GET /api/activity", s.getActivity)
	mux.HandleFunc("GET /api/events", s.events)
	mux.HandleFunc("POST /api/crawl/{source}/retry", s.retryCrawl)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	// Everything else: the embedded board, with the token injected into its
	// page.
	mountApp(mux, token)

	return guard(token, mux)
}

// BoardLang is the board's default language: BRAVEDUCK_LANG ("vi" or
// "en"), Vietnamese when unset.
func BoardLang() string {
	if v := os.Getenv("BRAVEDUCK_LANG"); v == "en" || v == "vi" {
		return v
	}
	return "vi"
}

// tokenMeta is the placeholder in the board's index.html that renderIndex fills.
const tokenMeta = `<meta name="braveduck-token" content="">`

// renderIndex serves index.html with the per-run token filled in. Never cached:
// a stale page would carry a dead token after a restart.
func renderIndex(web fs.FS, token string) http.HandlerFunc {
	raw, err := fs.ReadFile(web, "index.html")
	if err != nil || !bytes.Contains(raw, []byte(tokenMeta)) {
		panic("api: the board's index.html is missing the braveduck-token meta placeholder")
	}
	page := bytes.Replace(raw, []byte(tokenMeta),
		[]byte(`<meta name="braveduck-token" content="`+html.EscapeString(token)+`">`), 1)
	// The board's language until the user picks one (⚙ Settings).
	page = bytes.Replace(page, []byte(`<html lang="vi">`), []byte(`<html lang="`+BoardLang()+`">`), 1)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(page)
	}
}

// guard wraps every request: loopback Host only, a bearer token on /api/, and
// headers that stop the board being framed by another site (clickjacking).
func guard(token string, next http.Handler) http.Handler {
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHost(r.Host) {
			writeErr(w, http.StatusForbidden, errors.New("braveduck only answers on localhost"))
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")

		auth := r.Header.Get("Authorization")
		// EventSource can't set headers, so the event stream alone may carry
		// the token in the query (ARCHITECTURE.md §1.5 allows ?token=).
		if r.URL.Path == "/api/events" && auth == "" {
			auth = "Bearer " + r.URL.Query().Get("token")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") &&
			subtle.ConstantTimeCompare([]byte(auth), want) != 1 {
			writeErr(w, http.StatusUnauthorized, errors.New("missing or bad token — reload the board"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// isLoopbackHost reports whether a Host header names this machine's loopback
// (localhost, 127.0.0.0/8 or ::1), with or without a port.
func isLoopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

type server struct {
	svc *service.Service
	hub *hub
}

// listJobs answers GET /api/jobs. With ?view=list it leaves out what only
// a job's own page shows (the posting's full text, its AI summary, the email
// draft, the transcribed image text): the board's list refetches on every
// change, and that text is most of the payload. ?q= searches server-side
// (accent-insensitive, image text included) so OCR-only words are findable
// without shipping image_text in every list row. GET /api/jobs/{id} has
// everything.
func (s *server) listJobs(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.ListJobs(r.Context(), service.ListFilter{
		Status: r.URL.Query().Get("status"),
		Source: r.URL.Query().Get("source"),
		Query:  r.URL.Query().Get("q"),
	})
	if err == nil && r.URL.Query().Get("view") == "list" {
		for i := range list {
			list[i].FullJD, list[i].AISummary, list[i].DraftEmail, list[i].ImageText = "", "", "", ""
			list[i].Images = nil
		}
	}
	reply(w, http.StatusOK, list, err)
}

func (s *server) createJob(w http.ResponseWriter, r *http.Request) {
	var req CreateJobRequest
	if !decode(w, r, &req) {
		return
	}
	// A Facebook group's link follows the group instead of adding a job.
	if _, _, ok := scrape.FacebookGroup(strings.TrimSpace(req.Content)); ok {
		g, added, err := s.svc.FollowGroup(r.Context(), strings.TrimSpace(req.Content))
		reply(w, http.StatusCreated, FollowGroupReply{Group: g, Added: added}, err)
		return
	}
	j, err := s.svc.AddFromContent(r.Context(), req.Content)
	var dup *service.DuplicateError
	if errors.As(err, &dup) {
		// Name the jobs it matches, so the board can point at them.
		out := DuplicateReply{Error: err.Error()}
		for _, d := range dup.Jobs {
			out.Duplicates = append(out.Duplicates, DuplicateMatch{d.ID, d.Title, d.Status})
		}
		writeJSON(w, http.StatusConflict, out)
		return
	}
	reply(w, http.StatusCreated, j, err)
}

// followedUp records that the user asked the company about an application.
func (s *server) followedUp(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		j, err := s.svc.MarkFollowedUp(r.Context(), id)
		reply(w, http.StatusOK, j, err)
	}
}

func (s *server) getJob(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		j, err := s.svc.GetJob(r.Context(), id)
		reply(w, http.StatusOK, j, err)
	}
}

func (s *server) patchJob(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var p JobPatch
	if !decode(w, r, &p) {
		return
	}
	j, err := s.svc.UpdateJob(r.Context(), id, service.Patch{
		Status: p.Status, Pinned: p.Pinned, Keep: p.Keep, Favorite: p.Favorite, Notes: p.Notes,
		Title: p.Title, Company: p.Company, Salary: p.Salary, Location: p.Location,
	})
	reply(w, http.StatusOK, j, err)
}

func (s *server) deleteJob(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		_, err := s.svc.DeleteJob(r.Context(), id)
		reply(w, http.StatusOK, map[string]bool{"success": true}, err)
	}
}

// togglePin and toggleKeep flip one flag and return the updated job; they are
// the §1.5 contract's POST /pin and /keep, which the board's buttons call.
func (s *server) togglePin(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		j, err := s.svc.TogglePin(r.Context(), id)
		reply(w, http.StatusOK, j, err)
	}
}

func (s *server) toggleKeep(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		j, err := s.svc.ToggleKeep(r.Context(), id)
		reply(w, http.StatusOK, j, err)
	}
}

// toggleFavorite flips the star; listFavorites is the Favorites section
// (?q= searches it, accent-insensitive like the board list).
func (s *server) toggleFavorite(w http.ResponseWriter, r *http.Request) {
	if id, ok := pathID(w, r); ok {
		j, err := s.svc.ToggleFavorite(r.Context(), id)
		reply(w, http.StatusOK, j, err)
	}
}

func (s *server) listFavorites(w http.ResponseWriter, r *http.Request) {
	list, total, err := s.svc.Favorites(r.Context(), r.URL.Query().Get("q"))
	if err == nil && r.URL.Query().Get("view") == "list" {
		for i := range list {
			list[i].FullJD, list[i].AISummary, list[i].DraftEmail, list[i].ImageText = "", "", "", ""
			list[i].Images = nil
		}
	}
	reply(w, http.StatusOK, FavoritesReply{Jobs: list, Count: len(list), Total: total}, err)
}

func toRatingJSON(c rating.Config) RatingConfig {
	return RatingConfig{DefaultModel: c.DefaultModel, ABMode: c.ABEnabled, Models: c.Models}
}

func (s *server) getRatingConfig(w http.ResponseWriter, r *http.Request) {
	c, err := s.svc.RatingConfig(r.Context())
	reply(w, http.StatusOK, toRatingJSON(c), err)
}

func (s *server) putRatingConfig(w http.ResponseWriter, r *http.Request) {
	var in RatingConfig
	if !decode(w, r, &in) {
		return
	}
	c, err := s.svc.SetRatingConfig(r.Context(), rating.Config{
		ABEnabled: in.ABMode, Models: in.Models, DefaultModel: in.DefaultModel,
	})
	reply(w, http.StatusOK, toRatingJSON(c), err)
}

func (s *server) jevState(r *http.Request) (JevState, error) {
	out, err := s.svc.JevOptedOut(r.Context())
	return JevState{Available: s.svc.JevAvailable(r.Context()), OptOut: out}, err
}

func (s *server) getJev(w http.ResponseWriter, r *http.Request) {
	v, err := s.jevState(r)
	reply(w, http.StatusOK, v, err)
}

func (s *server) putJev(w http.ResponseWriter, r *http.Request) {
	var in JevState
	if !decode(w, r, &in) {
		return
	}
	if err := s.svc.SetJevOptOut(r.Context(), in.OptOut); err != nil {
		reply(w, http.StatusOK, nil, err)
		return
	}
	v, err := s.jevState(r)
	reply(w, http.StatusOK, v, err)
}

// getDecision reports the decision model in use (Jev or Clef) and whether
// each has a key. Keys are write-only: they're never sent back.
func (s *server) getDecision(w http.ResponseWriter, r *http.Request) {
	v, err := s.svc.DecisionSettings(r.Context())
	reply(w, http.StatusOK, v, err)
}

// putDecision saves pasted keys, the Clef account and model, and the provider.
func (s *server) putDecision(w http.ResponseWriter, r *http.Request) {
	var in service.DecisionUpdate
	if !decode(w, r, &in) {
		return
	}
	v, err := s.svc.SetDecisionSettings(r.Context(), in)
	reply(w, http.StatusOK, v, err)
}

// getCrawlStatus reports per-source crawl health and today's find count. The
// source rows come from crawl_runs (empty until a crawler is ported); the
// today-count is real from the jobs table regardless.
func (s *server) getCrawlStatus(w http.ResponseWriter, r *http.Request) {
	v, err := s.svc.CrawlStatus(r.Context())
	reply(w, http.StatusOK, v, err)
}

// getActivity returns the recent activity feed (server-backed, so it survives a
// browser change and captures every client's actions). Newest first, capped.
func (s *server) getActivity(w http.ResponseWriter, r *http.Request) {
	ev, err := s.svc.Activity(r.Context(), 20)
	reply(w, http.StatusOK, ev, err)
}

// retryCrawl runs a built-in crawler now (the board's "Retry" / "Check now").
// External sources run in their own tool, so there's nothing to start here;
// that's a 501 with a clear message rather than a faked success.
func (s *server) retryCrawl(w http.ResponseWriter, r *http.Request) {
	source := r.PathValue("source")
	if !s.svc.IsBuiltinSource(source) {
		writeJSON(w, http.StatusNotImplemented, CrawlReply{
			Source:  source,
			Message: "braveduck can't restart this source — it's run by its own tool (e.g. fb-watcher); restart it there",
		})
		return
	}
	// Finish the crawl even if the board tab goes away mid-request.
	res, err := s.svc.Crawl(context.WithoutCancel(r.Context()), source)
	if errors.Is(err, service.ErrCrawlRunning) {
		writeErr(w, http.StatusConflict, err)
		return
	}
	if err != nil && !errors.Is(err, service.ErrInvalid) {
		writeJSON(w, http.StatusOK, CrawlReply{Source: source, Message: err.Error()})
		return
	}
	reply(w, http.StatusOK, CrawlReply{OK: true, Source: source, Result: &res, Message: crawlMessage(source, res)}, err)
}

// crawlMessage sums up a crawl for the board's toast: what's new, and what
// was found but skipped (already on the board, or filtered out).
func crawlMessage(source string, res service.CrawlResult) string {
	msg := fmt.Sprintf("%d new job(s) from %s", res.Added, source)
	if res.Duplicates > 0 {
		msg += fmt.Sprintf(" · %d already on the board", res.Duplicates)
	}
	if res.Filtered > 0 {
		msg += fmt.Sprintf(" · %d filtered out", res.Filtered)
	}
	return msg
}

func (s *server) putKeywords(w http.ResponseWriter, r *http.Request) {
	var sets keyword.Sets
	if !decode(w, r, &sets) {
		return
	}
	out, err := s.svc.SetKeywords(r.Context(), sets)
	reply(w, http.StatusOK, out, err)
}

func (s *server) getCrawlSchedule(w http.ResponseWriter, r *http.Request) {
	scheds, err := s.svc.CrawlSchedules(r.Context())
	reply(w, http.StatusOK, scheds, err)
}

func (s *server) putCrawlSchedule(w http.ResponseWriter, r *http.Request) {
	var in ScheduleRequest
	if !decode(w, r, &in) {
		return
	}
	sc, err := s.svc.SetCrawlSchedule(r.Context(), r.PathValue("source"), in.EveryMinutes)
	reply(w, http.StatusOK, sc, err)
}

// listSources is each job source and whether its jobs come onto the board.
func (s *server) listSources(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.BoardSources(r.Context())
	reply(w, http.StatusOK, list, err)
}

// putSourceOn turns a job source on or off (its login, if any, stays).
func (s *server) putSourceOn(w http.ResponseWriter, r *http.Request) {
	var in SourceOnRequest
	if !decode(w, r, &in) {
		return
	}
	src, err := s.svc.SetSourceOn(r.Context(), r.PathValue("source"), in.On)
	reply(w, http.StatusOK, src, err)
}

// listPlatforms is each job site's login status (never session data).
func (s *server) listPlatforms(w http.ResponseWriter, r *http.Request) {
	ps, err := s.svc.Platforms(r.Context())
	reply(w, http.StatusOK, ps, err)
}

// connectPlatform opens the login window on the user's own desktop and
// returns at once (202); the outcome arrives via the activity feed and live
// updates. Only the token-holding board can call this, so a web page can't
// pop windows on the user's screen.
func (s *server) connectPlatform(w http.ResponseWriter, r *http.Request) {
	st, err := s.svc.StartConnect(r.PathValue("name"))
	if errors.Is(err, service.ErrLoginInProgress) {
		writeErr(w, http.StatusConflict, err)
		return
	}
	reply(w, http.StatusAccepted, st, err)
}

// syncPlatform reads the user's application history on the site (TopCV only
// for now) and updates the board.
func (s *server) syncPlatform(w http.ResponseWriter, r *http.Request) {
	if r.PathValue("name") != "topcv" {
		writeErr(w, http.StatusBadRequest, errors.New("status sync is available for TopCV only"))
		return
	}
	res, err := s.svc.SyncTopCV(context.WithoutCancel(r.Context()))
	reply(w, http.StatusOK, res, err)
}

func (s *server) disconnectPlatform(w http.ResponseWriter, r *http.Request) {
	deleted, err := s.svc.Disconnect(r.Context(), r.PathValue("name"))
	reply(w, http.StatusOK, map[string]bool{"deleted": deleted}, err)
}

// getStats is the funnel + interview-rate widget data (§1.5).
func (s *server) getStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.svc.Stats(r.Context())
	reply(w, http.StatusOK, st, err)
}

func (s *server) getKeywords(w http.ResponseWriter, r *http.Request) {
	sets, err := s.svc.Keywords(r.Context())
	reply(w, http.StatusOK, sets, err)
}

// --- helpers ---

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("bad job id"))
		return 0, false
	}
	return id, true
}

// decode reads a JSON body (capped at 1 MiB), answering 400 on failure.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return false
	}
	return true
}

// reply writes v with code on success, or maps a service error to its status.
func reply(w http.ResponseWriter, code int, v any, err error) {
	switch {
	case err == nil:
		writeJSON(w, code, v)
	case errors.Is(err, context.Canceled):
		// client went away; nothing to write
	case errors.Is(err, service.ErrNotFound):
		writeErr(w, http.StatusNotFound, err)
	case errors.Is(err, service.ErrGmailUnknown):
		writeJSON(w, http.StatusConflict, ErrorReply{Code: "gmail_unknown", Error: err.Error()})
	case errors.Is(err, service.ErrGmailStale):
		writeJSON(w, http.StatusConflict, ErrorReply{Code: "gmail_stale", Error: err.Error()})
	case errors.Is(err, service.ErrDuplicate), errors.Is(err, service.ErrConflict):
		writeErr(w, http.StatusConflict, err)
	case errors.Is(err, service.ErrInvalid):
		writeErr(w, http.StatusBadRequest, err)
	case errors.Is(err, service.ErrProfileEmpty):
		// The board can't edit a file path; send people to the profile form.
		// CLI and MCP still get the detailed service error with the path.
		writeJSON(w, http.StatusConflict, ErrorReply{Error: "Answer a few questions first", Code: "profile_empty"})
	default:
		errreport.Capture(err, map[string]string{"face": "api"})
		writeErr(w, http.StatusInternalServerError, err)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, ErrorReply{Error: err.Error()})
}
