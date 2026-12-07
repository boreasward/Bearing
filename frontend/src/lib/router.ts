export type ViewName = 'today' | 'account' | 'market' | 'plans' | 'watch' | 'retrospect' | 'backtest' | 'jobs'
// A view route carries a plan id (`#plans/12`), a ticker (`#watch/AAAA`) or nothing.
export type Route =
  | { kind: 'chat'; chatId: string | null }
  | { kind: 'view'; view: Exclude<ViewName, 'watch'>; id: number | null }
  | { kind: 'view'; view: 'watch'; id: string | null }
  | { kind: 'gallery' }

const views = new Set<string>(['today', 'account', 'market', 'plans', 'watch', 'retrospect', 'backtest', 'jobs'])
// Tickers start with a letter; the same shape the chat context chips accept.
const TICKER = /^[A-Z][A-Z0-9.\-^=]*$/

export function parseHash(hash: string): Route {
  const path = hash.replace(/^#/, '').split('?')[0]
  const home: Route = { kind: 'chat', chatId: null }
  if (path === '_ui') return { kind: 'gallery' }
  const [name, value, extra] = path.split('/')
  if (extra !== undefined) return home
  if (name === 'chat' && value) {
    try { return { kind: 'chat', chatId: decodeURIComponent(value) } } catch { return home }
  }
  if (!views.has(name)) return home
  if (value === undefined) return name === 'watch' ? { kind: 'view', view: 'watch', id: null } : { kind: 'view', view: name as Exclude<ViewName, 'watch'>, id: null }
  if (name === 'plans' && /^[1-9]\d*$/.test(value) && Number.isSafeInteger(Number(value))) {
    return { kind: 'view', view: 'plans', id: Number(value) }
  }
  if (name === 'watch') {
    try {
      const ticker = decodeURIComponent(value).toUpperCase()
      if (TICKER.test(ticker)) return { kind: 'view', view: 'watch', id: ticker }
    } catch { return home }
  }
  return home
}

export function hrefOf(route: Route): string {
  if (route.kind === 'gallery') return '#_ui'
  if (route.kind === 'chat') return route.chatId ? `#chat/${encodeURIComponent(route.chatId)}` : '#'
  if (route.view === 'watch') return `#watch${route.id === null ? '' : `/${encodeURIComponent(route.id)}`}`
  return `#${route.view}${route.id === null ? '' : `/${route.id}`}`
}
