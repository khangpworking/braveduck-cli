// @vitest-environment jsdom
// Rendered recovery UI for an already-expired saved login: JobDetail must
// offer "Đăng nhập lại" beside the normal fallback (the apply error toast
// is unreachable once applySite excludes the expired site), and the board
// source warning must offer it beside Try again. Mocked data only — no
// live login, apply or sync ever runs.
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Job } from '@/lib/api'
import type { Platform } from '@/lib/jobApi'
import { Q } from '@/lib/settings'
import { MainAction } from './board/JobDetail'
import { SourceWarnings } from './settings/SourceAlerts'

;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const SITES: [string, string, string][] = [
  ['topcv', 'TopCV', 'topcv.vn'],
  ['vietnamworks', 'VietnamWorks', 'vietnamworks.com'],
  ['joboko', 'JobOKO', 'joboko.com'],
  ['careerlink', 'CareerLink', 'careerlink.vn'],
]
const platform = (id: string, name: string, domain: string, status: Platform['status'] = 'expired'): Platform =>
  ({ id, name, status, domains: [domain], verified: true, builtin: true })
const setup = (hosted?: object) => ({ cv: true, hosted })

let root: Root | null = null
let container: HTMLDivElement | null = null
let fetchMock: ReturnType<typeof vi.fn>

function render(node: React.ReactNode, seed: (qc: QueryClient) => void) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } })
  seed(qc)
  fetchMock = vi.fn(async (url: string) =>
    new Response(String(url).endsWith('/platforms') ? '[]' : '{}', {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }),
  )
  vi.stubGlobal('fetch', fetchMock)
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  act(() => {
    root!.render(createElement(QueryClientProvider, { client: qc }, node))
  })
  return container
}

afterEach(() => {
  if (root) act(() => root!.unmount())
  container?.remove()
  root = null
  container = null
  vi.unstubAllGlobals()
})

const buttons = (el: HTMLElement) => [...el.querySelectorAll('button')]
const byText = (el: HTMLElement, text: string) => buttons(el).find(b => b.textContent?.includes(text))
const click = (b: Element) => act(() => b.dispatchEvent(new MouseEvent('click', { bubbles: true })))

function jobAction(url: string, platforms: Platform[], setupData: object | undefined) {
  const apply = vi.fn()
  const a = {
    apply: { mutate: apply, isPending: false },
    confirm: { mutate: vi.fn() },
    draft: { sent: { mutate: vi.fn() } },
  } as never
  const job = {
    id: 1, status: 'saved', url, apply_state: '', topcv_status: '', cv_status: '',
    draft_email: '', draft_status: '', apply_method: '',
  } as Job
  const el = render(createElement(MainAction, { job, a, onMove: vi.fn() }), qc => {
    qc.setQueryData(['platforms'], platforms)
    if (setupData) qc.setQueryData(Q.setup, setupData)
  })
  return { el, apply }
}

describe('JobDetail expired-session recovery', () => {
  it.each(SITES)('%s: Đăng nhập lại beside the fallback, connect only on click, no auto-apply', async (id, name, domain) => {
    const { el, apply } = jobAction(`https://www.${domain}/viec-lam/x`, [platform(id, name, domain)], setup())
    const relogin = byText(el, 'Đăng nhập lại')
    expect(relogin).toBeTruthy()
    // The normal fallback stays.
    expect(el.querySelector(`a[href="https://www.${domain}/viec-lam/x"]`)).toBeTruthy()
    expect(fetchMock).not.toHaveBeenCalled()
    expect(apply).not.toHaveBeenCalled()
    click(relogin!)
    await act(async () => {})
    const logins = fetchMock.mock.calls.filter(c => String(c[0]).includes('/login'))
    expect(logins).toHaveLength(1)
    expect(String(logins[0][0])).toContain(`/platforms/${id}/login`)
    expect(apply).not.toHaveBeenCalled()
  })

  it('subdomain of an expired site matches; a lookalike host does not', () => {
    const p = [platform('joboko', 'JobOKO', 'joboko.com')]
    expect(byText(jobAction('https://vn.joboko.com/viec/x', p, setup()).el, 'Đăng nhập lại')).toBeTruthy()
    act(() => root!.unmount()); container?.remove(); root = null; container = null
    expect(byText(jobAction('https://evil-joboko.com/viec/x', p, setup()).el, 'Đăng nhập lại')).toBeUndefined()
  })

  it('connected site keeps assisted apply and shows no relogin', () => {
    const { el } = jobAction('https://www.topcv.vn/viec/x', [platform('topcv', 'TopCV', 'topcv.vn', 'connected')], setup())
    expect(byText(el, 'Đăng nhập lại')).toBeUndefined()
    expect(buttons(el).some(b => b.textContent?.includes('TopCV'))).toBe(true)
  })

  it('hidden until setup resolves and for a hosted non-owner', () => {
    const p = [platform('topcv', 'TopCV', 'topcv.vn')]
    expect(byText(jobAction('https://www.topcv.vn/viec/x', p, undefined).el, 'Đăng nhập lại')).toBeUndefined()
    act(() => root!.unmount()); container?.remove(); root = null; container = null
    const hosted = setup({ user: 'someone', owner: false })
    expect(byText(jobAction('https://www.topcv.vn/viec/x', p, hosted).el, 'Đăng nhập lại')).toBeUndefined()
  })
})

function sourceWarning(lastError: string, setupData: object | undefined) {
  const el = render(createElement(SourceWarnings), qc => {
    qc.setQueryData(Q.crawlStatus, {
      sources: [{ name: 'topcv-sync', count: 0, healthy: false, lastRun: '2026-12-31T10:00:00Z', lastError, task: true }],
    })
    qc.setQueryData(Q.schedule, [{ source: 'topcv-sync', name: 'TopCV updates', builtin: true }])
    if (setupData) qc.setQueryData(Q.setup, setupData)
  })
  return el
}

describe('SourceWarnings expired-session recovery', () => {
  it('confirmed expiry offers Đăng nhập lại beside Try again; connect only on click', async () => {
    const el = sourceWarning('no such job: your TopCV login has expired — run: braveduck login topcv', setup())
    const relogin = byText(el, 'Đăng nhập lại')
    expect(relogin).toBeTruthy()
    expect(buttons(el).length).toBeGreaterThanOrEqual(2) // Try again preserved
    expect(fetchMock).not.toHaveBeenCalled()
    click(relogin!)
    await act(async () => {})
    const logins = fetchMock.mock.calls.filter(c => String(c[0]).includes('/login'))
    expect(logins).toHaveLength(1)
    expect(String(logins[0][0])).toContain('/platforms/topcv/login')
  })

  it('ordinary errors and never-connected errors offer no relogin', () => {
    for (const err of ['network unreachable', 'log in to TopCV first — braveduck login topcv', 'your JobOKO login has expired']) {
      const el = sourceWarning(err, setup())
      expect(byText(el, 'Đăng nhập lại')).toBeUndefined()
      act(() => root!.unmount()); container?.remove(); root = null; container = null
    }
  })

  it('hidden until setup resolves and for a hosted non-owner', () => {
    const err = 'your TopCV login has expired — run: braveduck login topcv'
    expect(byText(sourceWarning(err, undefined), 'Đăng nhập lại')).toBeUndefined()
    act(() => root!.unmount()); container?.remove(); root = null; container = null
    expect(byText(sourceWarning(err, setup({ user: 'someone', owner: false })), 'Đăng nhập lại')).toBeUndefined()
  })
})
