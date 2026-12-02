// The board's screen state, as pure functions the components call: which
// job is selected, which phone screen shows, where "go to next" lands, what
// Undo sends, and the quick review's steps. Kept here so each has one
// definition and a test.
import type { Job, Status } from './api'

// Selection and the phone view.
//
// The desktop always shows a job beside the list: the picked one, else the
// list's first. A phone shows the list, or one job on its own screen
// ("detail") once the user picked it; the phone's Back returns to the list.

/** The job the detail shows: the picked one when it is in the list; else, on
 * a desktop, the list's first job; on a phone, none. */
export function selectedJob(rows: Job[], cur: number | null, phone: boolean): Job | null {
  return rows.find(j => j.id === cur) ?? (phone ? null : (rows[0] ?? null))
}

/** A phone's two screens. */
export type PhoneScreen = 'list' | 'detail'

/** The phone screen: the job's own screen only while one is picked and still
 * in the list; otherwise the list. */
export function phoneScreen(picked: boolean, current: Job | null): PhoneScreen {
  return picked && current ? 'detail' : 'list'
}

// Move and Undo.
//
// A move is idle → sent (the PATCH) → moved (a toast offering Undo) or
// failed (an error toast). Undo is a second move, back to the lane the job
// was in; it restores the lane only (a posting deadline replaced by the
// applied date does not come back).

/** The job to select after `id` leaves the list: the next row, else the one
 * before, else none. */
export function nextAfter(rows: Job[], id: number): number | null {
  const i = rows.findIndex(r => r.id === id)
  return (rows[i + 1] ?? rows[i - 1])?.id ?? null
}

/** The move Undo sends for a move of `job` (as it was before the move). */
export function undoMove(job: Pick<Job, 'id' | 'status'>): { id: number; status: Status } {
  return { id: job.id, status: job.status }
}

// Quick review ("Go through them one by one").
//
// Steps: choosing (a job, three answers) → asking ("did you send your CV?",
// after opening the posting) → the next job, until done (no job left). The
// list is a snapshot taken when the review opens. A move that does not save
// comes back as "failed": its answer leaves the tally and the job is listed
// on the end screen (it stays in its lane).

export interface Tally {
  applied: number
  skipped: number
  later: number
}

export interface Review {
  queue: Job[]
  i: number
  asking: boolean
  tally: Tally
  failed: Job[] // moves that did not save
}

export type ReviewStep = 'choosing' | 'asking' | 'done'

export type ReviewAction =
  | { type: 'start'; jobs: Job[] }
  | { type: 'ask' }
  | { type: 'answer'; what: keyof Tally }
  | { type: 'failed'; job: Job; what: keyof Tally }

export const noReview: Review = { queue: [], i: 0, asking: false, tally: { applied: 0, skipped: 0, later: 0 }, failed: [] }

/** The quick review's one transition function. An answer with no job left
 * changes nothing. */
export function review(s: Review, a: ReviewAction): Review {
  switch (a.type) {
    case 'start':
      return { ...noReview, queue: a.jobs }
    case 'ask':
      return { ...s, asking: true }
    case 'answer':
      if (!s.queue[s.i]) return s
      return { ...s, i: s.i + 1, asking: false, tally: { ...s.tally, [a.what]: s.tally[a.what] + 1 } }
    case 'failed':
      if (s.failed.some(j => j.id === a.job.id)) return s
      return { ...s, tally: { ...s.tally, [a.what]: Math.max(0, s.tally[a.what] - 1) }, failed: [...s.failed, a.job] }
  }
}

export type ReviewKey = 'open' | 'applied' | 'skip' | 'later'

/** What a key press does in the review, or null. A key held down (repeat)
 * does nothing, so holding X closes one job, not job after job. */
export function reviewKey(e: Pick<KeyboardEvent, 'key' | 'repeat' | 'ctrlKey' | 'metaKey' | 'altKey'>, asking: boolean): ReviewKey | null {
  if (e.repeat || e.ctrlKey || e.metaKey || e.altKey) return null
  const k = e.key.toLowerCase()
  if (k === 'enter' || k === 'o') return 'open'
  if (k === 'a' || (asking && k === 'y')) return 'applied'
  if (k === 'x') return 'skip'
  if (k === 'arrowright' || k === 'l' || k === ' ') return 'later'
  return null
}

/** Where the review is. */
export function reviewStep(s: Review): ReviewStep {
  if (!s.queue[s.i]) return 'done'
  return s.asking ? 'asking' : 'choosing'
}
