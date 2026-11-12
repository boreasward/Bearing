import type { MarketCode } from './markets.svelte'

export type ViewName = 'today' | 'account' | 'market' | 'plans' | 'research' | 'retrospect' | 'jobs'
export type Route =
  | { kind: 'chat'; chatId: string | null }
  | { kind: 'view'; view: ViewName; id: number | null }
  | { kind: 'gallery' }

const views = new Set<string>(['today', 'account', 'market', 'plans', 'research', 'retrospect', 'jobs'])

const MARKET_PREFIX = /^(cn|us)(?:\/|$)/

/** The market named by the link's `cn/` or `us/` prefix; links without one (old links, `#`) name none. */
export function marketOfHash(hash: string): MarketCode | null {
  const match = MARKET_PREFIX.exec(hash.replace(/^#/, '').split('?')[0])
  return match ? (match[1] as MarketCode) : null
}

export function parseHash(hash: string): Route {
  const path = hash.replace(/^#/, '').split('?')[0].replace(MARKET_PREFIX, '')
  const home: Route = { kind: 'chat', chatId: null }
  if (path === '_ui') return { kind: 'gallery' }
  const [name, value, extra] = path.split('/')
  if (extra !== undefined) return home
  if (name === 'chat' && value) {
    try { return { kind: 'chat', chatId: decodeURIComponent(value) } } catch { return home }
  }
  if (!views.has(name)) return home
  if (value === undefined) return { kind: 'view', view: name as ViewName, id: null }
  if ((name === 'plans' || name === 'research') && /^[1-9]\d*$/.test(value) && Number.isSafeInteger(Number(value))) {
    return { kind: 'view', view: name, id: Number(value) }
  }
  return home
}

/** In-app link for a route; `us` links carry no prefix (old links stay byte-identical), `cn` ones start `#cn`. */
export function hrefOf(route: Route, market: MarketCode = 'us'): string {
  if (route.kind === 'gallery') return '#_ui'
  const prefix = market === 'us' ? '' : `${market}/`
  if (route.kind === 'chat') return route.chatId ? `#${prefix}chat/${encodeURIComponent(route.chatId)}` : `#${prefix.replace(/\/$/, '')}`
  return `#${prefix}${route.view}${route.id === null ? '' : `/${route.id}`}`
}
