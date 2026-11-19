import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte'
import { invalidateAll } from '$lib/stores'
import RetrospectPanel from './RetrospectPanel.svelte'
import type { Retrospect } from './types'

beforeEach(() => { invalidateAll() })

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })

// 一份 expired 未买计划（有效期首日进过区间、次日收盘跌破止损 → 假设离场 R = -1），
// 对照 tests/test_api_retrospect.py 的真实输出形状。
const VIEW: Retrospect = {
  records: [
    {
      plan_id: 11,
      ticker: 'AAPL',
      status: 'expired',
      kind: 'planned',
      origin_kind: 'signal',
      session: '2026-10-30',
      ended_session: '2026-11-03',
      end_reason: '5 个交易日未买入',
      planned: {
        entry_low: '99.00',
        entry_high: '101.00',
        initial_stop: '96.00',
        target1: '108.00',
        valid_from: '2026-11-02',
        valid_until: '2026-11-09',
        shares: null,
      },
      actual: { first_buy: null, last_sell: null, quantity: '0' },
      outcome: {},
      r_multiple: null,
      r_text: null,
      tags: [{ code: 'not_bought_in_zone', text: '未买入：价格进过入场区间', sessions: null }],
      followed: false,
      hypothetical: {
        status: 'exited',
        reason: null,
        fill_session: '2026-11-02',
        fill_price: '100.00',
        exit_session: '2026-11-03',
        exit_price: '96.00',
        exit_reason: 'initial_stop',
        sessions_held: 2,
        r_multiple: '-1.00',
      },
      groups: { signal_kinds: ['回调结束'], industry: '半导体' },
    },
    {
      plan_id: 12,
      ticker: 'MU',
      status: 'closed',
      kind: 'adopted',
      origin_kind: 'adopted',
      session: '2026-10-20',
      ended_session: '2026-11-02',
      end_reason: 'trailing_stop',
      planned: {
        entry_low: '95.10',
        entry_high: '97.30',
        initial_stop: '91.40',
        target1: '104.70',
        valid_from: '2026-10-21',
        valid_until: '2026-10-28',
        shares: null,
      },
      actual: {
        first_buy: { price: '96.00', session: '2026-10-21', quantity: '120' }, // NUMERIC 字符串，后端去尾零（M2）
        last_sell: { price: '104.00', session: '2026-11-02' },
        quantity: '120',
      },
      outcome: { realized_pnl: '960.00', r_multiple: null, r_text: '补录，不计', exit_reason: 'trailing_stop' },
      r_multiple: null,
      r_text: '补录，不计',
      tags: [],
      followed: true,
      hypothetical: null,
      groups: { signal_kinds: [], industry: null },
    },
    {
      // 审查 P2-6：假设结果没走完（日线用完还在持有）→「照做进行中」，不写「持有中」
      plan_id: 13,
      ticker: 'AMD',
      status: 'cancelled',
      kind: 'planned',
      origin_kind: 'signal',
      session: '2026-10-28',
      ended_session: '2026-11-03',
      end_reason: '被替换',
      planned: {
        entry_low: '160.00',
        entry_high: '165.00',
        initial_stop: '150.00',
        target1: '180.00',
        valid_from: '2026-10-29',
        valid_until: '2026-11-10',
        shares: null,
      },
      actual: { first_buy: null, last_sell: null, quantity: '0' },
      outcome: {},
      r_multiple: null,
      r_text: null,
      tags: [],
      followed: false,
      hypothetical: {
        status: 'unfinished',
        reason: null,
        fill_session: '2026-10-29',
        fill_price: '162.00',
        exit_session: null,
        exit_price: null,
        exit_reason: null,
        sessions_held: null,
        r_multiple: '-0.50',
      },
      groups: { signal_kinds: [], industry: null },
    },
  ],
  weekly: {
    week_start: '2026-11-02',
    week_end: '2026-11-04',
    ended: 1,
    followed: 0,
    deviated: 1,
    tag_counts: { '未买入：价格进过入场区间': 1 } as Record<string, number>,
    closed: [],
    total_r: '0',
    not_bought: [{ plan_id: 11, ticker: 'AAPL', end_reason: '5 个交易日未买入', hypothetical: null }],
    equity_start: '34000.00',
    equity_end: '34500.00',
    realized_pnl: '520.00',
    signals: { total: 3, kinds: [{ kind: 'pullback_end', text: '回调结束', count: 2, planned: 1 }, { kind: 'range_breakout', text: '整理突破', count: 1, planned: 0 }] },
  },
  rules: {
    realized: { signal_kinds: [], industry: [] },
    hypothetical: {
      signal_kinds: [
        { group: '回调结束', sample: 1, win_rate: null, avg_r: null, total_r: null, insufficient: true },
      ],
      industry: [],
    },
  },
  empty: false,
  min_sample: 10,
  note: '规则未经验证；样本不足的组不给数',
}

