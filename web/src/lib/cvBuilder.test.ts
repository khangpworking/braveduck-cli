import { describe, expect, it, vi } from 'vitest'
import { ApiError } from './api'
import { Autosaver, History, blankSection, estimatePages, move, previewHTML, runeCount, type CVDocument } from './cvBuilder'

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
