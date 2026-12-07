import { useCallback, useSyncExternalStore } from 'react'

/** Below Tailwind's `md` breakpoint (768px). */
export const NARROW_QUERY = '(max-width: 767px)'

function mediaList(query: string): MediaQueryList | null {
  try {
    return window.matchMedia?.(query) ?? null
  } catch {
    return null
  }
}

/** Whether the media query matches; without matchMedia (jsdom, old browsers) it never does (the desktop layout). */
export function useMedia(query: string): boolean {
  const subscribe = useCallback(
    (update: () => void) => {
      const list = mediaList(query)
      list?.addEventListener?.('change', update)
      return () => list?.removeEventListener?.('change', update)
    },
    [query],
  )
  return useSyncExternalStore(subscribe, () => Boolean(mediaList(query)?.matches))
}
