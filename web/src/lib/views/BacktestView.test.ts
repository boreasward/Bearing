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
    failed: ['XXXX'], errors: ['EEEE', 'FFFF'], market_missing: ['MKT1'], behind: ['LATE'], finished_at: '2026-11-20T17:03:11.521454+08:00',
    counts: { signals: 19210, controls: 22880, unfinished: 37 },
    params: { slippage: '0.0005', hold_cap: 252, valid_sessions: 5, control_stop_atr: '2.0', min_sample: 30 },
  },
  notes: ['数字来自今天的成分股，偏乐观', '不含 agent 二次确认和财报回避', '规则未经样本外验证'],
  by_kind: [
    { kind: 'pullback_end', kind_text: '回调结束', optimistic: false, stats: STATS, control: CONTROL, live: { count: 14, ret: { '5': '0.025', '10': '0.018', '20': '0.040' }, n: { '5': 14, '10': 12, '20': 3 }, sufficient: { '5': true, '10': true, '20': false } } },
    { kind: 'oversold_base', kind_text: '超跌企稳', optimistic: true, stats: null, control: null, live: { count: 2, ret: { '5': '0.015', '10': null, '20': null }, n: { '5': 2, '10': 0, '20': 0 }, sufficient: { '5': false, '10': false, '20': false } } },
  ],
  by_kind_regime: [
    { kind: 'pullback_end', regime: 'risk_on', level_text: '回调结束 × 进攻', stats: STATS },
    { kind: 'pullback_end', regime: 'neutral', level_text: '回调结束 × 中性', stats: null },
    { kind: 'oversold_base', regime: 'risk_on', level_text: '超跌企稳 × 进攻', stats: STATS },
  ],
  by_kind_industry: [
    { kind: 'pullback_end', industry: '电子', level_text: '回调结束 × 电子', stats: STATS },
    { kind: 'oversold_base', industry: '电子', level_text: '超跌企稳 × 电子', stats: STATS },
  ],
  by_year: [
    { year: 2020, kind: 'pullback_end', signals: 37, filled: 37, avg_r: '0.30' },
    { year: 2021, kind: 'pullback_end', signals: 3, filled: 3, avg_r: null },
    { year: 2022, kind: 'oversold_base', signals: 50, filled: 40, avg_r: '0.10' },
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

  it('总表里回测的 5、10、20 日涨跌与实盘计分并排，空值写 —', async () => {
    stub(PAGE)
    render(BacktestView)
    const table = await screen.findByRole('table', { name: '按信号类型' })
    const heads = within(table).getAllByRole('columnheader').map(th => th.textContent?.trim())
    expect(heads).toEqual(expect.arrayContaining(['回测 5 日涨跌', '回测 10 日涨跌', '回测 20 日涨跌', '实盘出现', '实盘 5 日涨跌', '实盘 10 日涨跌', '实盘 20 日涨跌', '对照已结束']))
    const row = within(table).getByRole('row', { name: /回调结束/ })
    const cells = Array.from(row.querySelectorAll('td')).map(td => td.textContent?.replace(/\s+/g, ' ').trim())
    // 信号类型 | 出现 已结束 股票数 月份数 成交率 胜率 平均R 盈亏比 持有中位 | 回测 5/10/20 | 实盘出现 | 实盘 5/10/20 | 对照层级 对照已结束 对照平均R 相对对照
    expect(cells).toEqual(['回调结束', '132', '96', '41', '37', '72.7%', '43.0%', '0.52', '—', '18', '1.2%', '1.9%', '3.1%', '14', '2.5%（14 次）', '1.8%（12 次）', '样本不足', '全部股票', '400', '-0.13', '比对照高 0.65 R'])
    expect(row).not.toHaveTextContent('偏乐观')
  })

  it('样本不足的一行：回测列并成一格，实盘数字照常显示', async () => {
    stub(PAGE)
    render(BacktestView)
    const table = await screen.findByRole('table', { name: '按信号类型' })
    const row = within(table).getByRole('row', { name: /超跌企稳/ })
    const cells = Array.from(row.querySelectorAll('td'))
    expect(cells[1]).toHaveTextContent('样本不足')
    expect(cells[1]).toHaveAttribute('colspan', '12')
    // 实盘只有 2 次：不够实盘自己的样本规则，三期都只写「样本不足」，不给 1.5%
    expect(cells.slice(2).map(td => td.textContent?.trim())).toEqual(['2', '样本不足', '样本不足', '样本不足', '—', '—', '—', '—'])
    expect(row).not.toHaveTextContent('1.5%')
    expect(row).toHaveTextContent('偏乐观')
  })

  it('实盘某一期样本不够就只写样本不足，够的写平均数和次数', async () => {
    stub(PAGE)
    render(BacktestView)
    const table = await screen.findByRole('table', { name: '按信号类型' })
    const row = within(table).getByRole('row', { name: /回调结束/ })
    const cells = Array.from(row.querySelectorAll('td')).map(td => td.textContent?.replace(/\s+/g, ' ').trim() ?? '')
    const live = cells.slice(14, 17) // 实盘 5 / 10 / 20 日
    expect(live).toEqual(['2.5%（14 次）', '1.8%（12 次）', '样本不足'])
    expect(row).not.toHaveTextContent('4.0%') // 20 日只有 3 次已计分，4.0% 不给
  })

  it('三张分组表都有股票数和月份数两列，数字取自 stats', async () => {
    stub(PAGE)
    render(BacktestView)
    for (const name of ['按信号类型', '信号类型 × 市场环境', '信号类型 × 行业']) {
      const table = await screen.findByRole('table', { name })
      const heads = within(table).getAllByRole('columnheader').map(th => th.textContent?.trim())
      expect(heads, name).toEqual(expect.arrayContaining(['股票数', '月份数']))
      const first = within(table).getAllByRole('row')[1]
      const cells = Array.from(first.querySelectorAll('td')).map(td => td.textContent?.trim())
      expect(cells.slice(1, 5), name).toEqual(['132', '96', '41', '37'])
    }
    expect(within(screen.getByRole('table', { name: '按年份' })).queryByRole('columnheader', { name: '股票数' })).toBeNull()
  })

  it('运行信息列出重放出错、纳指 100 没有日线、日线不是最新的股票', async () => {
    stub(PAGE)
    render(BacktestView)
    const info = await screen.findByRole('region', { name: '运行信息' })
    const text = info.textContent?.replace(/\s+/g, ' ') ?? ''
    expect(text).toContain('重放出错 2 只：EEEE、FFFF')
    expect(text).toContain('纳指 100 里没有日线 1 只：MKT1')
    expect(text).toContain('日线不是最新 1 只：LATE')
  })

  it('这三项为空或旧的运行里没有这些字段时不写', async () => {
    stub({ ...PAGE, run: { ...PAGE.run!, errors: [], market_missing: [], behind: [] } })
    const first = render(BacktestView)
    const info = await screen.findByRole('region', { name: '运行信息' })
    expect(info.textContent).not.toMatch(/重放出错|纳指 100 里没有日线|日线不是最新/)
    first.unmount()
    const { errors: _errors, market_missing: _missing, behind: _behind, ...older } = PAGE.run!
    stub({ ...PAGE, run: older })
    render(BacktestView)
    const again = await screen.findByRole('region', { name: '运行信息' })
    expect(again.textContent).not.toMatch(/重放出错|纳指 100 里没有日线|日线不是最新|undefined/)
  })

  it('对照的差值写高、低或持平', async () => {
    const page = (edge: string | null) => ({ ...PAGE, by_kind: [{ ...PAGE.by_kind[0], control: { ...CONTROL, edge_r: edge } }] })
    stub(page('-0.13'))
    const first = render(BacktestView)
    const kindRow = async () => within(await screen.findByRole('table', { name: '按信号类型' })).getByRole('row', { name: /回调结束/ })
    const low = await kindRow()
    expect(low).toHaveTextContent('比对照低 0.13 R')
    expect(low).not.toHaveTextContent('比对照高')
    first.unmount()
    stub(page('0.00'))
    const second = render(BacktestView)
    expect(await kindRow()).toHaveTextContent('与对照持平')
    second.unmount()
  })

  it('超跌企稳的每一张表、每一行都标偏乐观，别的类型不标', async () => {
    stub(PAGE)
    render(BacktestView)
    await screen.findByRole('region', { name: '运行信息' })
    for (const [name, label] of [['信号类型 × 市场环境', /超跌企稳 × 进攻/], ['信号类型 × 行业', /超跌企稳 × 电子/], ['按年份', /2022/]] as const) {
      const table = screen.getByRole('table', { name })
      expect(within(table).getByRole('row', { name: label })).toHaveTextContent('偏乐观')
      for (const row of within(table).getAllByRole('row').slice(1)) {
        if (!/超跌企稳|2022/.test(row.textContent ?? '')) expect(row).not.toHaveTextContent('偏乐观')
      }
    }
  })

  it('运行信息写出参数与成本假设', async () => {
    stub(PAGE)
    render(BacktestView)
    const info = await screen.findByRole('region', { name: '运行信息' })
    const text = info.textContent?.replace(/\s+/g, ' ') ?? ''
    expect(text).toContain('滑点（每边）0.05%')
    expect(text).toContain('持有上限（交易日）252')
    expect(text).toContain('有效期（交易日）5')
    expect(text).toContain('对照止损（ATR）2.0')
  })

  it('ok 但没有 run 时日期那一处什么都不写，不出现 undefined', async () => {
    stub({ ...PAGE, run: null })
    const { container } = render(BacktestView)
    await screen.findByRole('table', { name: '按信号类型' })
    expect(container.textContent).not.toContain('undefined')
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
