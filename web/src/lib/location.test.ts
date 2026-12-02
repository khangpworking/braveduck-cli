import { expect, test } from 'vitest'
import { fixMayLand, maxKmField, maxKmToSend, pinPlace, savedPin, type Pin } from './location'
import type { Location } from './settings'

const loc = (o: Partial<Location>) => ({ set: false, max_km: 0, ...o }) as Location

test('the window opens on the saved pin, or none', () => {
  expect(savedPin(loc({ set: true, lat: 10.7, lng: 106.6, label: 'Q1' }))).toEqual({ from: 'saved', place: { lat: 10.7, lng: 106.6, label: 'Q1' } })
  expect(savedPin(loc({ set: true }))).toEqual({ from: 'none' })
  expect(savedPin(loc({ lat: 1, lng: 2 }))).toEqual({ from: 'none' })
  expect(pinPlace({ from: 'none' })).toBeNull()
})

// Leftovers 2026-12-03: a blank or out-of-range max commute is not sent as
// 0 (which the server reads as "keep the old one"); Save asks for a number.
test('max commute: saved or the default of 10; only 1 to 500 is sent', () => {
  expect(maxKmField(loc({ max_km: 25 }))).toBe('25')
  expect(maxKmField(loc({}))).toBe('10')
  expect(maxKmToSend('12')).toBe(12)
  expect(maxKmToSend(' 7 ')).toBe(7)
  for (const bad of ['', '  ', 'abc', '0', '-3', '501']) expect(maxKmToSend(bad)).toBeNull()
})

// Leftovers 2026-12-03: a location fix that arrives after the user picked
// another place does not replace it.
test('a late location fix lands only on the pin it was asked from', () => {
  const asked: Pin = { from: 'none' }
  expect(fixMayLand(asked, asked)).toBe(true)
  const picked: Pin = { from: 'picked', place: { lat: 1, lng: 2, label: 'Q1' } }
  expect(fixMayLand(picked, asked)).toBe(false)
})
