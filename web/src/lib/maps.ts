// Google Maps for a job's workplace address — and only that address.
// The user's home location is never put in these URLs, and the board
// loads the embed iframe only after the user taps (see JobDetail), so
// nothing reaches Google on page load.

/** A workplace address worth sending to Maps, or '' when there is none. */
export const workAddress = (location: string): string => {
  const a = location.trim()
  return a.length >= 3 && a.length <= 300 ? a : ''
}

/**
 * The Maps Embed API URL for an address. key is the owner's browser key,
 * restricted in Google Cloud to this board's referrer(s) and to the Maps
 * Embed API only; '' when unconfigured (use mapsSearchUrl instead).
 */
export const mapsEmbedUrl = (key: string, address: string): string => {
  const a = workAddress(address)
  if (!key || !a) return ''
  const q = new URLSearchParams({ key, q: a })
  return `https://www.google.com/maps/embed/v1/place?${q.toString()}`
}

/** The no-key fallback: a plain Google Maps search link for the address. */
export const mapsSearchUrl = (address: string): string => {
  const a = workAddress(address)
  if (!a) return ''
  const q = new URLSearchParams({ api: '1', query: a })
  return `https://www.google.com/maps/search/?${q.toString()}`
}
