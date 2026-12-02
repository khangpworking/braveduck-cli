import { useEffect, useState } from 'react'

/** The board's phone layout: one screen at a time below this width. */
export const PHONE = '(max-width: 760px)'

/** Whether the phone layout applies now; follows the window's width. */
export function usePhone() {
  const [phone, setPhone] = useState(() => window.matchMedia(PHONE).matches)
  useEffect(() => {
    const m = window.matchMedia(PHONE)
    const on = () => setPhone(m.matches)
    m.addEventListener('change', on)
    return () => m.removeEventListener('change', on)
  }, [])
  return phone
}
