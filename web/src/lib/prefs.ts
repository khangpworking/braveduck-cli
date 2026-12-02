// Screen preferences kept in this browser (localStorage). Each has one key
// and a closed set of values; anything else stored (or blocked storage)
// reads as the fallback.
//
//	braveduck.menu          open | folded      the side menu
//	braveduck.sort.<lane>   a SortKey          the list order, per lane
//	braveduck.lang          vi | en            the board's language
//	braveduck-board         panel sizes        written by the panel library
export const PREF = {
  menu: 'braveduck.menu',
  sort: (view: string) => `braveduck.sort.${view}`,
  lang: 'braveduck.lang',
  layout: 'braveduck-board',
} as const

export const MENU = ['open', 'folded'] as const
export type MenuState = (typeof MENU)[number]

type Store = Pick<Storage, 'getItem' | 'setItem'>

const storage = (): Store | null => {
  try {
    return globalThis.localStorage ?? null
  } catch {
    return null
  }
}

/** The stored value when it is one of allowed, else fallback. */
export function readPref<T extends string, F>(key: string, allowed: readonly T[], fallback: F, s: Store | null = storage()): T | F {
  try {
    const v = s?.getItem(key)
    return allowed.includes(v as T) ? (v as T) : fallback
  } catch {
    return fallback
  }
}

/** Stores value; does nothing when storage is blocked. */
export function writePref(key: string, value: string, s: Store | null = storage()) {
  try {
    s?.setItem(key, value)
  } catch {
    // nothing to save to
  }
}
