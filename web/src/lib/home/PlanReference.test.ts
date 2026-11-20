import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, waitFor } from '@testing-library/svelte'
import PlanReference from './PlanReference.svelte'
import type { BacktestReference } from './types'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })

// 形状来自 task 4 报告里 GET /api/backtest/reference?plan_id=N 的 ok 案例；数字是编的。
const OK: BacktestReference = {
  status: 'ok',
  note: null,
  run: { id: 1, through: '2026-11-19', stale: false },
  kind: 'pullback_end',
  kind_text: '回调结束',
  level: 'kind_regime_industry',
  level_text: '回调结束 × 进攻 × 电子',
  optimistic: false,
  stats: {
    signals: 132, filled: 96, fill_rate: '0.727', tickers: 41, months: 37,
    win_rate: '0.430', avg_r: '0.52', median_r: '-0.31', q1_r: '-1.02', q3_r: '1.45', payoff: '2.90',
    max_losing_streak: 7, hold_median: 18, hold_q1: 6, hold_q3: 41,
    exits: { initial_stop: '0.48', trailing_stop: '0.27', trend_broken: '0.21', cap: '0.04' },
    targets: { t1: '0.52', t2: '0.31', t3: '0.17' },
    ret: { '5': '0.012', '10': '0.019', '20': '0.031' },
  },
  control: { level_text: '进攻 × 电子', filled: 310, avg_r: '0.12', ret20: '0.011', edge_r: '0.40', edge_ret20: '0.020' },
  others: [
    { kind: 'range_breakout', kind_text: '整理突破', level: 'kind_industry', level_text: '整理突破 × 电子', signals: 410, avg_r: '0.11' },
    { kind: 'oversold_base', kind_text: '超跌企稳', level: null, level_text: null, signals: 25, avg_r: null },
  ],
}

function stub(body: unknown, status = 200) {
  const fetcher = vi.fn(async () => json(body, status))
  vi.stubGlobal('fetch', fetcher)
  return fetcher
}

describe('PlanReference', () => {
  it('ok 时显示分组层级、截止日和各个数字', async () => {
    const fetcher = stub(OK)
    const { container } = render(PlanReference, { planId: 41 })
    await screen.findByText(/回调结束 × 进攻 × 电子/)
    expect(fetcher).toHaveBeenCalledWith('/api/backtest/reference?plan_id=41', expect.anything())
    const text = container.textContent?.replace(/\s+/g, ' ') ?? ''
    expect(text).toContain('回调结束 × 进攻 × 电子 · 回测截至 2026-11-19')
    expect(text).toContain('出现 132 次')
    expect(text).toContain('成交率 72.7%')
    expect(text).toContain('已结束 96 笔')
    expect(text).toContain('涉及 41 只股票 · 跨 37 个月')
    expect(text).toContain('胜率 43.0%')
    expect(text).toContain('每笔平均 R 0.52')
    expect(text).toContain('盈亏比 2.90')
    expect(text).toContain('持有天数中位数 18 天')
    expect(text).toContain('R 四分位 -1.02 ~ 1.45')
    expect(text).toContain('最长连亏 7 笔')
    expect(text).toContain('比对照高 0.40 R')
    expect(text).toContain('20 日涨幅比对照高 2.0%')
    expect(text).toContain('对照：进攻 × 电子，已结束 310 笔')
    expect(text).not.toContain('偏乐观')
    expect(text).not.toContain('建议重跑')
  })

  it('others 每个信号一行', async () => {
    stub(OK)
    render(PlanReference, { planId: 41 })
    const list = await screen.findByRole('list', { name: '计划里的其他信号' })
    const rows = Array.from(list.querySelectorAll('li')).map(li => li.textContent?.replace(/\s+/g, ' ').trim())
    expect(rows).toEqual(['整理突破 × 电子：出现 410 次，每笔平均 R 0.11', '超跌企稳：样本不足'])
  })

  it.each([
    ['stale_params', '信号参数已变，需要重跑回测'],
    ['insufficient', '样本不足'],
    ['no_run', '还没有回测结果'],
  ] as const)('%s 时只显示 note', async (status, note) => {
    stub({ ...OK, status, note, run: status === 'no_run' ? null : OK.run, level: null, level_text: null, stats: null, control: null, others: [] })
    const { container } = render(PlanReference, { planId: 41 })
    await screen.findByText(note)
    expect(container.textContent).not.toMatch(/胜率|盈亏比|每笔平均|回测截至/)
  })

  it('超过 90 天时提示重跑；超跌企稳标偏乐观', async () => {
    stub({ ...OK, optimistic: true, kind: 'oversold_base', kind_text: '超跌企稳', run: { ...OK.run, stale: true } })
    const { container } = render(PlanReference, { planId: 41 })
    await screen.findByText('回测已超过 90 天，建议重跑')
    expect(container.textContent).toContain('偏乐观')
    expect(container.textContent).toContain('回测截至 2026-11-19')
  })

  it('盈亏比为空显示 —', async () => {
    stub({ ...OK, stats: { ...OK.stats!, payoff: null }, control: { ...OK.control!, edge_r: null, edge_ret20: null } })
    const { container } = render(PlanReference, { planId: 41 })
    await screen.findAllByText(/回测截至/)
    expect(container.textContent?.replace(/\s+/g, ' ')).toContain('盈亏比 —')
    expect(container.textContent).not.toContain('比对照')
  })

  it('不是由买入信号生成的计划什么都不显示', async () => {
    const fetcher = stub({ ...OK, status: 'insufficient', note: '这份计划不是由买入信号生成的', kind: null, kind_text: null, level: null, level_text: null, stats: null, control: null, others: [] })
    const { container } = render(PlanReference, { planId: 41 })
    await waitFor(() => expect(fetcher).toHaveBeenCalled())
    await waitFor(() => expect(container.querySelector('[data-state="loading"]')).toBeNull())
    expect(container.textContent?.trim()).toBe('')
    expect(container.querySelector('[data-slot="data-block"]')).toBeNull()
  })

  it('ok 但没有 run 时不写 undefined', async () => {
    stub({ ...OK, run: null })
    const { container } = render(PlanReference, { planId: 41 })
    await screen.findByText(/回调结束 × 进攻 × 电子/)
    expect(container.textContent).not.toContain('undefined')
    expect(container.textContent).not.toContain('回测截至')
  })

  it('取数失败不影响外层', async () => {
    stub({ error: 'unknown_plan' }, 404)
    const { container } = render(PlanReference, { planId: 41 })
    await waitFor(() => expect(container.querySelector('[data-state="error"]')).not.toBeNull())
    expect(container.textContent).not.toMatch(/胜率|盈亏比/)
    // 出错态带重试，且不抛到外层
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument()
  })
})
