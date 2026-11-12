import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen } from '@testing-library/svelte'
import MarketCard from './MarketCard.svelte'
import { fixture, meta } from '../test-fixtures'
import type { MarketData } from '$lib/stores/types'
import { setMarket } from '$lib/markets.svelte'
const data = { ...(fixture('get_market') as MarketData), watch: [{ ticker: 'MU', last_close: null, prev_close: null, change_pct: null, source: 'research' as const, plan_id: null, research_id: 1 }] }
afterEach(cleanup)
it.each([['risk_on','进攻'],['neutral','中性'],['risk_off','防守'],['insufficient','样本不足']])('regime %s', (label, text) => {
 render(MarketCard, { data: { ...data, label }, meta }); expect(screen.getByText(text)).toBeInTheDocument()
})
it.each([['strong','强'],['mixed','混合'],['weak','弱']])('ETF %s', (state, text) => {
 render(MarketCard, { data: { ...data, etf_table: [{ ...data.etf_table[0], state }] }, meta }); expect(screen.getByText(text)).toBeInTheDocument()
})
it('full renders macro, watch links and missing changes', () => {
 const { container } = render(MarketCard, { data, meta, full: true })
 expect(screen.getByText('宏观')).toBeInTheDocument(); expect(screen.getByText('关注的标的')).toBeInTheDocument()
 expect(container).toHaveTextContent('DGS10'); expect(container).toHaveTextContent('没算')
 expect(screen.getByRole('link', { name: '研究 #1' })).toHaveAttribute('href', '#research/1')
})
it('defaults to six ETFs and omits absent calculation version', () => {
 const { container } = render(MarketCard, { data: { ...data, calc_version: null, etf_table: Array.from({ length: 9 }, (_, n) => ({ ...data.etf_table[0], etf: `ETF${n}` })) }, meta })
 expect(screen.queryByText('ETF6')).toBeNull(); expect(screen.queryByText('宏观')).toBeNull()
 expect(container.querySelector('[data-slot="source-line"]')).toHaveTextContent('call:7')
 expect(container.querySelector('[data-slot="source-line"]')).not.toHaveTextContent('regime-v3')
})
it('brief shows that day\'s snapshot without watch, macro or row actions', () => {
 const etf_table = Array.from({ length:8 }, (_, index) => ({ ...data.etf_table[0], etf:`ETF${index}`, rs20:(8-index)/100 }))
 const snapshot = { ...data, watch:undefined, session:'2026-11-06', etf_table }
 const { container } = render(MarketCard, { data:snapshot, brief:true })
 expect(screen.getByText('行情')).toBeInTheDocument(); expect(screen.queryByText('市场温度')).toBeNull()
 expect(container).toHaveTextContent('中性'); expect(container).toHaveTextContent('2026-11-06')
 expect(container).toHaveTextContent('50 日'); expect(container).toHaveTextContent('200 日'); expect(container).toHaveTextContent('52 周新高 / 新低'); expect(container).toHaveTextContent('SPY 20 日')
 const rows = Array.from(container.querySelectorAll('[aria-label="板块 ETF"] tbody tr'))
 expect(rows).toHaveLength(etf_table.length)
 expect(rows.map(row => row.querySelector('td')?.textContent?.trim())).toEqual(etf_table.map(row => row.etf))
 expect(container).not.toHaveTextContent('带进对话'); expect(container).not.toHaveTextContent('关注的标的'); expect(container).not.toHaveTextContent('宏观'); expect(container).not.toHaveTextContent('领涨')
 expect(screen.getByRole('link', { name:'打开完整行情 ›' })).toHaveAttribute('href', '#market')
 expect(container.querySelector('[data-slot="source-line"]')).toBeNull()
 expect(container).toHaveTextContent('口径 regime-v3')
})
it('watch percentage points are not multiplied by one hundred', () => {
 const { container } = render(MarketCard, { data:{ ...data, watch:[{ ...data.watch[0], change_pct:'-3.80' }] }, full:true })
 expect(container).toHaveTextContent('-3.80%'); expect(container).not.toHaveTextContent('-380.00%')
})
it('pane independently renders all rows and sorts RS20 without mutating snapshot', async () => {
 const { fireEvent, within } = await import('@testing-library/svelte')
 const { vi } = await import('vitest')
 const onBring = vi.fn()
 const etf_table = Array.from({ length:9 }, (_, i) => ({ ...data.etf_table[0], etf:`ETF${i}`, rs20:i / 100 }))
 const { container } = render(MarketCard, { data:{ ...data, etf_table }, pane:true, onBring })
 expect(screen.queryByText('宏观')).toBeNull(); expect(screen.queryByText('领涨')).toBeNull()
 expect(within(screen.getByRole('table', { name:'板块 ETF' })).getAllByRole('row')[1]).toHaveTextContent('ETF8')
 expect(etf_table[0].etf).toBe('ETF0')
 await fireEvent.click(within(screen.getByText('MU').closest('tr')!).getByRole('button', { name:'带进对话' }))
 expect(onBring).toHaveBeenCalledOnce(); expect(container).toHaveTextContent('50 日线上方占比')
})
it('brief keeps ETF percentages on one line with a compact table, other forms keep the default table', () => {
 const { container, unmount } = render(MarketCard, { data:{ ...data, watch:undefined }, brief:true })
 const compact = container.querySelector('[aria-label="板块 ETF"]')!.closest('[data-density="compact"]')
 expect(compact).not.toBeNull()
 for (const name of ['[&_[data-slot=table]]:text-xs', '[&_[data-slot=table-cell]]:px-1', '[&_td_.tabular-nums]:whitespace-nowrap']) expect(compact!.className).toContain(name)
 unmount()
 const full = render(MarketCard, { data, meta, full:true })
 expect(full.container.querySelector('[data-density="compact"]')).toBeNull()
})

