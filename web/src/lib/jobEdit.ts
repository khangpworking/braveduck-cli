// A job's two small edit machines.
//
// Notes save themselves: idle → waiting (half a second after the last key)
// → saving → idle. While the user is typing (waiting or saving) a refetched
// job does not replace the box. Leaving the job drops a save still waiting.
//
// Edit details is a dialog: closed → editing (filled from the job when it
// opens) → saving → closed on success, or editing again on failure.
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
