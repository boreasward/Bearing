import { get } from './api'
import { activeMarket } from './markets.svelte'

// A-share short names (v3.4 spec M18): `GET /api/names` -> `{ names: { ticker: name } }`. Only the A-share market has them;
// the US market never fetches, and `tickerLabel` returns the bare ticker there and for any ticker without a name.
const state = $state<{ map: Record<string, string> }>({ map: {} })
let request = 0

export const names = {
  get map(): Record<string, string> { return state.map },
}

function parse(value: unknown): Record<string, string> | null {
  if (typeof value !== 'object' || value === null) return null
  const raw = (value as { names?: unknown }).names
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) return null
  const parsed: Record<string, string> = {}
  for (const [ticker, name] of Object.entries(raw)) if (typeof name === 'string' && name !== '') parsed[ticker] = name
  return parsed
}

/** Fetch the short names of the current market. A failed request or an unexpected shape keeps what is there (empty after
 * `resetNames`); an answer that arrives after a reset, a newer load or a market change is dropped. */
export async function loadNames(): Promise<void> {
  const current = ++request
  const opened = activeMarket.code
  if (opened !== 'cn') return
  let parsed: Record<string, string> | null
  try { parsed = parse(await get<unknown>('/api/names')) } catch { return }
  if (current !== request || activeMarket.code !== opened || parsed === null) return
  state.map = parsed
}

export function resetNames(): void {
  ++request
  state.map = {}
}

/** `600089.SH 特变电工` on the A-share market when the name is known, the bare ticker otherwise. */
export function tickerLabel(ticker: string): string {
  const name = activeMarket.code === 'cn' ? state.map[ticker] : undefined
  return name ? `${ticker} ${name}` : ticker
}
