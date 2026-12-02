// A job's two small edit machines.
//
// Notes save themselves (notesAutosave): idle → waiting (half a second after
// the last key) → saving → idle, one save at a time. While anything is
// waiting or saving a refetched job does not replace the box. Leaving the
// job saves what is still waiting at once.
//
// Edit details is a dialog: closed → editing (filled from the job when it
// opens, not again while open) → saving → closed on success, or editing
// again on failure.
import type { Job } from './api'

/** The notes' autosave delay, in milliseconds. */
export const NOTES_DELAY = 500

/** The fields Edit details changes. */
export type Details = Pick<Job, 'title' | 'company' | 'salary' | 'location'>

export const noDetails: Details = { title: '', company: '', salary: '', location: '' }

/** The dialog's fields as it opens on job. */
export const detailsOf = (job: Job): Details => ({ title: job.title, company: job.company, salary: job.salary, location: job.location })

/** Save is offered once there's a title and no save is running. */
export const canSaveDetails = (v: Details, saving: boolean) => !!v.title.trim() && !saving

/** The dialog's fields after a render: filled from job only as it opens
 * (wasOpen false, open true); otherwise what the user typed stays. */
export const fillDetails = (wasOpen: boolean, open: boolean, job: Job, current: Details): Details =>
  open && !wasOpen ? detailsOf(job) : current

export interface NotesAutosave {
  /** The box now holds text: save it NOTES_DELAY after the last key. */
  typed: (text: string) => void
  /** Save what is waiting now (leaving the job). */
  flush: () => void
  /** Text is waiting or being saved: a refetch must not replace the box. */
  busy: () => boolean
}

/** The notes' autosave: at most one save out at a time, so the newest text
 * is saved last, and busy until the newest text is saved. */
export function notesAutosave(save: (text: string) => Promise<unknown>, delay = NOTES_DELAY): NotesAutosave {
  let waiting: string | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  let saving = false
  const send = () => {
    if (waiting === null || saving) return
    const text = waiting
    waiting = null
    saving = true
    save(text)
      .catch(() => {})
      .finally(() => {
        saving = false
        if (timer === undefined) send()
      })
  }
  const flush = () => {
    clearTimeout(timer)
    timer = undefined
    send()
  }
  return {
    typed: text => {
      waiting = text
      clearTimeout(timer)
      timer = setTimeout(flush, delay)
    },
    flush,
    busy: () => waiting !== null || saving,
  }
}
