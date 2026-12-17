// Pure logic for the structured CV editor: document edits, undo history,
// autosave scheduling and the live-preview HTML. Kept out of the component
// so it is unit-testable (the board's established pattern).
import { ApiError, api, token, onUnauthorized } from './api'
import type * as cvdoc from './gen/cvdoc'
import type * as service from './gen/service'
import type * as wire from './gen/api'

export type CVDocument = cvdoc.Document
export type CVSection = cvdoc.Section
export type CVItem = cvdoc.Item
export type CVDocState = service.CVDocState

/** Character count matching Go's utf8.RuneCountInString (R-DOC04). */
export const runeCount = (s: string): number => [...s].length

let seq = 0
export function newId(prefix: string): string {
  seq += 1
  return `${prefix}-${Date.now().toString(36)}-${seq}`
}

export function blankItem(): CVItem {
  return {
    id: newId('item'), title: '', subtitle: '', location: '', start: '', end: '',
    current: false, url: '', summary: '', bullets: [], visible: true,
  }
}

export function blankSection(type: string, title: string): CVSection {
  return { id: newId('section'), type, title, visible: true, items: [] }
}

/** Move an element one step; returns a new array (unchanged at the edges). */
export function move<T>(list: T[], index: number, delta: number): T[] {
  const next = index + delta
  if (index < 0 || index >= list.length || next < 0 || next >= list.length) return list
  const out = [...list]
  const [item] = out.splice(index, 1)
  out.splice(next, 0, item)
  return out
}

/** Undo/redo history of document snapshots. */
export class History {
  private past: CVDocument[] = []
  private future: CVDocument[] = []
  push(doc: CVDocument) {
    this.past.push(doc)
    if (this.past.length > 100) this.past.shift()
    this.future = []
  }
  undo(current: CVDocument): CVDocument | null {
    const prev = this.past.pop()
    if (!prev) return null
    this.future.push(current)
    return prev
  }
  redo(current: CVDocument): CVDocument | null {
    const next = this.future.pop()
    if (!next) return null
    this.past.push(current)
    return next
  }
  get canUndo() { return this.past.length > 0 }
  get canRedo() { return this.future.length > 0 }
}

export type SaveState = 'saved' | 'saving' | 'unsaved' | 'conflict' | 'error'

/**
 * Debounced autosave: one save in flight, newest edit wins, a 409 stops
 * autosaving until the user reloads (never silently overwrites).
 */
export class Autosaver {
  state: SaveState = 'saved'
  revision: number
  private timer: ReturnType<typeof setTimeout> | null = null
  private pending: CVDocument | null = null
  private inFlight = false
  private save: (doc: CVDocument, revision: number) => Promise<CVDocState>
  private onState: (s: SaveState) => void
  private delayMs: number
  constructor(
    revision: number,
    save: (doc: CVDocument, revision: number) => Promise<CVDocState>,
    onState: (s: SaveState) => void,
    delayMs = 800,
  ) {
    this.revision = revision
    this.save = save
    this.onState = onState
    this.delayMs = delayMs
  }
  private set(s: SaveState) {
    this.state = s
    this.onState(s)
  }
  edit(doc: CVDocument) {
    if (this.state === 'conflict') return
    this.pending = doc
    this.set('unsaved')
    if (this.timer) clearTimeout(this.timer)
    this.timer = setTimeout(() => void this.flush(), this.delayMs)
  }
  async flush(): Promise<boolean> {
    if (this.state === 'conflict') return false
    if (this.inFlight || !this.pending) return this.state === 'saved'
    const doc = this.pending
    this.pending = null
    this.inFlight = true
    this.set('saving')
    try {
      const out = await this.save(doc, this.revision)
      this.revision = out.revision
      this.inFlight = false
      if (this.pending) {
        this.set('unsaved')
        return this.flush()
      }
      this.set('saved')
      return true
    } catch (e) {
      this.inFlight = false
      this.pending = doc
      this.set(e instanceof ApiError && e.status === 409 ? 'conflict' : 'error')
      return false
    }
  }
  retry() {
    if (this.state === 'error') void this.flush()
  }
  dispose() {
    if (this.timer) clearTimeout(this.timer)
  }
}

// --- API -------------------------------------------------------------------

export const getMasterCV = () => api<CVDocState>('GET', '/cv/master')
export const saveMasterCV = (document: CVDocument, revision: number) =>
  api<CVDocState>('PUT', '/cv/master', { document, revision })
export const getJobDraft = (id: number, source: string) =>
  api<CVDocState>('GET', `/jobs/${id}/cv/draft?source=${encodeURIComponent(source)}`)
export const saveJobDraft = (id: number, document: CVDocument, revision: number) =>
  api<CVDocState>('PUT', `/jobs/${id}/cv/draft`, { document, revision })
export const commitDraft = (id: number, expectedCurrent: number, requestId: string) =>
  api<wire.CVCommitReply>('POST', `/jobs/${id}/cv/commit`, { expected_current: expectedCurrent, request_id: requestId })
export const listVersions = (id: number) => api<service.CVVersionInfo[]>('GET', `/jobs/${id}/cv/versions`)
export const getVersion = (id: number, version: number) =>
  api<wire.CVVersionReply>('GET', `/jobs/${id}/cv/versions/${version}`)
export const importText = (text: string) => api<wire.CVImportReply>('POST', '/cv/import', { text })
export const importUploaded = () => api<wire.CVImportReply>('POST', '/cv/import-uploaded')
export const pdfText = (document: CVDocument) =>
  api<wire.CVPDFTextReply>('POST', '/cv/pdf-text', { document, revision: 0 })
