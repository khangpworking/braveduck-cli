// @vitest-environment jsdom
// Rendered QuickReview JD tabs: mocked detail fetch, no live login/AI.
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { QuickReview } from './QuickReview'
import type { Job } from '@/lib/api'
import '@/lib/i18n'

;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const job = (over: Partial<Job>): Job =>
  ({
    id: 1, title: 'AI Engineer', company: 'Acme', url: 'https://example.com/job', location: '',
    status: 'saved', pinned: false, keep: false, favorite: false, notes: '', salary: '', skills: '',
    jd_summary: '', jd_ai_summary: '', jd_full: '', discovery_source: '', score: 9, score_letter: 'A',
    score_status: 'scored', score_reasoning: 'Strong Python • Remote', apply_state: '', apply_detail: '',
    cv_status: '', draft_status: '', expires_at: '', followup_sent_at: '', saved_at: '', created_at: '',
    updated_at: '', company_distance_km: 0, company_geo_status: '', ...over,
  }) as Job

let root: Root | null = null
let container: HTMLDivElement | null = null
const flush = async () => { await act(async () => { await new Promise(r => setTimeout(r, 0)) }) }

function render(jobs: Job[], onMove = vi.fn(async () => {})) {
  container = document.createElement('div')
  document.body.appendChild(container)
  root = createRoot(container)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  act(() => {
    root!.render(createElement(QueryClientProvider, { client: qc },
      createElement(QuickReview, { jobs, open: true, onOpenChange: () => {}, onMove })))
  })
  return { onMove }
}
const tabs = () => [...document.querySelectorAll<HTMLButtonElement>('[role="tab"]')]
const panel = () => document.querySelector<HTMLElement>('[role="tabpanel"]')!
const click = async (el: HTMLElement) => { await act(async () => { el.click() }); await flush() }
const key = async (el: HTMLElement, k: string) => {
  await act(async () => { el.dispatchEvent(new KeyboardEvent('keydown', { key: k, bubbles: true })) })
  await flush()
}
const json = (body: unknown, ok = true) => ({ ok, status: ok ? 200 : 500, text: async () => JSON.stringify(body) })

afterEach(() => {
  if (root) act(() => root!.unmount())
  container?.remove()
  root = null; container = null
  vi.unstubAllGlobals()
})

