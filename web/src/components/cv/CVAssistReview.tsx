// AI Tailor CV review panel. Renders one review's requirements,
// suggestions, clarification questions and findings. Selections,
// dismissals and local edits are bound to the review identity and
// generation (see lib/cvAssistReview): a new suggestion set resets
// synchronously during render, before anything is actionable, and a
// stale response or callback can never enable Apply. Native
// checkbox/button/textarea controls keep it fully keyboard-operable;
// Escape cancels without touching the document.
import { useState } from 'react'
import {
  applySelected,
  beginReview,
  cancelReview,
  dismiss,
  editSuggestion,
  emptyReview,
  restore,
  reviewIdentity,
  selectedCount,
  toggleSelected,
  type ReviewState,
  type ReviewSuggestion,
} from '@/lib/cvAssistReview'

export type ReviewLang = 'en' | 'vi'

export interface ReviewRequirement {
  job_ref: string
  priority: string
  status: string
  excerpt: string
  evidence: string[]
}
export interface ReviewNote {
  ref: string
  text: string
  category?: string
}

const labels = {
  en: {
    title: 'Review suggestions',
    original: 'Original',
    replacement: 'Suggested',
    reason: 'Reason',
    evidence: 'Evidence',
    select: 'Select suggestion',
    dismiss: 'Dismiss',
    restore: 'Restore',
    dismissed: 'Dismissed',
    apply: (n: number) => `Apply selected (${n})`,
    cancel: 'Cancel',
    note: 'Nothing is preselected. Applying changes only the selected edits, as one undoable step.',
    requirements: 'Job requirements',
    required: 'Required',
    preferred: 'Preferred',
    supported: 'Evidence in this CV',
    unverified: 'No evidence in this CV',
    questions: 'Questions — facts only you can verify',
    findings: 'Local checks',
    edited: 'Edited by you',
    editLabel: 'Edit suggested text',
    edit: 'Edit',
  },
  vi: {
    title: 'Xem lại gợi ý',
    original: 'Bản gốc',
    replacement: 'Gợi ý',
    reason: 'Lý do',
    evidence: 'Bằng chứng',
    select: 'Chọn gợi ý',
    dismiss: 'Bỏ qua',
    restore: 'Khôi phục',
    dismissed: 'Đã bỏ qua',
    apply: (n: number) => `Áp dụng mục đã chọn (${n})`,
    cancel: 'Huỷ',
    note: 'Không mục nào được chọn sẵn. Chỉ các mục đã chọn mới được áp dụng, trong một bước có thể hoàn tác.',
    requirements: 'Yêu cầu công việc',
    required: 'Bắt buộc',
    preferred: 'Ưu tiên',
    supported: 'Có bằng chứng trong CV này',
    unverified: 'Chưa có bằng chứng trong CV này',
    questions: 'Câu hỏi — chỉ bạn mới xác minh được',
    findings: 'Kiểm tra tại máy',
    edited: 'Bạn đã sửa',
    editLabel: 'Sửa nội dung gợi ý',
    edit: 'Sửa',
  },
} as const

