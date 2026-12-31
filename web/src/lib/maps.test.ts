import { expect, test } from 'vitest'
import { mapsEmbedUrl, mapsSearchUrl, workAddress } from './maps'

test('embed URL carries only the workplace address and the key', () => {
  const u = mapsEmbedUrl('AIza-test_key', 'Quận 1, TP. Hồ Chí Minh')
  expect(u.startsWith('https://www.google.com/maps/embed/v1/place?')).toBe(true)
  const p = new URL(u).searchParams
  expect(p.get('key')).toBe('AIza-test_key')
  expect(p.get('q')).toBe('Quận 1, TP. Hồ Chí Minh')
  expect([...p.keys()].sort()).toEqual(['key', 'q'])
})

test('no key or no address means no embed; the link fallback still works', () => {
  expect(mapsEmbedUrl('', 'Quận 1')).toBe('')
  expect(mapsEmbedUrl('AIza-test_key', '  ')).toBe('')
  expect(mapsSearchUrl('Quận 1, TP. Hồ Chí Minh')).toBe(
    'https://www.google.com/maps/search/?api=1&query=Qu%E1%BA%ADn+1%2C+TP.+H%E1%BB%93+Ch%C3%AD+Minh',
  )
  expect(mapsSearchUrl('')).toBe('')
  expect(workAddress('ab')).toBe('')
  expect(workAddress('x'.repeat(301))).toBe('')
})
