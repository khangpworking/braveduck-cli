import { describe, expect, it, vi } from 'vitest'
import { ApiError } from './api'
import { Autosaver, History, blankSection, estimatePages, localJSONBlob, move, previewHTML, runeCount, sameDocument, type CVDocument } from './cvBuilder'

const doc = (name: string): CVDocument => ({
  schema_version: 1,
  basics: { name, headline: '', email: '', phone: '', location: '', website: '', summary: '' },
  sections: [],
  presentation: { template: 'classic', font: 'sans', font_size: 10.5, spacing: 1.45, margin: 16, accent: '#1f5fa8' },
})

describe('move', () => {
  it('reorders and stops at edges', () => {
    expect(move(['a', 'b', 'c'], 0, 1)).toEqual(['b', 'a', 'c'])
    expect(move(['a', 'b'], 0, -1)).toEqual(['a', 'b'])
    expect(move(['a', 'b'], 1, 1)).toEqual(['a', 'b'])
  })
})

describe('History', () => {
  it('undoes and redoes', () => {
    const h = new History()
    h.push(doc('a'))
    expect(h.undo(doc('b'))?.basics.name).toBe('a')
    expect(h.redo(doc('a'))?.basics.name).toBe('b')
    expect(h.canUndo).toBe(true)
  })
})

describe('Autosaver', () => {
  it('saves newest edit with the loaded revision', async () => {
    vi.useFakeTimers()
    const save = vi.fn(async (d: CVDocument, revision: number) => ({
      document: d, revision: revision + 1, exists: true, base_version: 0, current_version: 0,
    }))
    const states: string[] = []
    const a = new Autosaver(3, save, s => states.push(s), 100)
    a.edit(doc('a'))
    a.edit(doc('b'))
    await vi.advanceTimersByTimeAsync(150)
    expect(save).toHaveBeenCalledTimes(1)
    expect(save.mock.calls[0][0].basics.name).toBe('b')
    expect(save.mock.calls[0][1]).toBe(3)
    expect(a.revision).toBe(4)
    expect(a.state).toBe('saved')
    vi.useRealTimers()
  })

  it('retry after a failed save writes the newest edit, not the stale one', async () => {
    const writes: string[] = []
    let rejectFirst: (e: Error) => void = () => {}
    let releaseRetry: () => void = () => {}
    const save = vi.fn((d: CVDocument, revision: number) => {
      writes.push(d.basics.name)
      if (writes.length === 1) return new Promise<never>((_, reject) => { rejectFirst = reject })
      return new Promise<{ document: CVDocument; revision: number; exists: boolean; base_version: number; current_version: number }>(
        resolve => { releaseRetry = () => resolve({ document: d, revision: revision + 1, exists: true, base_version: 0, current_version: 0 }) },
      )
    })
    const a = new Autosaver(0, save, () => {}, 10_000)
    a.edit(doc('A'))
    const first = a.flush()
    a.edit(doc('B'))
    rejectFirst(new Error('offline'))
    expect(await first).toBe(false)
    expect(a.state).toBe('error')
    a.retry()
    // The retry is writing B and has not been acknowledged yet.
    expect(writes).toEqual(['A', 'B'])
    expect(a.state).toBe('saving')
    releaseRetry()
    expect(await a.flush()).toBe(true)
    expect(a.state).toBe('saved')
    expect(a.revision).toBe(1)
    a.dispose()
  })

  it('flush waits for the in-flight save and the newer edit behind it', async () => {
    const writes: string[] = []
    const release: (() => void)[] = []
    const save = vi.fn((d: CVDocument, revision: number) => {
      writes.push(d.basics.name)
      return new Promise<{ document: CVDocument; revision: number; exists: boolean; base_version: number; current_version: number }>(
        resolve => release.push(() => resolve({ document: d, revision: revision + 1, exists: true, base_version: 0, current_version: 0 })),
      )
    })
    const a = new Autosaver(3, save, () => {}, 10_000)
    a.edit(doc('A'))
    const first = a.flush()
    a.edit(doc('B'))
    let joined: boolean | null = null
    const second = a.flush().then(ok => { joined = ok })
    release[0]()
    // A is acknowledged but B is still being written: no early "saved",
    // and neither flush() caller has resolved yet.
    await vi.waitFor(() => expect(writes).toEqual(['A', 'B']))
    expect(a.state).toBe('saving')
    expect(joined).toBeNull()
    release[1]()
    await second
    expect(await first).toBe(true)
    expect(joined).toBe(true)
    expect(a.state).toBe('saved')
    expect(a.revision).toBe(5)
    expect(save.mock.calls.map(c => c[1])).toEqual([3, 4])
    a.dispose()
  })

  it('stops on conflict instead of overwriting', async () => {
    const save = vi.fn(async () => { throw new ApiError(409, { error: 'conflict' }) })
    const a = new Autosaver(1, save, () => {}, 0)
    a.edit(doc('a'))
    expect(await a.flush()).toBe(false)
    expect(a.state).toBe('conflict')
    a.edit(doc('b'))
    expect(await a.flush()).toBe(false)
    expect(save).toHaveBeenCalledTimes(1)
  })
})

describe('previewHTML', () => {
  it('escapes user text and shows sections', () => {
    const d = doc('Nguyễn <script>x</script>')
    const s = blankSection('experience', 'Experience')
    s.items.push({
      id: 'i1', title: 'Dev', subtitle: 'Duck', location: '', start: '2021', end: '',
      current: true, url: '', summary: '', bullets: ['Built APIs'], visible: true,
    })
    d.sections = [s]
    const h = previewHTML(d)
    expect(h).toContain('Built APIs')
    expect(h).not.toContain('<script>x')
    expect(estimatePages(d)).toBe(1)
  })
})

describe('runeCount (R-DOC04)', () => {
  it('counts characters like Go utf8.RuneCountInString, not bytes or UTF-16 units', () => {
    expect(runeCount('ế'.repeat(100_000))).toBe(100_000)
    expect(runeCount('Nguyễn Văn A')).toBe(12)
    expect(runeCount('a😀b')).toBe(3)
  })
})

describe('localJSONBlob', () => {
  it('serialises the document client-side in the export shape', async () => {
    const blob = localJSONBlob(doc('Nguyễn A'))
    expect(blob.type).toBe('application/json')
    expect(JSON.parse(await blob.text())).toEqual(doc('Nguyễn A'))
  })
})

describe('sameDocument', () => {
  it('ignores key order but not content or list order', () => {
    const a = doc('A')
    const reordered = JSON.parse(JSON.stringify(a)) as CVDocument
    expect(sameDocument(a, reordered)).toBe(true)
    expect(sameDocument(a, doc('B'))).toBe(false)
    const s1 = blankSection('skills', 'Skills')
    const s2 = blankSection('education', 'Education')
    expect(sameDocument({ ...a, sections: [s1, s2] }, { ...a, sections: [s2, s1] })).toBe(false)
    expect(sameDocument({ ...a, sections: [s1] }, { ...a, sections: [{ ...s1, id: 'other' }] })).toBe(true)
  })
})