it('沪深 300 作基准时表头写基准名，美股仍写 SPY', () => {
 const { container, unmount } = render(MarketCard, { data, meta })
 expect(container).toHaveTextContent('SPY 20 日'); unmount()
 setMarket('cn')
 try {
  const cn = render(MarketCard, { data, meta, full: true })
  expect(cn.container).toHaveTextContent('沪深 300 20 日'); expect(cn.container).not.toHaveTextContent('SPY')
 } finally { cleanup(); setMarket('us') }
})

describe('A 股行情卡', () => {
 afterEach(() => { cleanup(); setMarket('us') })
 const cnData = (extra: Record<string, unknown> = {}) => {
  const { spy_ret20: _drop, ...rest } = data
  return { ...rest, benchmark_ret20: 0.0345, macro: { CN10Y2Y: { value: 0.42, obs_date: '2026-11-11', change: 0.03, change_from: '2026-10-14' } }, ...extra } as unknown as MarketData
 }
 it('A 股读 benchmark_ret20，美股读 spy_ret20', () => {
  setMarket('cn')
  const cn = render(MarketCard, { data: cnData(), meta }); expect(cn.container).toHaveTextContent('沪深 300 20 日'); expect(cn.container).toHaveTextContent('3.45%')
  cn.unmount(); setMarket('us')
  const us = render(MarketCard, { data: { ...data, spy_ret20: 0.0123, benchmark_ret20: 0.0777 } as MarketData, meta })
  expect(us.container).toHaveTextContent('1.23%'); expect(us.container).not.toHaveTextContent('7.77%')
 })
 it('A 股的 20 日收益缺失时写「没算」，不拿美股的字段顶替', () => {
  setMarket('cn')
  const { container } = render(MarketCard, { data: cnData({ benchmark_ret20: null, spy_ret20: 0.0999 }), meta, brief: true })
  expect(container).not.toHaveTextContent('9.99%'); expect(container).toHaveTextContent('沪深 300 20 日')
 })
 it('宏观显示「国债期限利差」并注明「信用利差：无数据源」；美股的宏观名称与说明不变', () => {
  setMarket('cn')
  const cn = render(MarketCard, { data: cnData(), meta, full: true })
  expect(cn.container).toHaveTextContent('国债期限利差'); expect(cn.container).not.toHaveTextContent('CN10Y2Y')
  expect(cn.container).toHaveTextContent('信用利差：无数据源'); expect(cn.container).toHaveTextContent('0.42')
  cn.unmount(); setMarket('us')
  const us = render(MarketCard, { data, meta, full: true })
  expect(us.container).toHaveTextContent('DGS10'); expect(us.container).not.toHaveTextContent('信用利差：无数据源')
 })
 it('领涨一行的 ETF 代码与 ETF 列一样带中文简称', async () => {
  const names = await import('$lib/names.svelte')
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ names: { '512480.SH': '半导体ETF', '512880.SH': '证券ETF' } }))))
  setMarket('cn'); await names.loadNames()
  try {
   const etf_table = [{ ...data.etf_table[0], etf: '512480.SH', rs20: 0.05 }, { ...data.etf_table[0], etf: '512880.SH', rs20: 0.04 }]
   const { container } = render(MarketCard, { data: cnData({ etf_table }), meta })
   expect(container).toHaveTextContent('领涨512480.SH 半导体ETF、512880.SH 证券ETF')
  } finally { names.resetNames(); vi.unstubAllGlobals() }
 })
 it('关注的标的在 A 股带中文简称', async () => {
  const names = await import('$lib/names.svelte')
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ names: { '600089.SH': '特变电工' } }))))
  setMarket('cn'); await names.loadNames()
  try {
   const { container } = render(MarketCard, { data: cnData({ watch: [{ ...data.watch[0], ticker: '600089.SH', plan_id: null, research_id: null }] }), meta, full: true })
   expect(container).toHaveTextContent('600089.SH 特变电工')
  } finally { names.resetNames(); vi.unstubAllGlobals() }
 })
})
