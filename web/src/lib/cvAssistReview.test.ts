import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { CVAssistReview } from "../components/cv/CVAssistReview";
import {
  applySelected,
  beginReview,
  cancelReview,
  dismiss,
  emptyReview,
  restore,
  reviewIdentity,
  selectedCount,
  staticExample,
  toggleSelected,
} from "./cvAssistReview";

describe("cvAssistReview prototype state", () => {
  it("preselects nothing and toggles explicitly", () => {
    expect(selectedCount(emptyReview)).toBe(0);
    const s = toggleSelected(emptyReview, "T1");
    expect(selectedCount(s)).toBe(1);
    expect(selectedCount(toggleSelected(s, "T1"))).toBe(0);
  });

  it("dismiss deselects, restore brings it back unselected", () => {
    const s = dismiss(toggleSelected(emptyReview, "T1"), "T1");
    expect(selectedCount(s)).toBe(0);
    expect(applySelected(s, staticExample)).toEqual([]);
    const r = restore(s, "T1");
    expect(r.dismissed["T1"]).toBe(false);
    expect(selectedCount(r)).toBe(0);
  });

  it("apply returns only selected edits; cancel clears everything", () => {
    const s = toggleSelected(emptyReview, "T2");
    expect(applySelected(s, staticExample).map((x) => x.id)).toEqual(["T2"]);
    const cancelled = cancelReview(s);
    expect(selectedCount(cancelled)).toBe(0);
    expect(cancelled.dismissed).toEqual({});
    expect(cancelled.edited).toEqual({});
  });

  it("binds selection to review identity and generation", () => {
    const first = beginReview(emptyReview, "review-1");
    const selected = toggleSelected(first, "T1");
    // Equivalent rerender of the same review keeps the selection.
    expect(beginReview(selected, "review-1")).toBe(selected);
    // A new review reusing T1 resets synchronously.
    const second = beginReview(selected, "review-2");
    expect(second.generation).toBe(selected.generation + 1);
    expect(selectedCount(second)).toBe(0);
    // A stale callback bound to review-1 applies nothing in review-2.
    expect(applySelected(second, staticExample, "review-1")).toEqual([]);
    // Content identity distinguishes a new set reusing T1.
    const changed = [{ ...staticExample[0], replacement: "Unreviewed new suggestion" }];
    expect(reviewIdentity(undefined, changed)).not.toBe(
      reviewIdentity(undefined, [staticExample[0]]),
    );
    expect(reviewIdentity(undefined, [staticExample[0]])).toBe(
      reviewIdentity(undefined, [{ ...staticExample[0] }]),
    );
  });
});

describe("CVAssistReview rendering (disconnected fixture)", () => {
  const render = (lang: "en" | "vi") =>
    renderToStaticMarkup(
      createElement(CVAssistReview, { suggestions: staticExample, lang }),
    );

  it("renders original/replacement/reason/evidence in English", () => {
    const html = render("en");
    expect(html).toContain("Review suggestions");
    expect(html).toContain("Built 3 n8n workflows for marketing.");
    expect(html).toContain("Built 3 n8n workflows for the marketing team.");
    expect(html).toContain("Clarifies who used the workflows.");
    expect(html).toContain("C1, J1");
    expect(html).toContain("Apply selected (0)");
  });

  it("renders Vietnamese labels and text", () => {
    const html = render("vi");
    expect(html).toContain("Xem lại gợi ý");
    expect(html).toContain("Bản gốc");
    expect(html).toContain("Xây dựng báo cáo tự động hằng tuần");
    expect(html).toContain("Áp dụng mục đã chọn (0)");
    expect(html).toContain('lang="vi"');
  });

  it("is keyboard-operable: native checkbox/buttons, nothing preselected", () => {
    const html = render("en");
    expect(html).toContain('type="checkbox"');
    expect(html).not.toContain("checked");
    expect(html).toContain('type="button"');
    expect(html).not.toContain('tabindex="-1"');
    // Apply starts disabled until an explicit selection exists.
    expect(html).toContain("disabled");
  });

  it("stacks full-width at 375px and splits on wider screens", () => {
    const html = render("en");
    // Mobile-first: column layout + full width + word breaking, so a
    // 375px viewport stacks original above suggested with no clipping;
    // sm: switches to side-by-side on desktop.
    expect(html).toContain("flex-col");
    expect(html).toContain("sm:flex-row");
    expect(html).toContain("w-full");
    expect(html).toContain("max-w-full");
    expect(html).toContain("break-words");
    expect(html).toContain("min-w-0");
  });
});
