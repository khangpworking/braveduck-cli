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
export function selectedCount(s: ReviewState): number {
  return Object.values(s.selected).filter(Boolean).length;
}
export const staticExample: ReviewSuggestion[] = [
  {
    id: "T1",
    original: "Built 3 n8n workflows for marketing.",
    replacement: "Built 3 n8n workflows for the marketing team.",
    reason: "Clarifies who used the workflows.",
    evidence: ["C1", "J1"],
  },
];
