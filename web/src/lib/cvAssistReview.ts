// Disconnected AI Tailor CV review prototype state (pre-approval).
// Static examples only: no network, no model call. R-DOC06 exception pending.
export interface ReviewSuggestion {
  id: string;
  original: string;
  replacement: string;
  reason: string;
  evidence: string[];
}
export interface ReviewState {
  selected: Record<string, boolean>;
  dismissed: Record<string, boolean>;
}
export const emptyReview: ReviewState = { selected: {}, dismissed: {} };
// Nothing is preselected; selection is explicit per suggestion.
export function toggleSelected(s: ReviewState, id: string): ReviewState {
  return { ...s, selected: { ...s.selected, [id]: !s.selected[id] } };
}
export function dismiss(s: ReviewState, id: string): ReviewState {
  return {
    selected: { ...s.selected, [id]: false },
    dismissed: { ...s.dismissed, [id]: true },
  };
}
export function restore(s: ReviewState, id: string): ReviewState {
  return { ...s, dismissed: { ...s.dismissed, [id]: false } };
}
export function selectedCount(s: ReviewState): number {
  return Object.values(s.selected).filter(Boolean).length;
}
// Only explicitly selected, non-dismissed suggestions may be applied,
// in one batch (one undo in the editor). Cancel returns emptyReview
// and leaves the document untouched.
export function applySelected(
  s: ReviewState,
  suggestions: ReviewSuggestion[],
): ReviewSuggestion[] {
  return suggestions.filter((x) => s.selected[x.id] && !s.dismissed[x.id]);
}
export function cancelReview(): ReviewState {
  return emptyReview;
}
export const staticExample: ReviewSuggestion[] = [
  {
    id: "T1",
    original: "Built 3 n8n workflows for marketing.",
    replacement: "Built 3 n8n workflows for the marketing team.",
    reason: "Clarifies who used the workflows.",
    evidence: ["C1", "J1"],
  },
  {
    id: "T2",
    original: "Xây dựng báo cáo tự động cho đội vận hành.",
    replacement: "Xây dựng báo cáo tự động hằng tuần cho đội vận hành.",
    reason: "Làm rõ tần suất báo cáo.",
    evidence: ["C2"],
  },
];
