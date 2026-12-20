package cvassist

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/khangpworking/braveduck-cli/internal/core/cvdoc"
)

// DocumentFingerprint is the canonical content identity of a document
// snapshot: normalized JSON, hashed. A changed master, draft or seed
// changes it, which invalidates previews bound to the old snapshot.
func DocumentFingerprint(doc cvdoc.Document) string {
	doc.Normalize()
	b, err := json.Marshal(doc)
	if err != nil {
		return ""
	}
	return Fingerprint(string(b))
}

// CloneDocument deep-copies a document through its JSON form.
func CloneDocument(doc cvdoc.Document) (cvdoc.Document, error) {
	b, err := json.Marshal(doc)
	if err != nil {
		return cvdoc.Document{}, err
	}
	var out cvdoc.Document
	if err := json.Unmarshal(b, &out); err != nil {
		return cvdoc.Document{}, err
	}
	out.Normalize()
	return out, nil
}

// findItem locates the one visible section/item a binding names.
// Duplicate section or item IDs are ambiguous and rejected, as are
// hidden sections/items: hidden content is never a target.
func findItem(doc cvdoc.Document, sectionID, itemID string) (int, int, error) {
	si, ii := -1, -1
	for i, sec := range doc.Sections {
		if sec.ID != sectionID {
			continue
		}
		if si >= 0 {
			return -1, -1, fmt.Errorf("duplicate section id %q is ambiguous", sectionID)
		}
		si = i
		if !sec.Visible {
			return -1, -1, fmt.Errorf("section %q is hidden", sectionID)
		}
		for j, item := range sec.Items {
			if item.ID != itemID {
				continue
			}
			if ii >= 0 {
				return -1, -1, fmt.Errorf("duplicate item id %q is ambiguous", itemID)
			}
			ii = j
			if !item.Visible {
				return -1, -1, fmt.Errorf("item %q is hidden", itemID)
			}
		}
	}
	if si < 0 {
		return -1, -1, fmt.Errorf("section %q not in snapshot", sectionID)
	}
	if itemID != "" && ii < 0 {
		return -1, -1, fmt.Errorf("item %q not in snapshot section %q", itemID, sectionID)
	}
	return si, ii, nil
}

// ResolveTarget verifies a binding against the exact document snapshot
// and returns the current visible text it points at. The original
// fingerprint must match: a moved, edited or duplicated target is
// stale and cannot be written.
func ResolveTarget(doc cvdoc.Document, b TargetBinding) (string, error) {
	if err := b.Validate(); err != nil {
		return "", err
	}
	var text string
	switch b.Kind {
	case TargetHeadline:
		text = doc.Basics.Headline
	case TargetSummary:
		text = doc.Basics.Summary
	case TargetItemSummary:
		si, ii, err := findItem(doc, b.SectionID, b.ItemID)
		if err != nil {
			return "", err
		}
		text = doc.Sections[si].Items[ii].Summary
	case TargetBullet:
		if strings.TrimSpace(b.ItemID) == "" || b.BulletIndex < 0 {
			return "", fmt.Errorf("bullet target requires a specific item and bullet_index >= 0")
		}
		si, ii, err := findItem(doc, b.SectionID, b.ItemID)
		if err != nil {
			return "", err
		}
		bullets := doc.Sections[si].Items[ii].Bullets
		if b.BulletIndex >= len(bullets) {
			return "", fmt.Errorf("bullet_index %d out of range for item %q", b.BulletIndex, b.ItemID)
		}
		text = bullets[b.BulletIndex]
		if strings.TrimSpace(text) == "" {
			return "", fmt.Errorf("bullet target is empty")
		}
	default:
		return "", fmt.Errorf("target %q has no kind; cannot resolve against a snapshot", b.TargetRef)
	}
	if Fingerprint(text) != b.OriginalFingerprint {
		return "", fmt.Errorf("target %q changed since the snapshot (stale)", b.TargetRef)
	}
	return text, nil
}

// ApplySuggestions applies selected suggestions to a copy of the
// snapshot document. Every target is resolved and fingerprint-checked
// against the original snapshot first, so a stale or ambiguous target
// rejects the whole batch and the original stays intact. The combined
// result must pass the same document validation (including the
// 100,000 code point bound) before it can be persisted.
func ApplySuggestions(doc cvdoc.Document, bindings map[string]TargetBinding, suggestions []Suggestion) (cvdoc.Document, error) {
	for _, s := range suggestions {
		b, ok := bindings[s.TargetRef]
		if !ok {
			return cvdoc.Document{}, fmt.Errorf("no binding for target %q", s.TargetRef)
		}
		if _, err := ResolveTarget(doc, b); err != nil {
			return cvdoc.Document{}, err
		}
	}
	next, err := CloneDocument(doc)
	if err != nil {
		return cvdoc.Document{}, err
	}
	for _, s := range suggestions {
		b := bindings[s.TargetRef]
		switch b.Kind {
		case TargetHeadline:
			next.Basics.Headline = s.Replacement
		case TargetSummary:
			next.Basics.Summary = s.Replacement
		case TargetItemSummary:
			si, ii, err := findItem(next, b.SectionID, b.ItemID)
			if err != nil {
				return cvdoc.Document{}, err
			}
			next.Sections[si].Items[ii].Summary = s.Replacement
		case TargetBullet:
			si, ii, err := findItem(next, b.SectionID, b.ItemID)
			if err != nil {
				return cvdoc.Document{}, err
			}
			next.Sections[si].Items[ii].Bullets[b.BulletIndex] = s.Replacement
		}
	}
	next.Normalize()
	if err := next.Validate(); err != nil {
		return cvdoc.Document{}, fmt.Errorf("applying the selected suggestions would make the document invalid: %w", err)
	}
	return next, nil
}
