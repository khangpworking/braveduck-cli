import { expect, test } from 'vitest'
import { addLands, addProblem, detect, noProblem, pasteKind } from './addJob'

test('a paste is a group, a link, posting text, or too short', () => {
  expect(pasteKind('  ')).toBe('empty')
  expect(pasteKind('https://www.facebook.com/groups/abc')).toBe('group')
  expect(pasteKind('https://www.topcv.vn/viec-lam/x')).toBe('link')
  expect(pasteKind('Kế toán')).toBe('short')
  expect(pasteKind('Tuyển kế toán kho, lương 10 triệu')).toBe('text')
  expect(detect('')).toBeNull()
  expect(detect('Kế toán')?.ok).toBe(false)
  expect(detect('https://x.vn/j')?.ok).toBe(true)
})

test('a duplicate replaces an error; typing clears both', () => {
  const dup = { id: 1, title: 'A', status: 'saved' } as never
  let s = addProblem(noProblem, { type: 'failed', err: 'boom' })
  s = addProblem(s, { type: 'duplicate', dups: [dup] })
  expect(s).toEqual({ dups: [dup], err: '' })
  expect(addProblem(s, { type: 'failed', err: 'x' })).toEqual({ dups: [dup], err: 'x' })
  expect(addProblem(s, { type: 'clear' })).toEqual(noProblem)
})

// Leftovers 2026-12-03: an Add that finishes after the dialog closed (or
// after it was opened again for another paste) does not move the selection.
test('an Add lands on the new job only in the opening that sent it', () => {
  expect(addLands(3, 3)).toBe(true)
  expect(addLands(3, null)).toBe(false) // closed while reading
  expect(addLands(3, 4)).toBe(false) // closed and opened again
})