function stubRetrospect(view: () => Retrospect = () => VIEW) {
  const router = vi.fn(async (_input: RequestInfo | URL) => json(view()))
  vi.stubGlobal('fetch', router)
  return router
}

describe('RetrospectPanel', () => {
  it('周汇总列出本周信号与出计划的次数，离场原因认「趋势破坏」，页面没有换仓块', async () => {
    stubRetrospect(() => ({
      ...VIEW,
      weekly: { ...VIEW.weekly, closed: [{ plan_id: 20, ticker: 'AAA', r_multiple: '0.13', exit_reason: 'trend_broken', tags: [] }] },
    }))
    render(RetrospectPanel)
    expect(await screen.findByText(/AAA：R 0\.13（趋势破坏）/)).toBeInTheDocument()
    expect(screen.getByText(/本周信号：回调结束 2 次（出计划 1 次） · 整理突破 1 次（出计划 0 次）/)).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: '换仓比较' })).toBeNull()
  })

  it('shows the empty message when there is nothing to review', async () => {
    stubRetrospect(() => ({ ...VIEW, records: [], empty: true, weekly: { ...VIEW.weekly, ended: 0, not_bought: [], tag_counts: {} }, rules: { realized: { signal_kinds: [], industry: [] }, hypothetical: { signal_kinds: [], industry: [] } } }))
    render(RetrospectPanel)
    expect(await screen.findByText('还没有已结束的计划')).toBeInTheDocument()
    expect(screen.queryByText('执行复盘')).toBeNull()
  })

  it('renders one row per ended plan: levels in dollars, actual trades, tags, hypothetical', async () => {
    stubRetrospect()
    const { container } = render(RetrospectPanel)
    expect(await screen.findByText('AAPL')).toBeInTheDocument()
    expect(screen.getByText('MU')).toBeInTheDocument()
    // 计划说的（PlanLevels 带 $；文案被 span 拆开，按整块文本断言）与起止
    expect(container.textContent).toContain('入场 $99.00–$101.00 · 止损 $96.00 · T1 $108.00')
    expect(screen.getByText('2026-10-30–2026-11-03')).toBeInTheDocument()
    // 实际做的：两份未买入、一份补录买卖
    expect(screen.getAllByText('未买入').length).toBe(2)
    expect(screen.getByText(/买 \$96\.00 × 120（2026-10-21）/)).toBeInTheDocument()
    // 标签：偏差用 retro_tag，补录无标签且记照做
    expect(screen.getByText('未买入：价格进过入场区间')).toBeInTheDocument()
    expect(screen.getByText('照做')).toBeInTheDocument()
    expect(screen.getByText('补录，不计')).toBeInTheDocument()
    // 假设结果一句；未走完的写「照做进行中」（审查 P2-6，绑定文案是「进行中」）
    expect(screen.getByText(/照做会在 2026-11-02 成交于 \$100\.00，2026-11-03 以初始止损 \$96\.00 离场，R -1\.00/)).toBeInTheDocument()
    expect(screen.getByText(/照做进行中，浮动 R -0\.50/)).toBeInTheDocument()
    expect(screen.queryByText(/持有中/)).toBeNull()
  })

  it('weekly summary shows the week numbers, money and the §5.4 details', async () => {
    stubRetrospect()
    render(RetrospectPanel)
    expect(await screen.findByText('AAPL')).toBeInTheDocument()
    const weekly = screen.getByRole('region', { name: /周汇总/ })
    expect(within(weekly).getByText(/2026-11-02–2026-11-04/)).toBeInTheDocument()
    expect(within(weekly).getByText('已结束 1 份')).toBeInTheDocument()
    expect(within(weekly).getByText(/照做 0 份/)).toBeInTheDocument()
    expect(within(weekly).getByText(/有偏差 1 份/)).toBeInTheDocument()
    expect(within(weekly).getByText('$520.00')).toBeInTheDocument() // 本周已实现盈亏
    expect(within(weekly).getAllByText('$34000.00').length).toBeGreaterThan(0) // 周初总资产
    expect(within(weekly).getAllByText('$34500.00').length).toBeGreaterThan(0) // 周末总资产
    // 审查 P1-4：响应里 §5.4 的明细要在周汇总里——偏差计数、未买各行、名单变化
    expect(within(weekly).getByText(/未买入：价格进过入场区间 ×1/)).toBeInTheDocument() // tag_counts
    expect(within(weekly).getByText(/AAPL：5 个交易日未买入/)).toBeInTheDocument() // not_bought
    expect(within(weekly).getByText(/本周信号：回调结束 2 次/)).toBeInTheDocument() // signals
  })

  it('weekly lists render two same-ticker ended plans of one week as two rows (F3)', async () => {
    // F3：同一周同一股票两份已结束的计划（取消后重建）——closed / not_bought 行键是 plan_id，
    // 不能用 ticker（each_key_duplicate 会让整块崩溃），两行都要渲染出来
    const view: Retrospect = {
      ...VIEW,
      weekly: {
        ...VIEW.weekly,
        ended: 3,
        closed: [
          { plan_id: 41, ticker: 'MU', r_multiple: '2.10', exit_reason: 'trailing_stop', tags: [] },
          { plan_id: 45, ticker: 'MU', r_multiple: '-1.00', exit_reason: 'initial_stop', tags: [] },
        ],
        total_r: '1.10',
        not_bought: [
          { plan_id: 11, ticker: 'AAPL', end_reason: '5 个交易日未买入', hypothetical: null },
          { plan_id: 14, ticker: 'AAPL', end_reason: '被替换', hypothetical: null },
        ],
      },
    }
    stubRetrospect(() => view)
    render(RetrospectPanel)
    expect(await screen.findByText('AAPL')).toBeInTheDocument()
    const weekly = screen.getByRole('region', { name: /周汇总/ })
    expect(within(weekly).getAllByText(/MU：R/).length).toBe(2) // 两份已平仓各一行
    expect(within(weekly).getAllByText(/AAPL：/).length).toBe(2) // 两份未买各一行
    expect(within(weekly).getByText(/MU：R 2\.10（移动止损）/)).toBeInTheDocument()
    expect(within(weekly).getByText(/MU：R -1\.00（初始止损）/)).toBeInTheDocument()
    expect(within(weekly).getByText(/AAPL：被替换/)).toBeInTheDocument()
  })

  it('switching the week shows that week’s weekly details', async () => {
    // 审查 P1-4：两周的周报不同，切周后显示切过去的明细
    const prior: Retrospect = {
      ...VIEW,
      weekly: {
        ...VIEW.weekly,
        week_start: '2026-10-19',
        week_end: '2026-10-23',
        ended: 3,
        followed: 1,
        deviated: 1,
        tag_counts: { '止损触及后晚卖 1 个交易日': 1 },
        closed: [{ plan_id: 41, ticker: 'MU', r_multiple: '2.10', exit_reason: 'trailing_stop', tags: ['止损触及后晚卖 1 个交易日'] }],
        total_r: '2.10',
        not_bought: [{ plan_id: 42, ticker: 'WDC', end_reason: '被替换', hypothetical: null }],
        signals: { total: 1, kinds: [{ kind: 'oversold_base', text: '超跌企稳', count: 1, planned: 1 }] },
      },
    }
    const router = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), 'http://local')
      return json(url.searchParams.has('week') ? prior : VIEW)
    })
    vi.stubGlobal('fetch', router)
    render(RetrospectPanel)
    await screen.findByText('AAPL')
    expect(screen.getByText(/本周信号：回调结束 2 次/)).toBeInTheDocument() // 本周明细先在
    await fireEvent.click(screen.getByRole('combobox', { name: '选择周' }))
    const option = await screen.findByRole('option', { name: /2026-10-19–2026-10-23/ })
    await fireEvent.pointerUp(option)
    await waitFor(() => expect(screen.getByText(/止损触及后晚卖 1 个交易日 ×1/)).toBeInTheDocument()) // 新周的 tag_counts
    expect(screen.getByText(/MU：R 2\.10（移动止损）/)).toBeInTheDocument() // 新周的 closed 各份
    expect(screen.getByText(/WDC：被替换/)).toBeInTheDocument() // 新周的 not_bought
    expect(screen.getByText(/本周信号：超跌企稳 1 次（出计划 1 次）/)).toBeInTheDocument() // 新周的 signals
    expect(screen.queryByText(/本周信号：回调结束/)).toBeNull() // 旧周明细不在了
  })

  it('insufficient rule groups show the sample count and 样本不足, never a rate', async () => {
    stubRetrospect()
    render(RetrospectPanel)
    expect(await screen.findByText('AAPL')).toBeInTheDocument()
    expect(screen.getByText(VIEW.note!)).toBeInTheDocument() // 表头上方的口径行
    const row = screen.getByText('回调结束', { selector: 'td' }).closest('tr')!
    expect(within(row as HTMLElement).getByText('1')).toBeInTheDocument() // 样本数
    expect(within(row as HTMLElement).getByText('样本不足')).toBeInTheDocument()
    expect((row as HTMLElement).textContent).not.toMatch(/胜率|%/)
    // 两张表：真实成交（空）与假设结果（一个样本不足的组）——「假设结果」同时是列名，按多处断言
    expect(screen.getAllByText('真实成交').length).toBeGreaterThan(0)
    expect(screen.getAllByText('假设结果').length).toBeGreaterThan(1)
  })

  it('switching the week refetches with the week parameter', async () => {
    const router = stubRetrospect()
    render(RetrospectPanel)
    await screen.findByText('AAPL')
    await fireEvent.click(screen.getByRole('combobox', { name: '选择周' }))
    // 选项含本周与之前 8 周；挑两周前的选项（固定日期，不受当天影响）
    const option = await screen.findByRole('option', { name: /2026-10-19–2026-10-23/ })
    await fireEvent.pointerUp(option)
    await waitFor(() => {
      const urls = router.mock.calls.map(([u]) => String(u))
      expect(urls.some((u) => u.includes('/api/retrospect') && u.includes('week=2026-10-23'))).toBe(true)
    })
  })

  it('show more raises the limit 20 → 50 and reveals record 21', async () => {
    // 审查 P1-2：§10 的「可翻」——不扩接口，用契约内的 limit 阶梯（20 → 50 → 100 封顶）
    const many = Array.from({ length: 26 }, (_, i) => ({
      ...VIEW.records[0]!,
      plan_id: 100 + i,
      ticker: `T${String(i + 1).padStart(2, '0')}`,
    }))
    const router = vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), 'http://local')
      const limit = Number(url.searchParams.get('limit') ?? '20')
      return json({ ...VIEW, records: many.slice(0, limit) })
    })
    vi.stubGlobal('fetch', router)
    render(RetrospectPanel)
    expect(await screen.findByText('T20')).toBeInTheDocument()
    expect(screen.queryByText('T21')).toBeNull()
    await fireEvent.click(screen.getByRole('button', { name: '显示更多' }))
    expect(await screen.findByText('T21')).toBeInTheDocument()
    await waitFor(() =>
      expect(router.mock.calls.some(([u]) => String(u).includes('limit=50'))).toBe(true))
    await waitFor(() => expect(screen.queryByRole('button', { name: '显示更多' })).toBeNull()) // 26 < 50：没有更多了
  })

  it('shows the error reason when the fetch fails', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => json({ error: 'no_run' }, 404)))
    render(RetrospectPanel)
    expect(await screen.findByText(/还没有运行记录/)).toBeInTheDocument()
  })
})
it('retains week and expanded limit when a write refreshes the shared resource', async () => {
  const router = vi.fn(async (_input: RequestInfo | URL) => json({ ...VIEW, records:Array.from({ length:50 }, (_,i) => ({ ...VIEW.records[0], plan_id:1000+i, ticker:`KEEP${i}` })) }))
  vi.stubGlobal('fetch', router)
  render(RetrospectPanel)
  await screen.findByText('KEEP0')
  await fireEvent.click(screen.getByRole('button', { name:'显示更多' }))
  await waitFor(() => expect(router.mock.calls.some(([url]) => String(url).includes('limit=50'))).toBe(true))
  await fireEvent.click(await screen.findByLabelText('选择周'))
  await fireEvent.pointerUp(await screen.findByRole('option', { name:'2026-10-19–2026-10-23' }))
  await waitFor(() => expect(router.mock.calls.some(([url]) => String(url).includes('week=2026-10-23'))).toBe(true))
  router.mockClear(); invalidateAll()
  await waitFor(() => expect(router).toHaveBeenCalledWith('/api/retrospect?limit=50&week=2026-10-23', expect.anything()))
  expect(router).toHaveBeenCalledTimes(1)
})
