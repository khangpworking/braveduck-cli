import { expect, test } from 'vitest'
import { MENU, PREF, readPref, writePref } from './prefs'

const mem = () => {
  const m = new Map<string, string>()
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v) }
}
const blocked = {
  getItem: () => {
    throw new Error('blocked')
  },
  setItem: () => {
    throw new Error('blocked')
  },
}

test('a stored preference reads back only when it is an allowed value', () => {
  const s = mem()
  expect(readPref(PREF.menu, MENU, 'open', s)).toBe('open')
  writePref(PREF.menu, 'folded', s)
  expect(readPref(PREF.menu, MENU, 'open', s)).toBe('folded')
  writePref(PREF.sort('saved'), 'sideways', s)
  expect(readPref(PREF.sort('saved'), ['fit', 'pay'], 'fit', s)).toBe('fit')
})

test('blocked or missing storage reads as the fallback and saves nothing', () => {
  expect(readPref(PREF.lang, ['vi', 'en'], 'vi', blocked)).toBe('vi')
  expect(() => writePref(PREF.lang, 'en', blocked)).not.toThrow()
  expect(readPref(PREF.lang, ['vi', 'en'], 'en', null)).toBe('en')
})

test('each lane keeps its own order', () => {
  expect(PREF.sort('saved')).toBe('braveduck.sort.saved')
  expect(PREF.sort('applied')).not.toBe(PREF.sort('saved'))
})
