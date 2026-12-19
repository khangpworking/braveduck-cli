import { describe, expect, it } from "vitest";
import { emptyReview, selectedCount, toggleSelected } from "./cvAssistReview";

describe("cvAssistReview prototype", () => {
  it("preselects nothing and toggles explicitly", () => {
    expect(selectedCount(emptyReview)).toBe(0);
    const s = toggleSelected(emptyReview, "T1");
    expect(selectedCount(s)).toBe(1);
    expect(selectedCount(toggleSelected(s, "T1"))).toBe(0);
  });
});