export const keywordCheck = (id: number, document: CVDocument) =>
  api<cvdoc.KeywordCheck>('POST', `/jobs/${id}/cv/keywords`, { document, revision: 0 })

async function blobPost(path: string, body: unknown): Promise<Blob> {
  const res = await fetch('/api' + path, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    if (res.status === 401) onUnauthorized()
    let data: Record<string, unknown> = {}
    try { data = (await res.json()) as Record<string, unknown> } catch { /* not JSON */ }
    throw new ApiError(res.status, data)
  }
  return res.blob()
}

export function saveBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob)
  const a = Object.assign(document.createElement('a'), { href: url, download: filename })
  document.body.append(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 10_000)
}

/** The exact PDF for the document as edited (server-rendered). */
export const previewPDF = (document: CVDocument) => blobPost('/cv/preview.pdf', { document, revision: 0 })
export const exportDoc = (document: CVDocument, format: 'json' | 'markdown') =>
  blobPost('/cv/export', { document, format })

// --- Live preview ------------------------------------------------------------

const esc = (s: string) =>
  s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')

function dateRange(it: CVItem): string {
  if (it.start && it.current) return `${it.start} – Present`
  if (it.start && it.end) return `${it.start} – ${it.end}`
  return it.start || (it.current ? 'Present' : it.end)
}

/**
 * Approximate live preview HTML mirroring the server templates. The exact
 * PDF preview is rendered by the server from the same document.
 */
export function previewHTML(doc: CVDocument): string {
  const p = doc.presentation
  const b = doc.basics
  const contact = [b.email, b.phone, b.location, b.website].filter(Boolean).map(esc).join(' · ')
  const section = (s: CVSection) => {
    const items = s.items.filter(i => i.visible)
    if (!s.visible || items.length === 0) return ''
    const body = items.map(it => {
      const head = [esc(it.title), it.subtitle ? `<span class="sub">${esc(it.subtitle)}</span>` : '']
        .filter(Boolean).join(' — ')
      const meta = [dateRange(it), it.location, it.url].filter(Boolean).map(esc).join(' · ')
      const bullets = it.bullets.filter(x => x.trim()).map(x => `<li>${esc(x.trim())}</li>`).join('')
      return `<article>${head ? `<h3>${head}</h3>` : ''}${meta ? `<p class="meta">${meta}</p>` : ''}` +
        `${it.summary.trim() ? `<p>${esc(it.summary)}</p>` : ''}${bullets ? `<ul>${bullets}</ul>` : ''}</article>`
    }).join('')
    return `<section><h2>${esc(s.title)}</h2>${body}</section>`
  }
  let sections: string
  if (p.template === 'columns') {
    const side = doc.sections.filter(s => ['skills', 'languages', 'certifications'].includes(s.type)).map(section).join('')
    const main = doc.sections.filter(s => !['skills', 'languages', 'certifications'].includes(s.type)).map(section).join('')
    sections = `<div class="cols"><div class="side">${side}</div><div class="main">${main}</div></div>`
  } else {
    sections = doc.sections.map(section).join('')
  }
  const font = p.font === 'serif' ? 'Georgia,serif' : p.font === 'mono' ? 'monospace' : 'Arial,sans-serif'
  return `<!doctype html><html><head><meta charset="utf-8"><style>
body{font-family:${font};font-size:${p.font_size}pt;line-height:${p.spacing};color:#1a1a1a;margin:${p.margin}mm;overflow-wrap:break-word}
h1{font-size:1.9em;margin:0;color:${p.accent}} .headline{font-size:1.15em;margin:.15em 0;color:#444}
.contact{margin:.2em 0;color:#555} header{border-bottom:2px solid ${p.accent};padding-bottom:.5em;margin-bottom:.8em}
h2{font-size:1.15em;text-transform:uppercase;color:${p.accent};border-bottom:1px solid #ccc;padding-bottom:.15em;margin:1em 0 .45em}
h3{font-size:1.02em;margin:0} .sub{font-weight:normal;color:#444} .meta{margin:.1em 0 .3em;color:#666;font-size:.92em}
article{margin-bottom:.7em} p{margin:.25em 0;white-space:pre-wrap} ul{margin:.25em 0 .4em;padding-left:1.2em}
.cols{display:flex;gap:8mm}.side{width:32%;flex:none}.main{flex:1;min-width:0}
</style></head><body><header><h1>${esc(b.name || 'CV')}</h1>` +
    `${b.headline ? `<p class="headline">${esc(b.headline)}</p>` : ''}` +
    `${contact ? `<p class="contact">${contact}</p>` : ''}</header>` +
    `${b.summary.trim() ? `<p>${esc(b.summary)}</p>` : ''}${sections}</body></html>`
}

/** Rough page estimate for the overflow warning (exact count is in the PDF). */
export function estimatePages(doc: CVDocument): number {
  let chars = runeCount(doc.basics.summary)
  let lines = 6
  for (const s of doc.sections) {
    if (!s.visible) continue
    lines += 2
    for (const it of s.items) {
      if (!it.visible) continue
      lines += 2 + it.bullets.filter(b => b.trim()).length
      chars += runeCount(it.summary) + runeCount(it.bullets.join(''))
    }
  }
  const perPage = Math.floor(2600 * (10.5 / doc.presentation.font_size) * (1.45 / doc.presentation.spacing))
  return Math.max(1, Math.ceil((chars + lines * 55) / perPage))
}
