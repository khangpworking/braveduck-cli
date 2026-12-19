// Package cvassist holds the pre-approval AI Tailor CV contract: typed
// request/result shapes, strict output validation and local diagnostics.
// It deliberately contains no provider client: R-DOC06 currently prohibits
// BraveDuck from calling AI to write CVs, so wiring a writing model waits
// for the owner exception in openspec/changes/ai-tailor-cv.
package cvassist

// SchemaVersion is the structured suggestion schema version.
const SchemaVersion = 1

// Bounds from the implementation plan (section 6.2).
const (
	MaxRequirements = 20
	MaxSuggestions  = 12
	MaxQuestions    = 5
	MaxFindings     = 8
	MaxCVCodePoints = 18000
	MaxJDCodePoints = 8000
)

// Action is a user-initiated assistant action.
type Action string

const (
	ActionTailor        Action = "tailor"
	ActionReview        Action = "review"
	ActionImproveBullet Action = "improve_bullet"
)

// Result is the strict structured model output. All arrays are required,
// including empty ones. Aliases: J job excerpt, C CV fact, T editable target.
type Result struct {
	SchemaVersion int `json:"schema_version"`
	Requirements  []Requirement `json:"requirements"`
	Suggestions   []Suggestion `json:"suggestions"`
	Questions     []Question `json:"questions"`
	Findings      []Finding `json:"findings"`
}

type Requirement struct {
	JobRef   string `json:"job_ref"`
	Priority string `json:"priority"` // required | preferred
	Status   string `json:"status"` // supported | unverified
	CVRefs   []string `json:"cv_refs"`
}

type Suggestion struct {
	TargetRef   string `json:"target_ref"`
	Replacement string `json:"replacement"`
	Reason      string `json:"reason"`
	CVRefs      []string `json:"cv_refs"`
	JobRefs     []string `json:"job_refs"`
}

type Question struct {
	CVRef string `json:"cv_ref"`
	Text  string `json:"text"`
}

type Finding struct {
	Category string `json:"category"`
	CVRef    string `json:"cv_ref"`
	Text     string `json:"text"`
}

// Evidence is the server-side alias map for one preview snapshot.
type Evidence struct {
	Job    map[string]string // J1 -> exact job excerpt
	CV     map[string]string // C1 -> visible CV fact
	Target map[string]string // T1 -> original target text
}
