import { get } from './api'
import { marketOfHash } from './router'

export type MarketCode = 'us' | 'cn'
export interface MarketProfile {
  code: MarketCode; label: string; currency: string; currency_name: string; symbol: string
  timezone: string; tz_label: string; benchmark_label: string; up_color: 'green' | 'red'
  ready: boolean; reason: string | null
}

/** Same values as the backend profiles; used until `GET /api/markets` answers, and whenever it cannot. */
export const BUILTIN_PROFILES: Record<MarketCode, MarketProfile> = {
  us: { code: 'us', label: '美股', currency: 'USD', currency_name: '美元', symbol: '$', timezone: 'America/New_York', tz_label: '美东', benchmark_label: 'SPY', up_color: 'green', ready: true, reason: null },
  cn: { code: 'cn', label: 'A 股', currency: 'CNY', currency_name: '人民币', symbol: '¥', timezone: 'Asia/Shanghai', tz_label: '北京', benchmark_label: '沪深 300', up_color: 'red', ready: true, reason: null },
}

const STORAGE_KEY = 'ws.market'

function read(key: string): string | null {
  try { return localStorage.getItem(key) } catch { return null }
}
function write(key: string, value: string): void {
  try { localStorage.setItem(key, value) } catch { /* Storage can be disabled; the in-memory market still works. */ }
}

export function isMarketCode(v: unknown): v is MarketCode {
  return v === 'us' || v === 'cn'
}

/** A prefixed link names its market; an empty hash (or a bare `#`) restores the stored one; any other link
 * without a prefix is an old link, which is always the US market. */
export function initialMarket(hash: string): MarketCode {
  const linked = marketOfHash(hash)
  if (linked) return linked
  if (hash === '' || hash === '#') {
    const stored = read(STORAGE_KEY)
    return isMarketCode(stored) ? stored : 'us'
  }
  return 'us'
}

const state = $state<{ code: MarketCode; profiles: MarketProfile[] }>({
  code: initialMarket(typeof location === 'undefined' ? '' : location.hash),
  profiles: [{ ...BUILTIN_PROFILES.us }, { ...BUILTIN_PROFILES.cn }],
})

export const activeMarket = {
  get code(): MarketCode { return state.code },
  get profile(): MarketProfile { return state.profiles.find(p => p.code === state.code) ?? BUILTIN_PROFILES[state.code] },
  get profiles(): MarketProfile[] { return state.profiles },
}

function applyColor(): void {
  if (typeof document !== 'undefined') document.documentElement.dataset.up = activeMarket.profile.up_color
}
applyColor()

export function setMarket(code: MarketCode): void {
  state.code = code
  write(STORAGE_KEY, code)
  applyColor()
}

const TEXT_KEYS = ['label', 'currency', 'currency_name', 'symbol', 'timezone', 'tz_label', 'benchmark_label'] as const
function profileOf(value: unknown): MarketProfile | null {
  if (typeof value !== 'object' || value === null) return null
  const v = value as Record<string, unknown>
  if (!isMarketCode(v.code) || typeof v.ready !== 'boolean') return null
  if (v.up_color !== 'green' && v.up_color !== 'red') return null
  if (v.reason !== null && typeof v.reason !== 'string') return null
  if (TEXT_KEYS.some(key => typeof v[key] !== 'string' || v[key] === '')) return null
  return v as unknown as MarketProfile
}

/** Fetch the market profiles. A failed request or an unexpected shape keeps the built-in values; when the
 * current market turns out not to be ready, fall back to the US market. */
export async function loadMarkets(): Promise<void> {
  let list: MarketProfile[]
  try {
    const data = await get<{ markets?: unknown }>('/api/markets')
    if (!Array.isArray(data?.markets) || data.markets.length === 0) return
    const parsed = data.markets.map(profileOf)
    if (parsed.some(p => p === null)) return
    list = parsed as MarketProfile[]
  } catch { return }
  state.profiles = list
  if (!list.some(p => p.code === state.code && p.ready)) setMarket('us')
  else applyColor()
}

/** The long-lived protective sell order: a stop order in the US, a condition order (条件单) in A-share brokers. */
export function stopTerm(): '止损单' | '条件单' {
  return state.code === 'cn' ? '条件单' : '止损单'
}

/** Text written with the US word for the protective sell order, in the current market's word. */
export function withStopTerm(text: string): string {
  return stopTerm() === '止损单' ? text : text.replaceAll('止损单', stopTerm())
}

export function marketHeaders(): { 'X-Market': MarketCode } {
  return { 'X-Market': state.code }
}
