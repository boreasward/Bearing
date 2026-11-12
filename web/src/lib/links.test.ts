import { expect, it } from 'vitest'

const files = import.meta.glob('/src/lib/**/*.svelte', { query: '?raw', import: 'default', eager: true }) as Record<string, string>

it('扫到了页面源码', () => {
  expect(Object.keys(files).length).toBeGreaterThan(50)
})
// 写死的 `#plans/12` 一类链接会让 A 股下的用户一点就悄悄回到美股：站内链接都要经 hrefOf 带上当前市场
it('页面里的站内链接都经 hrefOf', () => {
  for (const [path, src] of Object.entries(files))
    expect(src, path).not.toMatch(/href=["`{]*#(today|account|market|plans|research|retrospect|jobs|chat)|`#(plans|research|chat)\//)
})
