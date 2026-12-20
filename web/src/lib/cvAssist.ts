// AI Tailor CV client: capabilities, preview (exact outgoing data),
// suggest (one user-confirmed dispatch) and applying selected edits to
// a copy of the editor document. Generation never mutates the CV;
// applying is one edit() in the editor, so one undo restores all.
import { api } from './api'
import type { CVDocument } from './cvBuilder'
import type * as service from './gen/service'
import type { ReviewSuggestion } from './cvAssistReview'

export type CVAssistCapabilities = service.CVAssistCapabilities
export type CVAssistPreview = service.CVAssistPreview
export type CVAssistResult = service.CVAssistResult

export type AssistAction = 'tailor' | 'review' | 'improve_bullet'
export type AssistLanguage = 'preserve' | 'en' | 'vi'

export interface BulletTargetInput {
  target_ref: string
  kind: string
  section_id: string
  item_id: string
  bullet_index: number
  original_fingerprint: string
}

export const getCapabilities = (signal?: AbortSignal) =>
  api<CVAssistCapabilities>('GET', '/cv/ai/capabilities', undefined, signal)

export interface PreviewInput {
  action: AssistAction
  language: AssistLanguage
  source: string
  document: CVDocument
  revision: number
  selection?: string[]
  bulletTarget?: BulletTargetInput
}

export function previewAssist(
  jobId: number | undefined,
  input: PreviewInput,
  signal?: AbortSignal,
): Promise<CVAssistPreview> {
  const path = jobId ? `/jobs/${jobId}/cv/ai/preview` : '/cv/master/ai/preview'
  return api<CVAssistPreview>(
    'POST',
    path,
    {
      action: input.action,
      language: input.language,
      source: input.source,
      document: input.document,
      revision: input.revision,
      selection: input.selection,
      bullet_target: input.bulletTarget,
    },
    signal,
  )
}

export function suggestAssist(
  jobId: number | undefined,
  previewId: string,
  signal?: AbortSignal,
): Promise<CVAssistResult> {
  const path = jobId ? `/jobs/${jobId}/cv/ai/suggest` : '/cv/master/ai/suggest'
  return api<CVAssistResult>('POST', path, { preview_id: previewId, confirmed: true }, signal)
}

export function checkAssistReview(
  jobId: number | undefined,
  reviewId: string,
  signal: AbortSignal,
): Promise<unknown> {
  const path = jobId ? `/jobs/${jobId}/cv/ai/check` : '/cv/master/ai/check'
  return api<unknown>('POST', path, { review_id: reviewId }, signal)
}

/** SHA-256 hex, matching the server's target fingerprint. */
export async function fingerprint(text: string): Promise<string> {
  const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(text))
  return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, '0')).join('')
}

/**
 * Apply selected suggestions to a copy of doc. Every target is verified
 * against the current document first (visible section/item, index and
 * original text); a stale or ambiguous target rejects the whole batch
 * and the original stays intact. Returns the new document.
 */
const codePoints = (v: string) => [...v].length

// Mirror the Go cvdoc bounds for the fields a suggestion can write,
// plus the 100,000 code point document total, so an unsavable batch
// (including user-edited wording) is rejected before edit() is
// called and the prior draft/history/autosaver stay untouched.
function validateAppliedDocument(doc: CVDocument): void {
  const check = (name: string, v: string, max: number) => {
    if (codePoints(v) > max || v.includes('\0')) {
      throw new Error(`${name} is over ${max} characters`)
    }
  }
  check('headline', doc.basics.headline, 300)
  check('summary', doc.basics.summary, 8000)
  let total = codePoints(doc.basics.name) + codePoints(doc.basics.summary)
  for (const sec of doc.sections) {
    for (const it of sec.items) {
      check('summary', it.summary, 8000)
      total += codePoints(it.title) + codePoints(it.subtitle) +
        codePoints(it.location) + codePoints(it.start) + codePoints(it.end) +
        codePoints(it.url) + codePoints(it.summary)
      for (const bl of it.bullets) {
        check('bullet', bl, 4000)
        total += codePoints(bl)
      }
    }
  }
  if (total > 100_000) throw new Error('the CV is over 100000 characters')
}

export function applyAssistSuggestions(
  doc: CVDocument,
  selected: ReviewSuggestion[],
): CVDocument {
  const next: CVDocument = structuredClone(doc)
  for (const s of selected) {
    if (!s.target) throw new Error(`suggestion ${s.id} has no target binding`)
    const target = s.target
    if (target.kind === 'headline' || target.kind === 'summary') {
      const current = target.kind === 'headline' ? next.basics.headline : next.basics.summary
      if (current !== s.original) throw new Error('stale')
      if (target.kind === 'headline') next.basics.headline = s.replacement
      else next.basics.summary = s.replacement
      continue
    }
    const sections = next.sections.filter((sec) => sec.id === target.section_id)
    if (sections.length !== 1 || !sections[0].visible) throw new Error('stale')
    const items = sections[0].items.filter((it) => it.id === target.item_id)
    if (items.length !== 1 || !items[0].visible) throw new Error('stale')
    const item = items[0]
    if (target.kind === 'item_summary') {
      if (item.summary !== s.original) throw new Error('stale')
      item.summary = s.replacement
    } else if (target.kind === 'bullet') {
      if (target.bullet_index < 0 || target.bullet_index >= item.bullets.length) {
        throw new Error('stale')
      }
      if (item.bullets[target.bullet_index] !== s.original) throw new Error('stale')
      item.bullets[target.bullet_index] = s.replacement
    } else {
      throw new Error('stale')
    }
  }
  validateAppliedDocument(next)
  return next
}
