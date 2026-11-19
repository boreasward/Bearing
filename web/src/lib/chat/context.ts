import type { ContextChip } from '$lib/views/context'
export type { ContextChip } from '$lib/views/context'

export function formatPrefix(chips: ContextChip[]): string {
  return chips.map(chip => `[${chip.ticker}${chip.kind === 'ticker' ? '' : ` · 计划 #${chip.id}`}] `).join('')
}

export function parsePrefix(text: string): { chips: ContextChip[]; rest: string } {
  const chips: ContextChip[] = []
  let rest = text
  // Ticker symbols start with a letter; arbitrary bracketed text and numbered lists stay literal.
  const prefix = /^\[([A-Z][A-Z0-9.\-^=]*)(?: · 计划 #([1-9]\d*))?\] /
  for (let match = rest.match(prefix); match; match = rest.match(prefix)) {
    const id = match[2] ? Number(match[2]) : null
    if (id !== null && !Number.isSafeInteger(id)) break
    chips.push({ kind: id !== null ? 'plan' : 'ticker', ticker: match[1], id })
    rest = rest.slice(match[0].length)
  }
  return { chips, rest }
}
