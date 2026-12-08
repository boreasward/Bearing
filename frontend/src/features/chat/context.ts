// The "[TICKER · 计划 #id] " prefixes a question can start with.
export type ContextChip = { ticker: string; id: number | null }

export const chipLabel = (chip: ContextChip) => `${chip.ticker}${chip.id === null ? '' : ` · 计划 #${chip.id}`}`

export const formatPrefix = (chips: ContextChip[]) => chips.map((chip) => `[${chipLabel(chip)}] `).join('')

export function parsePrefix(text: string): { chips: ContextChip[]; rest: string } {
  const chips: ContextChip[] = []
  let rest = text
  // Ticker symbols start with a letter; other bracketed text and numbered lists stay literal.
  const prefix = /^\[([A-Z][A-Z0-9.\-^=]*)(?: · 计划 #([1-9]\d*))?\] /
  for (let match = rest.match(prefix); match; match = rest.match(prefix)) {
    const id = match[2] ? Number(match[2]) : null
    if (id !== null && !Number.isSafeInteger(id)) break
    chips.push({ ticker: match[1], id })
    rest = rest.slice(match[0].length)
  }
  return { chips, rest }
}
