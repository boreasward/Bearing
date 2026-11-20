import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/svelte'
import BacktestView from './BacktestView.svelte'
import type { BacktestPage, BacktestStats } from '$lib/home/types'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })

const STATS: BacktestStats = {
  signals: 132, filled: 96, fill_rate: '0.727', tickers: 41, months: 37,
  win_rate: '0.430', avg_r: '0.52', median_r: '-0.31', q1_r: '-1.02', q3_r: '1.45', payoff: null,
  max_losing_streak: 7, hold_median: 18, hold_q1: 6, hold_q3: 41,
  exits: {}, targets: {}, ret: { '5': '0.012', '10': '0.019', '20': '0.031' },
}
const CONTROL = { level_text: '全部股票', filled: 400, avg_r: '-0.13', ret20: '0.010', edge_r: '0.65', edge_ret20: '0.021' }

// 形状来自 task 4 报告里 GET /api/backtest 的 ok 案例；数字是编的。
const PAGE: BacktestPage = {
  status: 'ok',
  note: null,
  run: {
    id: 1, through: '2026-11-19', stale: false, start: '2016-01-01', pool_as_of: '2026-11-20', pool_size: 521,
    failed: ['XXXX'], finished_at: '2026-11-20T17:03:11.521454+08:00',
    counts: { signals: 19210, controls: 22880, unfinished: 37 }, params: {},
  },
  notes: ['数字来自今天的成分股，偏乐观', '不含 agent 二次确认和财报回避', '规则未经样本外验证'],
  by_kind: [
    { kind: 'pullback_end', kind_text: '回调结束', optimistic: false, stats: STATS, control: CONTROL, live: { count: 4, ret: { '5': '0.025', '10': null, '20': null } } },
    { kind: 'oversold_base', kind_text: '超跌企稳', optimistic: true, stats: null, control: null, live: { count: 0, ret: { '5': null, '10': null, '20': null } } },
  ],
  by_kind_regime: [
    { kind: 'pullback_end', regime: 'risk_on', level_text: '回调结束 × 进攻', stats: STATS },
    { kind: 'pullback_end', regime: 'neutral', level_text: '回调结束 × 中性', stats: null },
  ],
  by_kind_industry: [{ kind: 'pullback_end', industry: '电子', level_text: '回调结束 × 电子', stats: STATS }],
  by_year: [
    { year: 2020, kind: 'pullback_end', signals: 37, filled: 37, avg_r: '0.30' },
    { year: 2021, kind: 'pullback_end', signals: 3, filled: 3, avg_r: null },
  ],
}

function stub(body: unknown, status = 200) {
  const fetcher = vi.fn(async () => json(body, status))
  vi.stubGlobal('fetch', fetcher)
  return fetcher
}

describe('BacktestView', () => {
  it('列出运行信息与三句固定说明', async () => {
    const fetcher = stub(PAGE)
    const { container } = render(BacktestView)
    await screen.findByRole('region', { name: '运行信息' })
    expect(fetcher).toHaveBeenCalledWith('/api/backtest', expect.anything())
    const info = screen.getByRole('region', { name: '运行信息' })
    const text = info.textContent?.replace(/\s+/g, ' ') ?? ''
    expect(text).toContain('回测截至 2026-11-19')
    expect(text).toContain('起算 2016-01-01')
    expect(text).toContain('股票池 521 只（成分股截至 2026-11-20）')
    expect(text).toContain('取不到数据 1 只：XXXX')
    expect(text).toContain('信号 19210 次')
    expect(text).toContain('对照 22880 次')
    expect(text).toContain('未结束 37 笔')
    expect(text).not.toContain('建议重跑')
    const notes = screen.getByRole('list', { name: '固定说明' })
    expect(within(notes).getAllByRole('listitem').map(li => li.textContent)).toEqual(PAGE.notes)
    // 每张表都带层级与截止日
    expect(container.textContent).toContain('按信号类型')
    expect(container.textContent).toContain('信号类型 × 市场环境')
    expect(container.textContent).toContain('信号类型 × 行业')
    expect(container.textContent).toContain('按年份')
  })

  it('总表里对照与实盘计分并排，空值写 —', async () => {
    stub(PAGE)
    render(BacktestView)
    const table = await screen.findByRole('table', { name: '按信号类型' })
    const row = within(table).getByRole('row', { name: /回调结束/ })
    const cells = Array.from(row.querySelectorAll('td')).map(td => td.textContent?.replace(/\s+/g, ' ').trim())
    expect(cells).toContain('96')        // 已结束笔数
    expect(cells).toContain('43.0%')     // 胜率
    expect(cells).toContain('0.52')      // 平均 R
    expect(cells).toContain('—')         // 盈亏比为空
    expect(cells).toContain('全部股票')   // 对照的层级
    expect(cells).toContain('0.65')      // 比对照高
    expect(cells).toContain('4')         // 实盘出现次数
    expect(within(table).getByText('偏乐观')).toBeInTheDocument()
  })

  it('样本不足的格子写「样本不足」', async () => {
    stub(PAGE)
    render(BacktestView)
    await screen.findByRole('region', { name: '运行信息' })
    const kind = within(screen.getByRole('table', { name: '按信号类型' })).getByRole('row', { name: /超跌企稳/ })
    expect(kind).toHaveTextContent('样本不足')
    const regime = within(screen.getByRole('table', { name: '信号类型 × 市场环境' })).getByRole('row', { name: /回调结束 × 中性/ })
    expect(regime).toHaveTextContent('样本不足')
    expect(regime).not.toHaveTextContent('%')
    const year = within(screen.getByRole('table', { name: '按年份' })).getByRole('row', { name: /2021/ })
    expect(year).toHaveTextContent('样本不足')
  })

  it('超过 90 天时提示重跑', async () => {
    stub({ ...PAGE, run: { ...PAGE.run!, stale: true } })
    render(BacktestView)
    await screen.findByText('回测已超过 90 天，建议重跑')
  })

  it('没有回测结果时只显示 note', async () => {
    stub({ ...PAGE, status: 'no_run', note: '还没有回测结果', run: null, notes: [], by_kind: [], by_kind_regime: [], by_kind_industry: [], by_year: [] })
    const { container } = render(BacktestView)
    await screen.findByText('还没有回测结果')
    expect(container.querySelectorAll('table')).toHaveLength(0)
    expect(screen.queryByRole('region', { name: '运行信息' })).toBeNull()
  })

  it('参数已变时显示 note 与运行信息，不显示表', async () => {
    stub({ ...PAGE, status: 'stale_params', note: '信号参数已变，需要重跑回测', by_kind: [], by_kind_regime: [], by_kind_industry: [], by_year: [] })
    const { container } = render(BacktestView)
    await screen.findByText('信号参数已变，需要重跑回测')
    expect(screen.getByRole('region', { name: '运行信息' })).toHaveTextContent('回测截至 2026-11-19')
    expect(container.querySelectorAll('table')).toHaveLength(0)
  })
})
