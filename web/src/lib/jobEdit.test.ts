import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import type { Job } from './api'
import { NOTES_DELAY, canSaveDetails, detailsOf, fillDetails, noDetails, notesAutosave } from './jobEdit'

test('Edit details opens on the job and saves only with a title, once at a time', () => {
  const job = { id: 1, title: 'Kế toán', company: 'ACME', salary: '10 triệu', location: 'Q1', notes: 'x' } as Job
  const v = detailsOf(job)
  expect(v).toEqual({ title: 'Kế toán', company: 'ACME', salary: '10 triệu', location: 'Q1' })
  expect(canSaveDetails(v, false)).toBe(true)
  expect(canSaveDetails(v, true)).toBe(false)
  expect(canSaveDetails({ ...v, title: '  ' }, false)).toBe(false)
})

// Owner decision 2026-12-02 (Q21a): notes never lose the last words.
describe('notes autosave', () => {
  const deferred = () => {
    let done!: () => void
    const p = new Promise<void>(r => (done = r))
    return { p, done }
  }
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  test('an earlier save coming back does not end typing while newer words wait', async () => {
    const calls: { text: string; done: () => void }[] = []
    const n = notesAutosave(text => {
      const d = deferred()
      calls.push({ text, done: d.done })
      return d.p
    })
    n.typed('Hello')
    vi.advanceTimersByTime(NOTES_DELAY)
    expect(calls.map(c => c.text)).toEqual(['Hello'])
    n.typed('Hello wor') // typed while the first save is out
    calls[0].done()
    await vi.runAllTicks()
    await Promise.resolve()
    expect(n.busy()).toBe(true) // a refetch now must not replace "Hello wor"
    vi.advanceTimersByTime(NOTES_DELAY)
    expect(calls.map(c => c.text)).toEqual(['Hello', 'Hello wor'])
    calls[1].done()
    await Promise.resolve()
    await Promise.resolve()
    expect(n.busy()).toBe(false)
  })

  test('one save at a time, so the newest text is saved last', async () => {
    const calls: { text: string; done: () => void }[] = []
    const n = notesAutosave(text => {
      const d = deferred()
      calls.push({ text, done: d.done })
      return d.p
    })
    n.typed('a')
    vi.advanceTimersByTime(NOTES_DELAY)
    n.typed('ab')
    vi.advanceTimersByTime(NOTES_DELAY)
    expect(calls.map(c => c.text)).toEqual(['a']) // 'ab' waits for 'a'
    calls[0].done()
    await Promise.resolve()
    await Promise.resolve()
    expect(calls.map(c => c.text)).toEqual(['a', 'ab'])
  })

  test('leaving the job within half a second saves the last words at once', () => {
    const saved: string[] = []
    const n = notesAutosave(async text => void saved.push(text))
    n.typed('Call HR on Monday')
    n.flush()
    expect(saved).toEqual(['Call HR on Monday'])
    vi.advanceTimersByTime(NOTES_DELAY)
    expect(saved).toEqual(['Call HR on Monday']) // not twice
  })

  test('a failed save ends typing (the error is shown elsewhere)', async () => {
    const n = notesAutosave(() => Promise.reject(new Error('offline')))
    n.typed('x')
    vi.advanceTimersByTime(NOTES_DELAY)
    await Promise.resolve()
    await Promise.resolve()
    expect(n.busy()).toBe(false)
  })
})

// Owner decision 2026-12-02 (Q21b): Edit details fills its boxes when it
// opens, not again while it is open.
test('Edit details fills on opening only', () => {
  const job = { id: 1, title: 'Kế toán', company: 'ACME', salary: '', location: 'Q1' } as Job
  const typed = { ...detailsOf(job), title: 'Kế toán trưởng' }
  expect(fillDetails(false, true, job, noDetails)).toEqual(detailsOf(job))
  expect(fillDetails(true, true, { ...job, notes: 'refetched' } as Job, typed)).toBe(typed)
  expect(fillDetails(true, false, job, typed)).toBe(typed)
})
