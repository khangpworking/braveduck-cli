import { expect, test } from 'vitest'
import type { Job } from './api'
import { canSaveDetails, detailsOf } from './jobEdit'

test('Edit details opens on the job and saves only with a title, once at a time', () => {
  const job = { id: 1, title: 'Kế toán', company: 'ACME', salary: '10 triệu', location: 'Q1', notes: 'x' } as Job
  const v = detailsOf(job)
  expect(v).toEqual({ title: 'Kế toán', company: 'ACME', salary: '10 triệu', location: 'Q1' })
  expect(canSaveDetails(v, false)).toBe(true)
  expect(canSaveDetails(v, true)).toBe(false)
  expect(canSaveDetails({ ...v, title: '  ' }, false)).toBe(false)
})
