// AI Tailor CV review state. Selections, dismissals and local edits are
// bound to one review identity and generation: when a new suggestion
// set arrives (even reusing target ids like T1), the state resets
// synchronously before anything in the new set is actionable, and a
// stale callback from the previous review can never apply. Nothing is
// preselected; state lives in memory only.
export interface ReviewTarget {
  kind: string
  section_id: string
  item_id: string
  bullet_index: number
  original_fingerprint: string
}
export interface ReviewSuggestion {
  id: string
  original: string
  replacement: string
  reason: string
  evidence: string[]
  target?: ReviewTarget
}
export interface ReviewState {
  reviewId: string
  generation: number
  selected: Record<string, boolean>
  dismissed: Record<string, boolean>
  edited: Record<string, string>
}
export const emptyReview: ReviewState = {
  reviewId: '',
  generation: 0,
  selected: {},
  dismissed: {},
  edited: {},
}

/**
 * The identity of one review. Callers that have a server review id pass
 * it; otherwise the exact suggestion content is the identity, so a new
 * set reusing T1 with different text is a different review, while an
 * equivalent rerender of the same set keeps its selections.
 */
export function reviewIdentity(
  reviewId: string | undefined,
  suggestions: ReviewSuggestion[],
): string {
  if (reviewId) return reviewId
  return (
    'content:' +
    JSON.stringify(
      suggestions.map((s) => [s.id, s.original, s.replacement, s.reason, s.evidence]),
    )
  )
}

/** Start (or keep) the state for identity; a new identity resets all. */
export function beginReview(state: ReviewState, identity: string): ReviewState {
  if (state.reviewId === identity) return state
  return {
    reviewId: identity,
    generation: state.generation + 1,
    selected: {},
    dismissed: {},
    edited: {},
  }
}

export function toggleSelected(s: ReviewState, id: string): ReviewState {
  return { ...s, selected: { ...s.selected, [id]: !s.selected[id] } }
}
export function dismiss(s: ReviewState, id: string): ReviewState {
  return {
    ...s,
    selected: { ...s.selected, [id]: false },
    dismissed: { ...s.dismissed, [id]: true },
  }
}
export function restore(s: ReviewState, id: string): ReviewState {
  return { ...s, dismissed: { ...s.dismissed, [id]: false } }
}
/** Local edit of proposed wording; visibly the user's own text. */
export function editSuggestion(s: ReviewState, id: string, text: string): ReviewState {
  return { ...s, edited: { ...s.edited, [id]: text } }
}
export function selectedCount(s: ReviewState): number {
  return Object.entries(s.selected).filter(([id, on]) => on && !s.dismissed[id]).length
}
/**
 * Only explicitly selected, non-dismissed suggestions of the current
 * review may be applied, in one batch (one undo in the editor). A
 * stale identity (callback bound to a previous review) applies
 * nothing. Locally edited wording replaces the proposal.
 */
export function applySelected(
  s: ReviewState,
  suggestions: ReviewSuggestion[],
  identity?: string,
): ReviewSuggestion[] {
  if (identity !== undefined && identity !== s.reviewId) return []
  return suggestions
    .filter((x) => s.selected[x.id] && !s.dismissed[x.id])
    .map((x) =>
      s.edited[x.id] !== undefined && s.edited[x.id] !== x.replacement
        ? { ...x, replacement: s.edited[x.id] }
        : x,
    )
}
/** Cancel clears selections but stays bound to the same review. */
export function cancelReview(s: ReviewState = emptyReview): ReviewState {
  return { reviewId: s.reviewId, generation: s.generation + 1, selected: {}, dismissed: {}, edited: {} }
}
export const staticExample: ReviewSuggestion[] = [
  {
    id: 'T1',
    original: 'Built 3 n8n workflows for marketing.',
    replacement: 'Built 3 n8n workflows for the marketing team.',
    reason: 'Clarifies who used the workflows.',
    evidence: ['C1', 'J1'],
  },
  {
    id: 'T2',
    original: 'Xây dựng báo cáo tự động cho đội vận hành.',
    replacement: 'Xây dựng báo cáo tự động hằng tuần cho đội vận hành.',
    reason: 'Làm rõ tần suất báo cáo.',
    evidence: ['C2'],
  },
]