export function CVAssistReview({
  suggestions,
  reviewId,
  requirements,
  questions,
  findings,
  lang = 'en',
  onApply,
  onCancel,
}: {
  suggestions: ReviewSuggestion[]
  reviewId?: string
  requirements?: ReviewRequirement[]
  questions?: ReviewNote[]
  findings?: ReviewNote[]
  lang?: ReviewLang
  onApply?: (selected: ReviewSuggestion[]) => void
  onCancel?: () => void
}) {
  const t = labels[lang]
  const identity = reviewIdentity(reviewId, suggestions)
  const [state, setState] = useState<ReviewState>(() => beginReview(emptyReview, identity))
  // Synchronous reset: when the review identity changes, discard the
  // old selections/dismissals/edits during this render, so the new
  // set is never rendered actionable with the previous review's state.
  if (state.reviewId !== identity) {
    setState(beginReview(state, identity))
  }
  const current = state.reviewId === identity ? state : beginReview(state, identity)
  const [editing, setEditing] = useState<Record<string, boolean>>({})
  const count = selectedCount(current)
  // Every mutation is bound to this identity; a callback captured by a
  // previous review's render acts on nothing.
  const update = (fn: (s: ReviewState) => ReviewState) =>
    setState((s) => (s.reviewId === identity ? fn(s) : beginReview(s, identity)))
  const cancel = () => {
    update((s) => cancelReview(s))
    onCancel?.()
  }
  const apply = () => {
    if (current.reviewId !== identity) return
    const selected = applySelected(current, suggestions, identity)
    if (selected.length > 0) onApply?.(selected)
  }
  return (
    <section
      aria-label={t.title}
      lang={lang}
      className="w-full max-w-full space-y-3 break-words"
      onKeyDown={(e) => {
        if (e.key === 'Escape') cancel()
      }}
    >
      <h2 className="text-base font-semibold">{t.title}</h2>
      <p className="text-sm text-muted-foreground">{t.note}</p>
      {requirements && requirements.length > 0 && (
        <div className="space-y-2">
          <h3 className="text-sm font-semibold">{t.requirements}</h3>
          {(['required', 'preferred'] as const).map((priority) => {
            const group = requirements.filter((r) => r.priority === priority)
            if (group.length === 0) return null
            return (
              <div key={priority} className="space-y-1">
                <h4 className="text-xs font-medium uppercase">
                  {priority === 'required' ? t.required : t.preferred}
                </h4>
                <ul className="space-y-1">
                  {group.map((r) => (
                    <li key={r.job_ref} className="rounded-md border p-2 text-sm">
                      <p>{r.excerpt}</p>
                      <p className="text-muted-foreground">
                        {r.status === 'supported' ? t.supported : t.unverified}
                        {r.evidence.length > 0 ? `: ${r.evidence.join(' · ')}` : ''}
                      </p>
                    </li>
                  ))}
                </ul>
              </div>
            )
          })}
        </div>
      )}
      {suggestions.map((s) => {
        const isDismissed = !!current.dismissed[s.id]
        const edited = current.edited[s.id]
        const isEdited = edited !== undefined && edited !== s.replacement
        return (
          <article
            key={`${identity}:${s.id}`}
            className="w-full max-w-full space-y-2 rounded-md border p-3"
            aria-label={`${t.replacement} ${s.id}`}
          >
            <div className="flex w-full flex-col gap-2 sm:flex-row">
              <div className="min-w-0 flex-1">
                <h3 className="text-xs font-medium uppercase">{t.original}</h3>
                <p className="break-words">{s.original}</p>
              </div>
              <div className="min-w-0 flex-1">
                <h3 className="text-xs font-medium uppercase">
                  {t.replacement}
                  {isEdited ? ` · ${t.edited}` : ''}
                </h3>
                {editing[`${identity}:${s.id}`] ? (
                  <textarea
                    className="w-full rounded-md border bg-transparent p-1 break-words"
                    aria-label={`${t.editLabel} ${s.id}`}
                    value={edited ?? s.replacement}
                    rows={Math.min(6, Math.max(2, Math.ceil((edited ?? s.replacement).length / 60)))}
                    onChange={(e) => update((st) => editSuggestion(st, s.id, e.target.value))}
                  />
                ) : (
                  <p className="break-words">{edited ?? s.replacement}</p>
                )}
              </div>
            </div>
            <p className="text-sm">
              <span className="font-medium">{t.reason}: </span>
              {s.reason}
            </p>
            <p className="text-sm text-muted-foreground">
              {t.evidence}: {s.evidence.join(', ')}
            </p>
            {isDismissed ? (
              <div className="flex items-center gap-2">
                <span className="text-sm">{t.dismissed}</span>
                <button
                  type="button"
                  className="rounded-md border px-2 py-1 text-sm focus-visible:outline-2"
                  onClick={() => update((st) => restore(st, s.id))}
                >
                  {t.restore}
                </button>
              </div>
            ) : (
              <div className="flex flex-wrap items-center gap-3">
                <label className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={!!current.selected[s.id]}
                    aria-label={`${t.select} ${s.id}`}
                    onChange={() => update((st) => toggleSelected(st, s.id))}
                  />
                  {t.select}
                </label>
                <button
                  type="button"
                  className="rounded-md border px-2 py-1 text-sm focus-visible:outline-2"
                  onClick={() => update((st) => dismiss(st, s.id))}
                >
                  {t.dismiss}
                </button>
                <button
                  type="button"
                  className="rounded-md border px-2 py-1 text-sm focus-visible:outline-2"
                  aria-label={`${t.editLabel} ${s.id}`}
                  onClick={() =>
                    setEditing((m) => ({ ...m, [`${identity}:${s.id}`]: !m[`${identity}:${s.id}`] }))
                  }
                >
                  {t.edit}
                </button>
              </div>
            )}
          </article>
        )
      })}
      {questions && questions.length > 0 && (
        <div className="space-y-1">
          <h3 className="text-sm font-semibold">{t.questions}</h3>
          <ul className="list-disc space-y-1 pl-5 text-sm">
            {questions.map((q, i) => (
              <li key={`${q.ref}-${i}`}>{q.text}</li>
            ))}
          </ul>
        </div>
      )}
      {findings && findings.length > 0 && (
        <div className="space-y-1">
          <h3 className="text-sm font-semibold">{t.findings}</h3>
          <ul className="list-disc space-y-1 pl-5 text-sm">
            {findings.map((f, i) => (
              <li key={`${f.ref}-${i}`}>{f.text}</li>
            ))}
          </ul>
        </div>
      )}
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
          onClick={apply}
        >
          {t.apply(count)}
        </button>
      </div>
    </section>
  )
}