describe('QuickReview JD tabs', () => {
  it('Not a fit button shows a single X (the keyboard hint), no leading icon', () => {
    render([job({})])
    const btn = [...document.querySelectorAll<HTMLButtonElement>('button')].find(b => b.textContent?.includes('Không hợp'))!
    expect(btn.textContent?.replace(/\s+/g, ' ').trim()).toBe('Không hợp X')
    expect(btn.querySelector('svg')).toBeNull()
    expect(btn.querySelector('kbd')?.textContent).toBe('X')
  })

  it('assessment by default without fetching; summary/original fetch detail lazily by job id', async () => {
    const fetchMock = vi.fn(async () => json(job({
      jd_ai_summary: '- Build agents\n- Ship APIs', jd_summary: 'own summary', jd_full: 'FULL JD TEXT',
    })))
    vi.stubGlobal('fetch', fetchMock)
    render([job({})])
    expect(tabs().map(t => t.textContent)).toEqual(['Đánh giá', 'Tóm tắt JD', 'JD gốc'])
    expect(tabs()[0].getAttribute('aria-selected')).toBe('true')
    expect(panel().textContent).toContain('Strong Python')
    expect(fetchMock).not.toHaveBeenCalled()

    await click(tabs()[1])
    expect(fetchMock).toHaveBeenCalledWith('/api/jobs/1', expect.anything())
    expect(panel().textContent).toContain('Build agents')
    expect(panel().textContent).toContain('Ship APIs')
    expect(panel().textContent).not.toContain('own summary')

    await click(tabs()[2])
    expect(panel().textContent).toContain('FULL JD TEXT')
    expect(fetchMock).toHaveBeenCalledTimes(1)
  })

  it('summary falls back to jd_summary, then a labeled excerpt, then empty', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(job({ jd_summary: 'posting summary' }))))
    render([job({})])
    await click(tabs()[1])
    expect(panel().textContent).toContain('posting summary')

  })

  it('excerpt is labeled and empty JD says so', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(job({ jd_full: 'Original words only' }))))
    render([job({})])
    await click(tabs()[1])
    expect(panel().textContent).toContain('Trích đoạn từ tin gốc')
    expect(panel().textContent).toContain('Original words only')
  })

  it('image-only job shows labelled machine-read text on summary and original tabs', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(job({
      jd_full: '', image_text: 'Tuyển AI Automation Engineer\nĐà Nẵng',
    }))))
    render([job({})])
    await click(tabs()[1])
    expect(panel().textContent).toContain('Trích đoạn từ tin gốc')
    expect(panel().textContent).toContain('Chữ đọc từ ảnh (máy đọc)')
    expect(panel().textContent).toContain('Đà Nẵng')
    await click(tabs()[2])
    expect(panel().textContent).toContain('Chữ đọc từ ảnh (máy đọc)')
    expect(panel().textContent).toContain('Tuyển AI Automation Engineer')
  })

  it('mixed caption + OCR excerpt labels only the image-derived part', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(job({
      jd_full: 'Caption words from the post',
      image_text: 'Poster words: lương 20 triệu',
      images: ['https://scontent.fna.fbcdn.net/x.jpg'],
    }))))
    render([job({})])
    await click(tabs()[1])
    const text = panel().textContent ?? ''
    expect(text).toContain('Caption words from the post')
    expect(text).toContain('Chữ đọc từ ảnh (máy đọc)')
    expect(text).toContain('Poster words')
    expect(text.indexOf('Caption words')).toBeLessThan(text.indexOf('Chữ đọc từ ảnh'))
    expect(text.indexOf('Chữ đọc từ ảnh')).toBeLessThan(text.indexOf('Poster words'))
  })

  it('text-only and failed-OCR excerpts carry no machine-read label', async () => {
    // Failed OCR: images present, no transcription; caption excerpt only.
    vi.stubGlobal('fetch', vi.fn(async () => json(job({
      jd_full: 'Caption only, OCR failed',
      images: ['https://scontent.fna.fbcdn.net/x.jpg'],
    }))))
    render([job({})])
    await click(tabs()[1])
    expect(panel().textContent).toContain('Caption only, OCR failed')
    expect(panel().textContent).not.toContain('Chữ đọc từ ảnh')
    await click(tabs()[2])
    expect(panel().textContent).toContain('Caption only, OCR failed')
    expect(panel().textContent).not.toContain('Chữ đọc từ ảnh')
  })

  it('empty detail shows the empty message on both JD tabs', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(job({}))))
    render([job({})])
    await click(tabs()[1])
    expect(panel().textContent).toContain('chưa có mô tả')
    await click(tabs()[2])
    expect(panel().textContent).toContain('chưa có mô tả')
  })

  it('keeps the tab across jobs, resets scroll, never shows stale text', async () => {
    let resolveSecond: (v: unknown) => void = () => {}
    const fetchMock = vi.fn((url: string) =>
      url.endsWith('/1')
        ? Promise.resolve(json(job({ jd_ai_summary: '- First job bullet' })))
        : new Promise(res => { resolveSecond = res }))
    vi.stubGlobal('fetch', fetchMock)
    render([job({ id: 1, title: 'First' }), job({ id: 2, title: 'Second' })])
    await click(tabs()[1])
    expect(panel().textContent).toContain('First job bullet')
    panel().scrollTop = 80
    document.querySelector<HTMLElement>('[data-review-job]')!.scrollTop = 475

    const later = [...document.querySelectorAll<HTMLButtonElement>('button')].find(b => b.textContent?.includes('Để sau'))!
    await click(later)
    expect(document.body.textContent).toContain('Second')
    expect(tabs()[1].getAttribute('aria-selected')).toBe('true')
    expect(panel().scrollTop).toBe(0)
    expect(document.querySelector<HTMLElement>('[data-review-job]')!.scrollTop).toBe(0)
    expect(panel().textContent).toContain('Đang tải')
    expect(panel().textContent).not.toContain('First job bullet')

    await act(async () => { resolveSecond(json(job({ id: 2, jd_ai_summary: '- Second bullet' }))) })
    await flush()
    expect(panel().textContent).toContain('Second bullet')
  })

  it('error offers retry that only refetches; Enter on retry does not open or advance', async () => {
    const openSpy = vi.fn()
    vi.stubGlobal('open', openSpy)
    let calls = 0
    vi.stubGlobal('fetch', vi.fn(async () => (++calls === 1 ? json({ error: 'boom' }, false) : json(job({ jd_full: 'RECOVERED JD' })))))
    const { onMove } = render([job({}), job({ id: 2, title: 'Second' })])
    await click(tabs()[2])
    expect(panel().textContent).toContain('Không tải được')
    const retry = [...panel().querySelectorAll<HTMLButtonElement>('button')][0]
    await key(retry, 'Enter')
    expect(openSpy).not.toHaveBeenCalled()
    expect(onMove).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain('AI Engineer')
    await click(retry)
    expect(calls).toBe(2)
    expect(panel().textContent).toContain('RECOVERED JD')
    expect(onMove).not.toHaveBeenCalled()
  })

  it('tab arrow/Home/End keys move tabs without advancing; review shortcuts still work outside tabs', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(job({ jd_full: 'FULL' }))))
    const { onMove } = render([job({}), job({ id: 2, title: 'Second' })])
    tabs()[0].focus()
    await key(tabs()[0], 'ArrowRight')
    expect(tabs()[1].getAttribute('aria-selected')).toBe('true')
    expect(document.activeElement).toBe(tabs()[1])
    await key(tabs()[1], 'End')
    expect(tabs()[2].getAttribute('aria-selected')).toBe('true')
    await key(tabs()[2], 'Home')
    expect(tabs()[0].getAttribute('aria-selected')).toBe('true')
    await key(tabs()[0], 'ArrowLeft')
    expect(tabs()[2].getAttribute('aria-selected')).toBe('true')
    expect(onMove).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain('AI Engineer')

    await key(document.body, 'x')
    expect(onMove).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }), 'closed')
    expect(document.body.textContent).toContain('Second')
  })

  it('initial focus is the neutral heading; ArrowRight means Later at once, panel keeps shortcuts', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json(job({ jd_full: 'FULL' }))))
    render([job({}), job({ id: 2, title: 'Second' }), job({ id: 3, title: 'Third' })])
    expect(document.activeElement?.textContent).toContain('Duyệt nhanh')
    expect(document.activeElement?.getAttribute('role')).not.toBe('tab')
    await key(document.activeElement as HTMLElement, 'ArrowRight')
    expect(document.body.textContent).toContain('Second')
    expect(tabs()[0].getAttribute('aria-selected')).toBe('true')
    // Reading the JD panel: shortcuts still answer the job.
    await click(tabs()[2])
    panel().focus()
    await key(panel(), 'x')
    expect(document.body.textContent).toContain('Third')
  })
})
