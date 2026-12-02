// The location window's pin. One state instead of two flags:
//
//	none    nothing picked yet (or the saved location has no point)
//	saved   the location saved on the server, unchanged
//	picked  a place picked here (this browser's location, a search, the map)
//
// Picking always moves to "picked"; Save sends the pin's place.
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

/** The max commute Save sends: the typed number, 0 when blank or not a number. */
export const maxKmToSend = (field: string) => Number(field) || 0
