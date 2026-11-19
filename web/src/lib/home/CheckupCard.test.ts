import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/svelte'
import CheckupCard from './CheckupCard.svelte'
import { CHECKUP, DETAIL, PLAN } from './watch-fixtures'

afterEach(cleanup)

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
})
