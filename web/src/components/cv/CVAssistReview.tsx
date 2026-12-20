// Disconnected AI Tailor CV review panel (pre-approval prototype).
// Renders static/synthetic suggestions only: no network, no model call,
// and it is not wired into the editor or any route. R-DOC06 exception
// pending owner approval. Native checkbox/button controls keep it fully
// keyboard-operable; Escape cancels without touching the document.
import { useState } from "react";
import {
  applySelected,
  cancelReview,
  dismiss,
  emptyReview,
  restore,
  selectedCount,
  toggleSelected,
  type ReviewState,
  type ReviewSuggestion,
} from "@/lib/cvAssistReview";

export type ReviewLang = "en" | "vi";

const labels = {
  en: {
    title: "Review suggestions",
    original: "Original",
    replacement: "Suggested",
    reason: "Reason",
    evidence: "Evidence",
    select: "Select suggestion",
    dismiss: "Dismiss",
    restore: "Restore",
    dismissed: "Dismissed",
    apply: (n: number) => `Apply selected (${n})`,
    cancel: "Cancel",
    note: "Nothing is preselected. Applying changes only the selected edits, as one undoable step.",
  },
  vi: {
    title: "Xem lại gợi ý",
    original: "Bản gốc",
    replacement: "Gợi ý",
    reason: "Lý do",
    evidence: "Bằng chứng",
    select: "Chọn gợi ý",
    dismiss: "Bỏ qua",
    restore: "Khôi phục",
    dismissed: "Đã bỏ qua",
    apply: (n: number) => `Áp dụng mục đã chọn (${n})`,
    cancel: "Huỷ",
    note: "Không mục nào được chọn sẵn. Chỉ các mục đã chọn mới được áp dụng, trong một bước có thể hoàn tác.",
  },
} as const;

export function CVAssistReview({
  suggestions,
  lang = "en",
  onApply,
  onCancel,
}: {
  suggestions: ReviewSuggestion[];
  lang?: ReviewLang;
  onApply?: (selected: ReviewSuggestion[]) => void;
  onCancel?: () => void;
}) {
  const t = labels[lang];
  const [state, setState] = useState<ReviewState>(emptyReview);
  const count = selectedCount(state);
  const cancel = () => {
    setState(cancelReview());
    onCancel?.();
  };
  return (
    <section
      aria-label={t.title}
      lang={lang}
      className="w-full max-w-full space-y-3 break-words"
      onKeyDown={(e) => {
        if (e.key === "Escape") cancel();
      }}
    >
      <h2 className="text-base font-semibold">{t.title}</h2>
      <p className="text-sm text-muted-foreground">{t.note}</p>
      {suggestions.map((s) => {
        const isDismissed = !!state.dismissed[s.id];
        return (
          <article
            key={s.id}
            className="w-full max-w-full space-y-2 rounded-md border p-3"
            aria-label={`${t.replacement} ${s.id}`}
          >
            <div className="flex w-full flex-col gap-2 sm:flex-row">
              <div className="min-w-0 flex-1">
                <h3 className="text-xs font-medium uppercase">{t.original}</h3>
                <p className="break-words">{s.original}</p>
              </div>
              <div className="min-w-0 flex-1">
                <h3 className="text-xs font-medium uppercase">{t.replacement}</h3>
                <p className="break-words">{s.replacement}</p>
              </div>
            </div>
            <p className="text-sm">
              <span className="font-medium">{t.reason}: </span>
              {s.reason}
            </p>
            <p className="text-sm text-muted-foreground">
              {t.evidence}: {s.evidence.join(", ")}
            </p>
            {isDismissed ? (
              <div className="flex items-center gap-2">
                <span className="text-sm">{t.dismissed}</span>
                <button
                  type="button"
                  className="rounded-md border px-2 py-1 text-sm focus-visible:outline-2"
                  onClick={() => setState(restore(state, s.id))}
                >
                  {t.restore}
                </button>
              </div>
            ) : (
              <div className="flex flex-wrap items-center gap-3">
                <label className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={!!state.selected[s.id]}
                    aria-label={`${t.select} ${s.id}`}
                    onChange={() => setState(toggleSelected(state, s.id))}
                  />
                  {t.select}
                </label>
                <button
                  type="button"
                  className="rounded-md border px-2 py-1 text-sm focus-visible:outline-2"
                  onClick={() => setState(dismiss(state, s.id))}
                >
                  {t.dismiss}
                </button>
              </div>
            )}
          </article>
        );
      })}
      <div className="flex w-full flex-col gap-2 sm:flex-row sm:justify-end">
        <button
          type="button"
          className="rounded-md border px-3 py-2 text-sm focus-visible:outline-2"
          onClick={cancel}
        >
          {t.cancel}
        </button>
        <button
          type="button"
          disabled={count === 0}
          className="rounded-md border px-3 py-2 text-sm focus-visible:outline-2 disabled:opacity-50"
          onClick={() => onApply?.(applySelected(state, suggestions))}
        >
          {t.apply(count)}
        </button>
      </div>
    </section>
  );
}
