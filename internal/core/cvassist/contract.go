// Package cvassist holds the AI Tailor CV contract: typed request/result
// shapes, evidence projection, strict output validation, local diagnostics
// and the provider boundary. The owner approved the narrow R-DOC06
// exception on 2026-12-20 (openspec/specs/profile-and-documents/spec.md). Suggestions may
// be requested from an explicitly configured provider only after the user
// reviews the exact outgoing data, the feature is off by default, and
// every result requires individual review before it can change a draft.
package cvassist

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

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

	// Text bounds for model-returned strings (Unicode code points).
	MaxReplacementRunes = 4000 // matches cvdoc.MaxFieldRunes for a bullet
	MaxReasonRunes      = 1000
	MaxQuestionRunes    = 1000
	MaxFindingRunes     = 1000
	MaxRefsPerField     = 20
)

// Action is a user-initiated assistant action.
type Action string

const (
	ActionTailor        Action = "tailor"
	ActionReview        Action = "review"
	ActionImproveBullet Action = "improve_bullet"
)

// Language is the requested language for generated text. It is distinct
// from the interface language; preserve keeps each passage's language.
type Language string

const (
	LanguagePreserve   Language = "preserve"
	LanguageEnglish    Language = "en"
	LanguageVietnamese Language = "vi"
)

// Scope binds a preview to either one job copy or the master CV. Master
// scope never carries job context.
type Scope string

const (
	ScopeJob    Scope = "job"
	ScopeMaster Scope = "master"
)

// Source is where the edited document was seeded from.
type Source string

const (
	SourceJobDraft       Source = "job_draft"
	SourceMaster         Source = "master"
	SourceCurrentVersion Source = "current_version"
	SourceBlank          Source = "blank"
)

// TargetBinding pins an editable target to one place in one document
// snapshot. Bullets have no IDs, so section/item/index plus the original
// text fingerprint identify the target; a moved or edited bullet no
// longer matches and the suggestion is stale.
// TargetKind is which editable field a target binding points at.
type TargetKind string

const (
	TargetHeadline    TargetKind = "headline"
	TargetSummary     TargetKind = "summary"
	TargetItemSummary TargetKind = "item_summary"
	TargetBullet      TargetKind = "bullet"
)

type TargetBinding struct {
	TargetRef           string     `json:"target_ref"`
	Kind                TargetKind `json:"kind,omitempty"`
	SectionID           string     `json:"section_id"`
	ItemID              string     `json:"item_id"`      // empty only for profile-level targets (headline/summary)
	BulletIndex         int        `json:"bullet_index"` // -1 for headline/summary/item-summary targets
	OriginalFingerprint string     `json:"original_fingerprint"`
}

