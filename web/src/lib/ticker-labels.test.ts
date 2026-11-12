import { describe, expect, it } from 'vitest'

// Every place that shows a ticker to the reader goes through `tickerLabel(...)`, so the A-share short name appears next to
// the code (v3.4 spec M18). This scans the page sources for a text interpolation of a bare ticker: `{card.ticker}` or
// `{text(row.ticker)}`. Attribute values (`ticker={x.ticker}`), object literals handed to `bringToChat`, `{#each}` keys and
// `<script>` code are not text and never match. A genuine non-display use is registered in ALLOWED, `path:match`, with the reason.
const files = import.meta.glob(
  ['/src/lib/{home,views,drawer,chat,shell}/**/*.svelte', '/src/routes/*.svelte', '!/src/routes/UiGallery.svelte', '!/src/**/*.test.svelte'],
  { query: '?raw', import: 'default', eager: true },
) as Record<string, string>

const ALLOWED = new Map<string, string>([])

// `{ … ticker }` right after text, not after `=` (an attribute) and not `tickerLabel(…)` itself.
const BARE = /(?<![=\w])\{\s*(?![A-Za-z_]*[Ll]abel\()(?:[A-Za-z_]+\()?[\w$.?]*\bticker\s*\)?\s*\}/g

function markup(source: string): string {
  return source.replace(/<script\b[\s\S]*?<\/script>/g, '')
}

describe('页面里显示的代码', () => {
  it('扫描没有落空：能找到页面源码，匹配式能识别裸代码并放过 tickerLabel', () => {
    expect(Object.keys(files).length).toBeGreaterThan(30)
    expect(Object.keys(files).some(path => path.endsWith('/home/TodayActions.svelte'))).toBe(true)
    for (const bare of ['<span>{card.ticker}</span>', '<li>{row.ticker}：R</li>', '{text(position.ticker)}', '{ a.ticker }'])
      expect(bare.match(BARE), bare).not.toBeNull()
    for (const fine of ['{tickerLabel(card.ticker)}', '{tickerLabel(text(a.ticker))}', 'ticker={card.ticker}', "{#each rows as row (row.ticker)}", '{row.etf}', 'bringToChat({ kind: "plan", ticker: card.ticker })'])
      expect(fine.match(BARE), fine).toBeNull()
  })
  it('都经 tickerLabel', () => {
    const offenders: Record<string, string[]> = {}
    for (const [path, source] of Object.entries(files)) {
      const bare = [...markup(source).matchAll(BARE)].map(match => match[0]).filter(match => !ALLOWED.has(`${path}:${match}`))
      if (bare.length) offenders[path] = bare
    }
    expect(offenders).toEqual({})
  })
  it('ALLOWED 里的每一条都写了原因，并且仍然对应源码里的一处', () => {
    for (const [key, reason] of ALLOWED) {
      expect(reason.trim(), key).not.toBe('')
      const at = key.indexOf(':')
      const source = files[key.slice(0, at)]
      expect(source, key).toBeDefined()
      expect(markup(source).includes(key.slice(at + 1)), key).toBe(true)
    }
  })
})
