import { describe, expect, it, vi } from 'vitest'
import { expiredLoginPlatform, reloginToast } from './relogin'

describe('expiredLoginPlatform', () => {
  it.each([
    ['your TopCV login has expired — run: braveduck login topcv', 'topcv'],
    ['your VietnamWorks login has expired — run: braveduck login vietnamworks', 'vietnamworks'],
    ['your JobOKO login has expired — run: braveduck login joboko', 'joboko'],
    ['your CareerLink login has expired — run: braveduck login careerlink', 'careerlink'],
  ])('%s -> %s', (message, id) => {
    expect(expiredLoginPlatform(message)).toBe(id)
  })

  it.each([
    'network unreachable',
    'upstream returned 502',
    'request timed out after 30s',
    'something went wrong',
    'log in to TopCV first — braveduck login topcv',
    'braveduck login topcv',
    'log in to VietnamWorks first — braveduck login vietnamworks',
    'log in to JobOKO first — braveduck login joboko',
    'log in to CareerLink first — braveduck login careerlink',
    'the job posting has expired',
  ])('no relogin for: %s', message => {
    expect(expiredLoginPlatform(message)).toBeNull()
  })
})

describe('reloginToast', () => {
  it('connects the expired platform on click', () => {
    const connect = vi.fn()
    const opts = reloginToast('your JobOKO login has expired', false, 'Log in again', connect)
    expect(opts?.action.label).toBe('Log in again')
    opts?.action.onClick()
    expect(connect).toHaveBeenCalledWith('joboko')
  })

  it('hides the action for a hosted non-owner', () => {
    expect(reloginToast('your VietnamWorks login has expired', true, 'Log in again', vi.fn())).toBeUndefined()
  })

  it('no action for non-expired errors', () => {
    expect(reloginToast('timeout', false, 'Log in again', vi.fn())).toBeUndefined()
  })

  it('no action for a never-connected TopCV error', () => {
    expect(
      reloginToast('log in to TopCV first — braveduck login topcv', false, 'Log in again', vi.fn()),
    ).toBeUndefined()
  })
})
