import { expect, test } from 'vitest'
import { addProblem, detect, noProblem, pasteKind } from './addJob'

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
