import { expect, test } from 'vitest'
import type { Job } from './api'
import { nextAfter, noReview, phoneScreen, review, reviewKey, reviewStep, selectedJob, undoMove, type Review } from './board'

const job = (id: number, status: Job['status'] = 'saved') => ({ id, status }) as Job
const rows = [job(1), job(2), job(3)]

test('the desktop shows the picked job, else the first; a phone only a picked one', () => {
  expect(selectedJob(rows, 2, false)?.id).toBe(2)
  expect(selectedJob(rows, 9, false)?.id).toBe(1)
  expect(selectedJob([], null, false)).toBeNull()
  expect(selectedJob(rows, 2, true)?.id).toBe(2)
  expect(selectedJob(rows, 9, true)).toBeNull()
})

test("a phone shows a job's own screen only while it is picked and still listed", () => {
  expect(phoneScreen(true, rows[0])).toBe('detail')
  expect(phoneScreen(true, null)).toBe('list')
  expect(phoneScreen(false, rows[0])).toBe('list')
})

test('go to next picks the next row, else the one before, else none', () => {
  expect(nextAfter(rows, 1)).toBe(2)
  expect(nextAfter(rows, 3)).toBe(2)
  expect(nextAfter([job(1)], 1)).toBeNull()
})

test('Undo moves the job back to the lane it was in', () => {
  expect(undoMove(job(4, 'waiting'))).toEqual({ id: 4, status: 'waiting' })
})

test('quick review: choosing, asking, the next job, then done with a tally', () => {
  let s: Review = review(noReview, { type: 'start', jobs: rows })
  expect(reviewStep(s)).toBe('choosing')
  s = review(s, { type: 'ask' })
  expect(reviewStep(s)).toBe('asking')
  s = review(s, { type: 'answer', what: 'applied' })
  expect([reviewStep(s), s.i]).toEqual(['choosing', 1])
  s = review(s, { type: 'answer', what: 'skipped' })
  s = review(s, { type: 'answer', what: 'later' })
  expect(reviewStep(s)).toBe('done')
  expect(s.tally).toEqual({ applied: 1, skipped: 1, later: 1 })
  // An answer after the last job changes nothing.
  expect(review(s, { type: 'answer', what: 'later' })).toBe(s)
  // Opening again starts over.
  expect(review(s, { type: 'start', jobs: [job(5)] })).toEqual({ ...noReview, queue: [job(5)] })
})

test('the phone breakpoint is written once', async () => {
  const { readFileSync, readdirSync, statSync } = await import('node:fs')
  const { join } = await import('node:path')
  const walk = (d: string): string[] =>
    readdirSync(d).flatMap(f => {
      const p = join(d, f)
      return statSync(p).isDirectory() ? walk(p) : /\.tsx?$/.test(f) && !f.endsWith('.test.ts') ? [p] : []
    })
  const copies = walk(join(import.meta.dirname, '..')).filter(f => readFileSync(f, 'utf8').includes('max-width: 760px'))
  expect(copies.map(f => f.split('/src/')[1])).toEqual(['lib/usePhone.ts'])
})

// Owner decision 2026-12-02 (Q21d): holding a key answers one job, not one
// after another.
test('quick review keys: a held key repeats nothing', () => {
  const key = (k: string, more: Partial<KeyboardEvent> = {}) => ({ key: k, repeat: false, ctrlKey: false, metaKey: false, altKey: false, ...more })
  expect(reviewKey(key('x'), false)).toBe('skip')
  expect(reviewKey(key('X'), false)).toBe('skip')
  expect(reviewKey(key('x', { repeat: true }), false)).toBeNull()
  expect(reviewKey(key('a', { repeat: true }), false)).toBeNull()
  expect(reviewKey(key('ArrowRight', { repeat: true }), false)).toBeNull()
  expect(reviewKey(key('Enter'), false)).toBe('open')
  expect(reviewKey(key('y'), false)).toBeNull()
  expect(reviewKey(key('y'), true)).toBe('applied')
  expect(reviewKey(key(' '), false)).toBe('later')
  expect(reviewKey(key('x', { ctrlKey: true }), false)).toBeNull()
})

// Leftovers 2026-12-03: a move that did not save is not counted as done,
// and the end screen names the job.
test('quick review: a failed move is taken off the tally and listed', () => {
  let s: Review = review(noReview, { type: 'start', jobs: rows })
  s = review(s, { type: 'answer', what: 'skipped' })
  s = review(s, { type: 'answer', what: 'applied' })
  s = review(s, { type: 'failed', job: rows[0], what: 'skipped' })
  expect(s.tally).toEqual({ applied: 1, skipped: 0, later: 0 })
  expect(s.failed).toEqual([rows[0]])
  expect(s.i).toBe(2) // the review goes on
  // The same failure twice counts once.
  expect(review(s, { type: 'failed', job: rows[0], what: 'skipped' })).toEqual(s)
  expect(review(s, { type: 'start', jobs: rows }).failed).toEqual([])
})
