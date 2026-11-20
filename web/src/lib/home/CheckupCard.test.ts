import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/svelte'
import CheckupCard from './CheckupCard.svelte'
import { CHECKUP, DETAIL, PLAN } from './watch-fixtures'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const stubHistory = (body: unknown) => {
  const fetcher = vi.fn(async () => new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } }))
  vi.stubGlobal('fetch', fetcher)
  return fetcher
}
const RUN = { id: 1, through: '2026-11-19', stale: false }

describe('CheckupCard', () => {
  it('lists reasons and key levels with their source', () => {
    render(CheckupCard, { detail: DETAIL })
    const reasons = screen.getByRole('region', { name: '结论' })
    expect(reasons).toHaveTextContent('回调结束')
    expect(reasons).toHaveTextContent('收盘在 50 日线上方，50 日线向上')
    const levels = screen.getByRole('region', { name: '关键价位' })
    const rows = within(levels).getAllByRole('listitem')
    // 上方由远到近、收盘、下方由近到远
    expect(rows.map(row => row.textContent?.replace(/\s+/g, ' ').trim())).toEqual([
      '$131.40 52 周高点',
      '$124.90 缺口上沿 · 2026-10-28',
      '$118.60 波段高点 · 2026-11-05',
      '$115.00 今天收盘',
      '$112.30 20 日线',
      '$110.20 波段低点 · 2026-11-12',
    ])
  })

  it('shows the plan with three targets and the short-of-room note', async () => {
    const { rerender } = render(CheckupCard, { detail: DETAIL })
    const plan = screen.getByRole('region', { name: '买入计划' })
    expect(plan).toHaveTextContent('入场区间 $114.20–$116.40')
    expect(plan).toHaveTextContent('止损 $109.60')
    expect(plan).toHaveTextContent('第一目标位 $118.60 波段高点')
    expect(plan).toHaveTextContent('第二目标位 $124.90 缺口上沿')
    expect(plan).toHaveTextContent('第三目标位 $131.40 52 周高点')
    expect(plan).toHaveTextContent('12 股')
    expect(plan).not.toHaveTextContent('钱不够')
    await rerender({ detail: { ...DETAIL, plan: { ...PLAN, short: true, short_amount: '1234.50' } } })
    const again = screen.getByRole('region', { name: '买入计划' })
    expect(again).toHaveTextContent('钱不够')
    expect(again).toHaveTextContent('差 $1234.50')
  })

  it('has no price or share inputs', () => {
    render(CheckupCard, { detail: DETAIL })
    expect(screen.queryAllByRole('textbox')).toHaveLength(0)
    expect(screen.queryAllByRole('spinbutton')).toHaveLength(0)
  })

  it('explains a buy signal without a plan and a day without a signal', async () => {
    const { rerender } = render(CheckupCard, { detail: { ...DETAIL, plan: null } })
    expect(screen.getByRole('region', { name: '买入计划' })).toHaveTextContent('还没有计划')
    await rerender({ detail: { ...DETAIL, plan: null, checkup: { ...CHECKUP, signals: [] }, stats: [] } })
    expect(screen.getByRole('region', { name: '买入计划' })).toHaveTextContent('没有买入信号')
  })

  it('shows no_bar and insufficient states', () => {
    const empty = { ...CHECKUP, close: null, atr: null, levels: { above: [], below: [] }, signals: [], reasons: ['当天缺日线'] }
    const noBar = render(CheckupCard, { detail: { ...DETAIL, plan: null, stats: [], checkup: { ...empty, status: 'no_bar' as const, trend: 'insufficient', trend_text: '数据不足' } } })
    expect(screen.getByText('缺日线', { selector: '[data-slot="badge"]' })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: '关键价位' })).toBeNull()
    noBar.unmount()
    render(CheckupCard, { detail: { ...DETAIL, plan: null, stats: [], checkup: { ...empty, status: 'insufficient' as const, trend: 'insufficient', trend_text: '数据不足', reasons: ['日线不足 120 根'] } } })
    expect(screen.getAllByText('数据不足', { selector: '[data-slot="badge"]' }).length).toBeGreaterThan(0)
    expect(screen.queryByText('缺日线')).toBeNull()
    expect(screen.queryByRole('region', { name: '关键价位' })).toBeNull()
  })

  it('shows the background without triggering anything', () => {
    render(CheckupCard, { detail: DETAIL })
    const background = screen.getByRole('region', { name: '背景' })
    expect(background).toHaveTextContent('PE 31.0')
    expect(background).toHaveTextContent('62%')
    expect(background).toHaveTextContent('2026-12-08')
    expect(background).toHaveTextContent('12 个交易日')
    expect(background).toHaveTextContent('2026Q3')
    expect(background).toHaveTextContent('+18.0%')
    expect(background).toHaveTextContent('半导体')
  })

  it('says 今天 when the earnings are today', () => {
    render(CheckupCard, { detail: { ...DETAIL, checkup: { ...CHECKUP, background: { ...CHECKUP.background, earnings: { ...CHECKUP.background.earnings, sessions_to: 0 } } } } })
    const background = screen.getByRole('region', { name: '背景' })
    expect(background).toHaveTextContent('（今天）')
    expect(background).not.toHaveTextContent('0 个交易日后')
  })

  it('renders identical reasons and notes without a duplicate-key error', () => {
    render(CheckupCard, { detail: { ...DETAIL, checkup: { ...CHECKUP, reasons: ['同一句', '同一句'] }, plan: { ...PLAN, warnings: ['上方有近阻力', '上方有近阻力'] } } })
    expect(screen.getAllByText('同一句')).toHaveLength(2)
    expect(screen.getAllByText('上方有近阻力')).toHaveLength(2)
  })

  it('says loss and no data for the valuation', () => {
    const loss = render(CheckupCard, { detail: { ...DETAIL, checkup: { ...CHECKUP, background: { ...CHECKUP.background, pe: { status: 'loss', pe: null, low: null, high: null, position: null } } } } })
    expect(screen.getByRole('region', { name: '背景' })).toHaveTextContent('亏损，无 PE')
    loss.unmount()
    render(CheckupCard, { detail: { ...DETAIL, checkup: { ...CHECKUP, background: { ...CHECKUP.background, pe: { status: 'no_data', pe: null, low: null, high: null, position: null } } } } })
    expect(screen.getByRole('region', { name: '背景' })).toHaveTextContent('无数据')
  })

  it('shows the scoring of the signal kinds on the stock', () => {
    render(CheckupCard, { detail: DETAIL })
    expect(screen.getByRole('region', { name: '该信号的计分' })).toHaveTextContent('样本不足')
  })

  it('lists the stock\'s own historical signals with a count, and no rate or average', async () => {
    const fetcher = stubHistory({
      status: 'ok', note: null, run: RUN, total: 14,
      rows: [
        { session: '2025-06-03', kinds_text: ['整理突破'], status: 'exited', status_text: '已结束', r_net: '-1.03', sessions_held: 4, exit_reason_text: '初始止损' },
        { session: '2025-03-11', kinds_text: ['回调结束', '整理突破'], status: 'unfinished', status_text: '进行中', r_net: null, sessions_held: null, exit_reason_text: null },
      ],
    })
    render(CheckupCard, { detail: DETAIL })
    const block = await screen.findByRole('region', { name: '这只股票的历史信号' })
    await within(block).findByRole('table')
    expect(fetcher).toHaveBeenCalledWith('/api/backtest/history?ticker=AAAA', expect.anything())
    const rows = within(block).getAllByRole('row').slice(1).map(row => row.textContent?.replace(/\s+/g, ' ').trim())
    expect(rows).toEqual(['2025-06-03 整理突破 已结束（初始止损） -1.03 4', '2025-03-11 回调结束、整理突破 进行中 — —'])
    expect(block).toHaveTextContent('共 14 次，上面是最近 2 次 · 回测截至 2026-11-19')
    expect(block.textContent).not.toMatch(/胜率|平均/)
  })

  it('asks for a rerun when the run is more than 90 days old, as the plan card does', async () => {
    const row = { session: '2025-06-03', kinds_text: ['整理突破'], status: 'exited', status_text: '已结束', r_net: '-1.03', sessions_held: 4, exit_reason_text: '初始止损' }
    stubHistory({ status: 'ok', note: null, run: { ...RUN, stale: true }, total: 1, rows: [row] })
    const old = render(CheckupCard, { detail: DETAIL })
    const block = await screen.findByRole('region', { name: '这只股票的历史信号' })
    await within(block).findByRole('table')
    expect(block).toHaveTextContent('回测已超过 90 天，建议重跑')
    old.unmount()
    stubHistory({ status: 'ok', note: null, run: RUN, total: 1, rows: [row] })
    render(CheckupCard, { detail: DETAIL })
    const fresh = await screen.findByRole('region', { name: '这只股票的历史信号' })
    await within(fresh).findByRole('table')
    expect(fresh.textContent).not.toContain('建议重跑')
  })

  it('says so when the stock was replayed but never fired a buy signal', async () => {
    stubHistory({ status: 'ok', note: null, run: RUN, total: 0, rows: [] })
    render(CheckupCard, { detail: DETAIL })
    expect(await screen.findByText('回测区间里这只股票没有出现过买入信号')).toBeInTheDocument()
    expect(screen.queryByRole('table', { name: '历史信号' })).toBeNull()
  })

  it('shows the note when the last run does not contain the stock', async () => {
    stubHistory({ status: 'insufficient', note: '上次回测不含这只股票，重跑后才有', run: RUN, total: 0, rows: [] })
    render(CheckupCard, { detail: DETAIL })
    expect(await screen.findByText('上次回测不含这只股票，重跑后才有')).toBeInTheDocument()
  })

  it('history without a run does not print undefined', async () => {
    stubHistory({
      status: 'ok', note: null, run: null, total: 1,
      rows: [{ session: '2025-06-03', kinds_text: ['整理突破'], status: 'exited', status_text: '已结束', r_net: '-1.03', sessions_held: 4, exit_reason_text: '初始止损' }],
    })
    render(CheckupCard, { detail: DETAIL })
    const block = await screen.findByRole('region', { name: '这只股票的历史信号' })
    await within(block).findByRole('table')
    expect(block.textContent).not.toContain('undefined')
    expect(block).toHaveTextContent('共 1 次')
  })
})
