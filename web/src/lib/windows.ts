// The settings windows' names, the Get started steps and other pure bits,
// apart from the API so they're easy to test (lib/settings.ts uses them).
import type { Setup } from './api'
import { N_ } from './n'

// Only the default Cloudflare Access endpoint gets a return address.
// Keep the login proxy's own absolute logout URLs and query strings intact.
export function logoutHref(url: string | undefined, origin: string): string | undefined {
  if (url === '/cdn-cgi/access/logout') {
    return url + '?returnTo=' + encodeURIComponent(origin + '/')
  }
  return url && /^https?:\/\//i.test(url) ? url : undefined
}

/** Every settings window. Open one from anywhere with openWindow(name).
 *
 * At most one window is open: Settings keeps one slot (null or a name).
 * openWindow (or a row in Settings) closes the Settings sheet and fills the
 * slot, replacing any window already open; a window's close empties it.
 * "agent" exists only on a shared server. */
export type WindowName =
  | 'profile'
  | 'cv'
  | 'cv-master'
  | 'keywords'
  | 'sources'
  | 'location'
  | 'rating'
  | 'logins'
  | 'facebook'
  | 'activity'
  | 'notifications'
  | 'agent'
  | 'language'

export const OPEN_EVENT = 'braveduck:open'

// Leaving a window: the window showing may hold unsaved edits (the
// profile). It sets a guard; closing it or opening another window asks the
// guard first.
type LeaveGuard = () => Promise<boolean>
let leaveGuard: LeaveGuard | null = null

/** Sets the guard asked before the window showing closes; returns its
 * removal (which leaves a newer window's guard alone). */
export function guardLeaving(g: LeaveGuard): () => void {
  leaveGuard = g
  return () => {
    if (leaveGuard === g) leaveGuard = null
  }
}

/** Whether the window showing may close (its guard may ask the user). */
export const mayLeave = (): Promise<boolean> => (leaveGuard ? leaveGuard() : Promise.resolve(true))

/** The profile editor's copies: the form and the whole text. */
export interface ProfileCopies<F> {
  form: F
  text: string
}

/** Whether the copy showing (mode) differs from the saved one. */
export const profileDirty = <F>(saved: ProfileCopies<F>, now: ProfileCopies<F> & { mode: 'form' | 'text' }) =>
  now.mode === 'form' ? JSON.stringify(now.form) !== JSON.stringify(saved.form) : now.text !== saved.text

/** What a window with a form shows. Once its data loaded in this opening
 * (useFresh's ready), the form stays, even when a later background refetch
 * fails: replacing it with the problem would drop what was typed. */
export const editorBody = ({ loaded, failed }: { loaded: boolean; failed: boolean }): 'loading' | 'problem' | 'editor' =>
  loaded ? 'editor' : failed ? 'problem' : 'loading'

/** Opens a settings window, the same as picking it in Settings. */
export const openWindow = (w: WindowName) => window.dispatchEvent(new CustomEvent(OPEN_EVENT, { detail: w }))

/** The file name a download comes with, from Content-Disposition. */
export function fileName(disposition: string | null, fallback: string) {
  const m = /filename\*?=(?:UTF-8'')?"?([^";]+)/i.exec(disposition ?? '')
  if (!m) return fallback
  try {
    return decodeURIComponent(m[1])
  } catch {
    return m[1]
  }
}

export interface Step {
  key: 'cv' | 'wants' | 'search_queries'
  title: string
  window: WindowName
}

const STEPS: Step[] = [
  { key: 'cv', title: N_('Upload your CV'), window: 'cv' },
  { key: 'wants', title: N_("Say what you're looking for"), window: 'profile' },
  { key: 'search_queries', title: N_('Add search terms'), window: 'keywords' },
]

/**
 * The Get started steps still to do, by the server's rule (R-DOC03): the CV
 * step is done once "About me" is filled (an upload fills it; so does
 * writing it by hand). Never empty while the server says not done.
 */
export function stepsLeft(s: Setup): Step[] {
  if (s.done) return []
  const done = { cv: s.about_me, wants: s.wants, search_queries: s.search_queries > 0 }
  return STEPS.filter(st => !done[st.key])
}

/** Keywords lists, other than the search terms themselves (keyword.Lists). */
export const FILTERS: [string, string, string?][] = [
  ['negative_content', N_('Hide jobs that mention…'), N_('In the title or the description.')],
  ['negative_title', N_('Hide jobs with these words in the title')],
  ['negative_company', N_('Hide jobs from these companies')],
  ['positive_title', N_('Only keep jobs with these words in the title')],
]
