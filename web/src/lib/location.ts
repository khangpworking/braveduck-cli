// The location window's pin. One state instead of two flags:
//
//	none    nothing picked yet (or the saved location has no point)
//	saved   the location saved on the server, unchanged
//	picked  a place picked here (this browser's location, a search, the map)
//
// Picking always moves to "picked"; Save sends the pin's place. A location
// fix arrives up to 15 s after it was asked for: it lands only if the pin
// is still the one it was asked from (fixMayLand).
import type { Location, Place } from './settings'
import { DefaultMaxKM } from './gen/service'

export type Pin = { from: 'none' } | { from: 'saved' | 'picked'; place: Place }

/** The pin the window opens with. */
export function savedPin(saved: Location): Pin {
  return saved.set && saved.lat !== undefined && saved.lng !== undefined
    ? { from: 'saved', place: { lat: saved.lat, lng: saved.lng, label: saved.label ?? '' } }
    : { from: 'none' }
}

export const pinPlace = (pin: Pin): Place | null => (pin.from === 'none' ? null : pin.place)

/** The max commute field as the window opens: the saved one, else the default. */
export const maxKmField = (saved: Location) => String(saved.max_km || DefaultMaxKM)

/** The max commute Save sends: the typed number when it is 1 to 500 km
 * (R-LOC02), else null and Save asks for one. (0 would mean "keep the old
 * one" to the server, so a blank field never becomes 0.) */
export function maxKmToSend(field: string): number | null {
  const v = field.trim() === '' ? NaN : Number(field)
  return v >= 1 && v <= 500 ? v : null
}

/** Whether a location fix may set the pin: only if nothing was picked since
 * it was asked for (the pin is the same one). */
export const fixMayLand = (now: Pin, asked: Pin): boolean => now === asked
