package jobs

import "strings"

// The job's state fields, declared once. The service writes only these
// values; the board reads them from the generated web/src/lib/gen/jobs.ts.

// Lanes (jobs.status), in board order.

const (
	StageSaved     = "saved"
	StageWaiting   = "waiting"
	StageApplied   = "applied"
	StageInterview = "interview"
	StageOffer     = "offer"
	StageClosed    = "closed"
)

// Stages are the six lanes, in order.
var Stages = []string{StageSaved, StageWaiting, StageApplied, StageInterview, StageOffer, StageClosed}

// ValidStage reports whether s is one of the six lanes (exactly, lower case).
func ValidStage(s string) bool {
	for _, st := range Stages {
		if s == st {
			return true
		}
	}
	return false
}

// NormalizeStage is s lower-cased and trimmed, as a move accepts it.
func NormalizeStage(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// IsOpen reports whether a job in this lane is still before applying (Saved
// or Waiting): the lanes with a deadline clock, Today's matches and
// deadlines, and the ones a move to Applied starts the reply clock from.
func IsOpen(status string) bool { return status == StageSaved || status == StageWaiting }

// IsPastApplying reports whether a job in this lane was already applied to
// (Applied, Interview or Offer).
func IsPastApplying(status string) bool {
	return status == StageApplied || status == StageInterview || status == StageOffer
}

// Rating badge (jobs.score_status). A new job waits for a rater ("pending")
// until a verdict that owns the badge arrives ("scored"). "pending" is a
// resting state, not "a rating is running": nothing is in flight on the
// server while a job is pending.

const (
	ScorePending = "pending"
	ScoreScored  = "scored"
)

// Assisted apply (jobs.apply_state).
//
//	""        nothing going on
//	filling   the apply window is open (at most 20 minutes)
//	confirm   the window closed on a site braveduck can't check: waiting for
//	          the user's "did you submit it?" answer
//	sent      the application went out (TopCV listed it, the user confirmed,
//	          the email draft was sent, or the TopCV sync found it)

const (
	ApplyNone    = ""
	ApplyFilling = "filling"
	ApplyConfirm = "confirm"
	ApplySent    = "sent"
)

// ApplyStates are the apply_state values, ApplyNone first.
var ApplyStates = []string{ApplyNone, ApplyFilling, ApplyConfirm, ApplySent}

// applyMoves lists the allowed apply_state changes. Any state may move to
// sent (an application was recorded); nothing wipes sent.
var applyMoves = map[string][]string{
	ApplyNone:    {ApplyFilling, ApplySent},
	ApplyFilling: {ApplyNone, ApplyConfirm, ApplySent},
	ApplyConfirm: {ApplyNone, ApplySent},
	ApplySent:    {ApplySent, ApplyFilling}, // a job moved back out of Applied can be applied to again
}

// ApplyMoveOK reports whether apply_state may change from one value to another.
func ApplyMoveOK(from, to string) bool {
	for _, t := range applyMoves[from] {
		if t == to {
			return true
		}
	}
	return false
}

// TopCV application status (jobs.topcv_status): TopCV's own word for an
// application, copied by the TopCV sync. "" means TopCV has not listed the
// job. A recorded status is never cleared: TopCV keeps every application in
// its history, and any status blocks another assisted apply (R-APL02).

const (
	TopcvNone     = ""
	TopcvSent     = "sent"
	TopcvSeen     = "seen"
	TopcvSuitable = "suitable"
	TopcvRejected = "rejected"
)

// TopcvStatuses are the statuses the TopCV sync records (TopcvNone excluded).
var TopcvStatuses = []string{TopcvSent, TopcvSeen, TopcvSuitable, TopcvRejected}

// ValidTopcvStatus reports whether s is a status the sync may record.
func ValidTopcvStatus(s string) bool {
	for _, st := range TopcvStatuses {
		if s == st {
			return true
		}
	}
	return false
}

// Tailored CV (jobs.cv_status). "" until the first tailored CV is saved,
// then "ready" for good: a saved version is only ever replaced by a newer
// one (store.SaveCV, the one writer). Whether the file is still on disk is
// checked where it is read (a missing file falls back to the base CV).

const (
	CVNone  = ""
	CVReady = "ready"
)

// Distance lookup (jobs.company_geo_status), written only by
// store.SetJobDistance. "" until the first pass (and after the user clears
// their location); a pass that runs out of lookups leaves a job as it was.
// A place the geocoder can't find stays "geocode_failed" until the job's
// address changes (the geocode cache keeps the miss).

const (
	GeoNone          = ""
	GeoOK            = "ok"             // CompanyDistanceKM is set
	GeoNoAddress     = "no_address"     // the job has no location
	GeoGeocodeFailed = "geocode_failed" // the geocoder found no such place
)

// GeoStatuses are the statuses a distance pass writes (GeoNone excluded).
var GeoStatuses = []string{GeoOK, GeoNoAddress, GeoGeocodeFailed}
