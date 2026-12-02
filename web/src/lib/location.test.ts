import { expect, test } from 'vitest'
import { maxKmField, maxKmToSend, pinPlace, savedPin } from './location'
import type { Location } from './settings'

const loc = (o: Partial<Location>) => ({ set: false, max_km: 0, ...o }) as Location

test('the window opens on the saved pin, or none', () => {
  expect(savedPin(loc({ set: true, lat: 10.7, lng: 106.6, label: 'Q1' }))).toEqual({ from: 'saved', place: { lat: 10.7, lng: 106.6, label: 'Q1' } })
  expect(savedPin(loc({ set: true }))).toEqual({ from: 'none' })
  expect(savedPin(loc({ lat: 1, lng: 2 }))).toEqual({ from: 'none' })
  expect(pinPlace({ from: 'none' })).toBeNull()
})

test('max commute: saved or the default of 10; blank sends 0', () => {
  expect(maxKmField(loc({ max_km: 25 }))).toBe('25')
  expect(maxKmField(loc({}))).toBe('10')
  expect(maxKmToSend('12')).toBe(12)
  expect(maxKmToSend('')).toBe(0)
})
