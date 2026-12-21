// The add job dialog's two small machines, kept out of the component so
// each has one definition and a test.
import type { DuplicateMatch } from './gen/api'
import { N_ } from './n'

/** What a paste is, judged before anything is sent. "short" is text too
 * short to be a posting; everything but "empty" and "short" can be added. */
export type PasteKind = 'empty' | 'short' | 'group' | 'link' | 'text'

export function pasteKind(v: string): PasteKind {
  v = v.trim()
  if (!v) return 'empty'
  if (/facebook\.com\/groups\//i.test(v)) return 'group'
  if (/^https?:\/\/\S+$/i.test(v)) return 'link'
  return v.length >= 20 ? 'text' : 'short'
}

const PASTE_MSG: Record<Exclude<PasteKind, 'empty'>, string> = {
  group: N_('Follow this Facebook group to get job posts once it is verified as public.'),
  link: N_('A link to a job posting: ready to add'),
  text: N_('The text of a posting: ready to add'),
  short: N_('Paste a little more'),
}

/** What the pasted text looks like, said before anything is sent. */
export function detect(v: string): { ok: boolean; msg: string } | null {
  const k = pasteKind(v)
  return k === 'empty' ? null : { ok: k !== 'short', msg: PASTE_MSG[k] }
}

/** What went wrong with the last Add: the jobs it duplicates, or the
 * server's words. Typing (or reopening) clears both. */
export interface AddProblem {
  dups: DuplicateMatch[]
  err: string
}

export const noProblem: AddProblem = { dups: [], err: '' }

export type AddProblemAction =
  | { type: 'clear' }
  | { type: 'duplicate'; dups: DuplicateMatch[] }
  | { type: 'failed'; err: string }

/** The one transition function. A failure keeps any duplicates already shown
 * (as the dialog always did). */
export function addProblem(s: AddProblem, a: AddProblemAction): AddProblem {
  switch (a.type) {
    case 'clear':
      return noProblem
    case 'duplicate':
      return { dups: a.dups, err: '' }
    case 'failed':
      return { ...s, err: a.err }
  }
}

/** Whether a finished Add selects the new job: only when the dialog is
 * still showing the opening that sent it (each opening has a number; null
 * when closed). Closed while reading, or opened again since: the job is
 * added and announced, but the selection stays where the user is. */
export const addLands = (sentIn: number, showing: number | null): boolean => sentIn === showing
