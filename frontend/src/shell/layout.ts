// The layout choices of the user (same storage keys as web/).
import { useSyncExternalStore } from 'react'

export type DrawerPane = 'dash' | 'market' | 'jobs' | 'tools'
export type NavSegment = 'quick' | 'chats'
export type Layout = { navCollapsed: boolean; navSegment: NavSegment; drawer: DrawerPane | 'closed' }

function read(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function write(key: string, value: string | null): void {
  try {
    if (value === null) localStorage.removeItem(key)
    else localStorage.setItem(key, value)
  } catch {
    // storage can be disabled; the choice still holds for this page view
  }
}

function load(): Layout {
  const drawer = read('ws.drawer')
  return {
    navCollapsed: read('ws.nav.collapsed') === '1',
    navSegment: read('ws.nav.segment') === 'chats' ? 'chats' : 'quick',
    drawer: drawer === 'market' || drawer === 'jobs' || drawer === 'tools' || drawer === 'closed' ? drawer : 'dash',
  }
}

let current = load()
const listeners = new Set<() => void>()

function set(next: Partial<Layout>): void {
  current = { ...current, ...next }
  for (const listener of listeners) listener()
}

export function useLayout(): Layout {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener)
      return () => listeners.delete(listener)
    },
    () => current,
  )
}

export function resetLayout(): void {
  set(load())
}

export function toggleNav(): void {
  set({ navCollapsed: !current.navCollapsed })
  write('ws.nav.collapsed', current.navCollapsed ? '1' : null)
}

export function setSegment(segment: NavSegment): void {
  set({ navSegment: segment })
  write('ws.nav.segment', segment)
}

export function toggleDrawer(pane: DrawerPane): void {
  set({ drawer: current.drawer === pane ? 'closed' : pane })
  write('ws.drawer', current.drawer)
}

export function closeDrawer(): void {
  if (current.drawer !== 'closed') toggleDrawer(current.drawer)
}

export const PANE_TITLES: Record<DrawerPane, string> = { dash: '仪表', market: '行情', jobs: '定时任务', tools: '工具' }
