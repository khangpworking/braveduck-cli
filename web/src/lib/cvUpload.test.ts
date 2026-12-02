import { expect, test } from 'vitest'
import { ApiError } from './api'
import { ABOUT_ME_FILLED, uploadAsking, uploadProblem } from './cvUpload'

const sender = (fails: ApiError | null) => {
  const calls: boolean[] = []
  const send = async (replace: boolean) => {
    calls.push(replace)
    if (!replace && fails) throw fails
    return 'cv'
  }
  return { calls, send }
}

test('a first upload goes straight through', async () => {
  const s = sender(null)
  expect(await uploadAsking(s.send, async () => true)).toBe('cv')
  expect(s.calls).toEqual([false])
})

test('a 409 asks; yes sends again with replace, no keeps what is there', async () => {
  const conflict = new ApiError(409, { error: 'About me has your own text', code: ABOUT_ME_FILLED })
  const yes = sender(conflict)
  expect(await uploadAsking(yes.send, async () => true)).toBe('cv')
  expect(yes.calls).toEqual([false, true])
  const no = sender(conflict)
  expect(await uploadAsking(no.send, async () => false)).toBeNull()
  expect(no.calls).toEqual([false])
})

test('any other error is the problem, not a question', async () => {
  const s = sender(new ApiError(400, { error: 'invalid input: too big' }))
  let asked = false
  await expect(uploadAsking(s.send, async () => (asked = true))).rejects.toThrow('too big')
  expect(asked).toBe(false)
})

test('the problem text drops "invalid input: " when untranslated', () => {
  const t = (s: string) => (s === 'known' ? 'đã dịch' : s)
  expect(uploadProblem('known', t)).toBe('đã dịch')
  expect(uploadProblem('invalid input: too big', t)).toBe('too big')
})

// Leftovers 2026-12-03: only the server's "About me already has text" 409
// asks; any other 409 is shown as the problem it is.
test('a 409 for another reason is the problem, not the About me question', async () => {
  const s = sender(new ApiError(409, { error: 'a CV upload is already running' }))
  let asked = false
  await expect(uploadAsking(s.send, async () => (asked = true))).rejects.toThrow('already running')
  expect(asked).toBe(false)
  expect(s.calls).toEqual([false])
})