// Fingerprint returns the stable content fingerprint used in bindings.
func Fingerprint(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// PreviewInput is the typed request to project a document (and, in job
// scope, one job) into the exact outgoing evidence for user review. It
// carries no caller-provided instructions, model, base URL or raw JD:
// the job is resolved server-side from JobID within the caller's board.
type PreviewInput struct {
	Action             Action         `json:"action"`
	Language           Language       `json:"language"`
	Scope              Scope          `json:"scope"`
	Source             Source         `json:"source"`
	JobID              int64          `json:"job_id,omitempty"` // job scope only; must be 0 in master scope
	Revision           int64          `json:"revision"`         // draft revision; 0 for an unsaved seed
	Version            int            `json:"version,omitempty"`
	ContentFingerprint string         `json:"content_fingerprint"`
	Selection          []string       `json:"selection,omitempty"` // evidence refs the user kept; nil means all
	BulletTarget       *TargetBinding `json:"bullet_target,omitempty"`
}

// ValidatePreviewInput enforces scope/action/source consistency before
// any projection is built. Master scope rejects job context outright,
// independently of what the caller supplied.
func ValidatePreviewInput(in PreviewInput) error {
	switch in.Action {
	case ActionTailor, ActionReview, ActionImproveBullet:
	default:
		return fmt.Errorf("unknown action %q", in.Action)
	}
	switch in.Language {
	case LanguagePreserve, LanguageEnglish, LanguageVietnamese:
	default:
		return fmt.Errorf("unknown language %q", in.Language)
	}
	switch in.Source {
	case SourceJobDraft, SourceMaster, SourceCurrentVersion, SourceBlank:
	default:
		return fmt.Errorf("unknown source %q", in.Source)
	}
	if strings.TrimSpace(in.ContentFingerprint) == "" {
		return fmt.Errorf("content fingerprint is required")
	}
	if in.Revision < 0 || in.Version < 0 {
		return fmt.Errorf("revision and version must not be negative")
	}
	switch in.Scope {
	case ScopeJob:
		if in.JobID <= 0 {
			return fmt.Errorf("job scope requires a job id")
		}
	case ScopeMaster:
		if in.JobID != 0 {
			return fmt.Errorf("master scope must not carry a job id")
		}
		if in.Action == ActionTailor {
			return fmt.Errorf("tailor requires a job; master allows review or improve_bullet")
		}
		if in.Source == SourceJobDraft || in.Source == SourceCurrentVersion {
			return fmt.Errorf("master scope source must be master or blank")
		}
	default:
		return fmt.Errorf("unknown scope %q", in.Scope)
	}
	if in.Action == ActionImproveBullet {
		if in.BulletTarget == nil {
			return fmt.Errorf("improve_bullet requires a bullet target binding")
		}
		if err := in.BulletTarget.Validate(); err != nil {
			return err
		}
		// A focused bullet action must name one concrete bullet in one
		// concrete item: a profile summary (bullet_index -1, no item) is
		// not a bullet, however the caller labels it.
		if in.BulletTarget.Kind != "" && in.BulletTarget.Kind != TargetBullet {
			return fmt.Errorf("improve_bullet target kind must be bullet")
		}
		if strings.TrimSpace(in.BulletTarget.ItemID) == "" {
			return fmt.Errorf("improve_bullet requires a specific item_id")
		}
		if in.BulletTarget.BulletIndex < 0 {
			return fmt.Errorf("improve_bullet requires bullet_index >= 0")
		}
	} else if in.BulletTarget != nil {
		return fmt.Errorf("bullet target is only valid for improve_bullet")
	}
	return nil
}

// Validate checks one target binding's shape.
func (b TargetBinding) Validate() error {
	if strings.TrimSpace(b.TargetRef) == "" || strings.TrimSpace(b.SectionID) == "" {
		return fmt.Errorf("target binding requires target_ref and section_id")
	}
	switch b.Kind {
	case "", TargetHeadline, TargetSummary, TargetItemSummary, TargetBullet:
	default:
		return fmt.Errorf("unknown target kind %q", b.Kind)
	}
	if b.Kind == TargetBullet && b.BulletIndex < 0 {
		return fmt.Errorf("bullet target requires bullet_index >= 0")
	}
	if b.BulletIndex < -1 {
		return fmt.Errorf("bullet_index must be -1 or greater")
	}
	if b.BulletIndex >= 0 && strings.TrimSpace(b.ItemID) == "" {
		return fmt.Errorf("bullet target requires an item id")
	}
	if strings.TrimSpace(b.OriginalFingerprint) == "" {
		return fmt.Errorf("target binding requires the original text fingerprint")
	}
	return nil
}

// SuggestInput consumes one user-confirmed preview. The preview ID is
// single-use and bound server-side to board, scope, action, selection,
// model, language and the exact normalized inputs; this struct only
// carries the confirmation, never replacement inputs.
type SuggestInput struct {
	PreviewID string `json:"preview_id"`
	Confirmed bool   `json:"confirmed"`
}

// ValidateSuggestInput requires an explicit confirmation of a preview.
func ValidateSuggestInput(in SuggestInput) error {
	if strings.TrimSpace(in.PreviewID) == "" {
		return fmt.Errorf("preview_id is required")
	}
	if !in.Confirmed {
		return fmt.Errorf("sending requires explicit user confirmation")
	}
	return nil
}

// FindingCategory is the closed set of local/model finding categories.
// Unknown categories fail closed.
type FindingCategory string

const (
	FindingEmptySection    FindingCategory = "empty_section"
	FindingRepeatedBullet  FindingCategory = "repeated_bullet"
	FindingMissingEvidence FindingCategory = "missing_evidence"
	FindingMissingText     FindingCategory = "missing_text"
	FindingKeywordGap      FindingCategory = "keyword_gap"
	FindingFormatting      FindingCategory = "formatting"
	FindingOrdering        FindingCategory = "ordering"
)

func (c FindingCategory) Valid() bool {
	switch c {
	case FindingEmptySection, FindingRepeatedBullet, FindingMissingEvidence,
		FindingMissingText, FindingKeywordGap, FindingFormatting, FindingOrdering:
		return true
	}
	return false
}

// Result is the strict structured model output. All arrays are required,
// including empty ones. Aliases: J job excerpt, C CV fact, T editable target.
type Result struct {
	SchemaVersion int           `json:"schema_version"`
	Requirements  []Requirement `json:"requirements"`
	Suggestions   []Suggestion  `json:"suggestions"`
	Questions     []Question    `json:"questions"`
	Findings      []Finding     `json:"findings"`
}

type Requirement struct {
	JobRef   string   `json:"job_ref"`
	Priority string   `json:"priority"` // required | preferred
	Status   string   `json:"status"`   // supported | unverified
	CVRefs   []string `json:"cv_refs"`
}

type Suggestion struct {
	TargetRef   string   `json:"target_ref"`
	Replacement string   `json:"replacement"`
	Reason      string   `json:"reason"`
	CVRefs      []string `json:"cv_refs"`
	JobRefs     []string `json:"job_refs"`
}

type Question struct {
	CVRef string `json:"cv_ref"`
	Text  string `json:"text"`
}

type Finding struct {
	Category FindingCategory `json:"category"`
	CVRef    string          `json:"cv_ref"`
	Text     string          `json:"text"`
}

// Evidence is the server-side alias map for one preview snapshot.
// Job excerpts are requirements only: they are never evidence that the
// applicant has a skill, so validation never counts them as support.
//
// CVItem and TargetItem bind aliases to the document item they came
// from. A target bound to item A may cite only facts whose verified
// source item is A: a cited fact with no CVItem entry is unbound
// metadata, not evidence, and fails. A profile-level target explicitly
// bound to "" is the one permitted cross-item summary: it may cite
// facts from several entries, but each cited fact must still carry a
// verified source entry ("" for a profile-level fact). The production
// projection always sets RequireBindings, so missing binding metadata
// fails closed there; the flag exists only so older synthetic fixtures
// without any binding maps keep their meaning.
type Evidence struct {
	Job        map[string]string // J1 -> exact job excerpt
	CV         map[string]string // C1 -> visible CV fact
	Target     map[string]string // T1 -> original target text
	CVItem     map[string]string // C1 -> item ID, "" for a profile-level fact
	TargetItem map[string]string // T1 -> item ID, "" explicitly = cross-item summary
	// RequireBindings makes absent TargetItem/CVItem entries an error
	// instead of legacy unbound evidence.
	RequireBindings bool
}
