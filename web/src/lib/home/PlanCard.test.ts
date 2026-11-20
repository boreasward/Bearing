import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte'
import PlanCard from './PlanCard.svelte'
import type { PlanCardData } from './types'

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })

const PENDING: PlanCardData = {
  plan_id: 41,
  ticker: 'MU',
  status: 'pending',
  kind: 'planned',
  levels: { entry_low: '95.10', entry_high: '97.30', stop: '91.40', target1: '104.70', target2: '110.20', target3: '118.00' },
  target_sources: ['前一个波段高点', '缺口上沿', '52 周高点'],
  stage: 0,
  tranche_shares: null,
  signal_kinds: ['pullback_end'],
  signal_kind_texts: ['回调结束'],
  short: false,
  short_amount: null,
  sell_instruction: null,
  sell_quantity: null,
  initial_stop: '91.40',
  trailing: false,
  shares: 120,
  valid_from: '2026-11-05',
  valid_until: '2026-11-12',
  start_session: null,
  next_action: null,
  position: null,
  held_sessions: null,
  stop_order_status: 'none',
  confirmed_stop_order: null,
  outcome: {},
  thesis: '突破 20 日高点',
  created_at: '2026-11-05T22:00:00+00:00',
  ended_session: null,
  end_reason: null,
  close_above_entry: true,
  missing_bar: false,
  stop_quantity_stale: false,
  warnings: [],
}

const OPEN: PlanCardData = {
  ...PENDING,
  plan_id: 42,
  ticker: 'AAPL',
  status: 'open',
  start_session: '2026-11-06',
  held_sessions: 3,
  close_above_entry: false,
  next_action: { kind: 'stop_order', text: '未确认止损单', stop: '201.50', reason: null },
  position: { quantity: 50, avg_cost: '200.10', last_close: '205.30', unrealized_pnl: '260.00', unrealized_pct: '0.026' },
  stop_order_status: 'needs_raise',
}

const CLOSED: PlanCardData = {
  ...PENDING,
  plan_id: 43,
  ticker: 'NVDA',
  status: 'closed',
  kind: 'adopted',
  ended_session: '2026-11-04',
  end_reason: 'trailing_stop',
  close_above_entry: false,
  missing_bar: false,
  outcome: { realized_pnl: '520.00', r_multiple: '2.10', r_text: null, exit_reason: 'trailing_stop', stop_delay_sessions: 1, entry_in_zone: true },
}

describe('PlanCard', () => {
  it('pending card shows status, levels, validity and the close-above-entry warning', () => {
    const { container } = render(PlanCard, { card: PENDING })
    expect(screen.getByText('待入场')).toBeInTheDocument()
    expect(screen.getByText('计划')).toBeInTheDocument() // kind=planned 的计划/补录徽标（终审 M4：fixture 用真值）
    expect(container.textContent).toContain('入场 $95.10–$97.30 · 止损 $91.40 · T1 $104.70 · 建议 120 股')
    expect(container.textContent).toContain('有效至 2026-11-12')
    expect(screen.getByText('最新收盘高于入场区间')).toBeInTheDocument()
    expect(screen.queryByText('缺日线，未复查')).toBeNull() // 当天有日线时不提示
    // 根节点带锚点 id：计划链接（#plans/41）指向它（审查 P2-5）
    expect(container.querySelector('[data-slot="card"]#plan-41')).not.toBeNull()
  })

  it('pending card shows 缺日线，未复查 when the session bar is missing', () => {
    render(PlanCard, { card: { ...PENDING, close_above_entry: false, missing_bar: true } })
    expect(screen.getByText('缺日线，未复查')).toBeInTheDocument() // spec §6.3 末段固定文案（终审 F1）
    expect(screen.queryByText('最新收盘高于入场区间')).toBeNull()
  })

  it('open card shows the next action, position pnl, held sessions and the stop-order state', () => {
    const { container } = render(PlanCard, { card: OPEN })
    expect(screen.getByText('已买入')).toBeInTheDocument()
    expect(screen.getByText('未确认止损单')).toBeInTheDocument()
    expect(screen.getByText('$260.00')).toBeInTheDocument()
    expect(screen.getByText('$200.10')).toBeInTheDocument() // 成本带 $（spec §7）
    expect(container.textContent).toContain('已持有 3 个交易日')
    expect(screen.getByText('止损单需上调')).toBeInTheDocument()
  })

  it('closed card shows the recorded outcome including r_text', () => {
    render(PlanCard, { card: { ...CLOSED, outcome: { ...CLOSED.outcome, r_multiple: null, r_text: '补录，不计' } } })
    expect(screen.getByText('已平仓')).toBeInTheDocument()
    expect(screen.getByText('补录')).toBeInTheDocument() // kind=adopted 的徽标（终审 M4：fixture 用真值）
    expect(screen.getByText('补录，不计')).toBeInTheDocument()
    expect(screen.getByText('$520.00')).toBeInTheDocument()
  })

  it('closed card shows the risk multiple when there is one', () => {
    const { container } = render(PlanCard, { card: CLOSED })
    expect(container.textContent).toContain('相当于计划风险 2.10 倍')
    expect(container.textContent).toContain('离场原因：移动止损')
  })

  it('shows stage and next target', () => {
    const card: PlanCardData = { ...OPEN, stage: 1, tranche_shares: 20, levels: { ...OPEN.levels, target1: '104.70', target2: '110.20', target3: '118.00' } }
    const { container } = render(PlanCard, { card })
    expect(container.textContent).toContain('已到第一目标位')
    expect(container.textContent).toContain('下一个：第二目标位 $110.20')
    expect(container.textContent).toContain('每档卖出 20 股')
    const targets = screen.getByRole('list', { name: '目标位' })
    expect(targets).toHaveTextContent('第一目标位 $104.70 前一个波段高点')
    expect(targets).toHaveTextContent('第二目标位 $110.20 缺口上沿')
    expect(targets).toHaveTextContent('第三目标位 $118.00 52 周高点')
  })

  it('shows the three targets with their sources before any target is reached', () => {
    const { container } = render(PlanCard, { card: PENDING })
    expect(screen.getByRole('list', { name: '目标位' })).toHaveTextContent('第三目标位 $118.00 52 周高点')
    expect(container.textContent).not.toContain('已到第')
    expect(container.textContent).toContain('信号：回调结束')
  })

  it('stage 3 says all targets are reached', () => {
    const { container } = render(PlanCard, { card: { ...OPEN, stage: 3 } })
    expect(container.textContent).toContain('已到第三目标位')
    expect(container.textContent).not.toContain('下一个：')
  })

  it('an old plan with one target says the target is reached, not that three are', () => {
    const card: PlanCardData = { ...OPEN, stage: 1, levels: { ...OPEN.levels, target2: null, target3: null }, target_sources: null }
    const { container } = render(PlanCard, { card })
    expect(container.textContent).toContain('已到目标位，余下等趋势破坏')
    expect(container.textContent).not.toContain('三个目标位')
    expect(container.textContent).not.toContain('下一个：')
  })

  it('stage 2 of a plan with two targets does not say three', () => {
    const card: PlanCardData = { ...OPEN, stage: 2, levels: { ...OPEN.levels, target3: null }, target_sources: null }
    const { container } = render(PlanCard, { card })
    expect(container.textContent).toContain('已到目标位，余下等趋势破坏')
    expect(container.textContent).not.toContain('三个目标位')
  })

  it('a target sell on the open card shows the instruction text', () => {
    const card: PlanCardData = {
      ...OPEN, stage: 1, sell_instruction: 'target', sell_quantity: '20',
      next_action: { kind: 'target_sell', text: '下次开盘卖出 20 股（第 1 目标位）', stop: null, reason: '目标位', sell_quantity: '20' },
    }
    render(PlanCard, { card })
    expect(screen.getByText('下次开盘卖出 20 股（第 1 目标位）')).toBeInTheDocument()
  })

  it('an old plan without the two upper targets shows only the first', () => {
    const card: PlanCardData = { ...PENDING, levels: { ...PENDING.levels, target2: null, target3: null }, target_sources: null }
    render(PlanCard, { card })
    expect(screen.getByRole('list', { name: '目标位' }).querySelectorAll('li')).toHaveLength(1)
  })

  it('a pending plan that cannot afford its shares says 钱不够 with the gap', () => {
    const card: PlanCardData = { ...PENDING, short: true, short_amount: '1234.50', warnings: ['钱不够，差 1234.50 美元'] }
    const { container } = render(PlanCard, { card })
    expect(container.textContent).toContain('钱不够，差 $1234.50')
  })

  it('已平仓卡片的离场原因「趋势破坏」', () => {
    const card: PlanCardData = { ...CLOSED, outcome: { ...CLOSED.outcome, exit_reason: 'trend_broken' } }
    const { container } = render(PlanCard, { card })
    expect(container.textContent).toContain('离场原因：趋势破坏')
  })

  it('待入场卡片股数为 0 且带 no_room 警告时显示「仓位已到上限」', () => {
    const card: PlanCardData = { ...PENDING, shares: 0, warnings: ['no_room'] }
    const { container } = render(PlanCard, { card })
    expect(screen.getByText('仓位已到上限')).toBeInTheDocument()
    expect(container.textContent).not.toContain('建议 0 股')
  })

  it('有股数时不显示「仓位已到上限」，其他警告码也不触发', () => {
    render(PlanCard, { card: { ...PENDING, warnings: ['earnings_unknown'] } })
    expect(screen.queryByText('仓位已到上限')).toBeNull()
  })

  it('expanding fetches the plan detail and lists the event timeline', async () => {
    const fetchRouter = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/plans/41') {
        return json({
          ...PENDING,
          events: [
            { session: '2026-11-05', event: 'created', reason: '名单确认后保存', before: {}, after: {}, source: 'agent', created_at: '2026-11-05T22:00:00+00:00' },
            { session: '2026-11-06', event: 'continued', reason: '延续：仍在入场区间', before: {}, after: {}, source: 'agent', created_at: '2026-11-06T22:00:00+00:00' },
          ],
        })
      }
      return json({})
    })
    vi.stubGlobal('fetch', fetchRouter)
    render(PlanCard, { card: PENDING })
    await fireEvent.click(screen.getByRole('button', { name: /变化记录/ }))
    expect(await screen.findByText(/延续：仍在入场区间/)).toBeInTheDocument()
    expect(screen.getByText(/名单确认后保存/)).toBeInTheDocument()
    expect(fetchRouter).toHaveBeenCalledWith('/api/plans/41', expect.anything())
  })

  it('取消计划 goes through preview then confirmed=true', async () => {
    const calls: { url: string; body: Record<string, unknown> }[] = []
    const fetchRouter = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), body: JSON.parse(String(init?.body ?? '{}')) })
      const confirmed = (calls.at(-1)!.body as { confirmed?: boolean }).confirmed
      if (!confirmed) return json({ write: false, preview: '将取消计划 41。确认后写入。' })
      return json({ plan: { id: 41 }, event: { id: 5 } })
    })
    vi.stubGlobal('fetch', fetchRouter)
    const onChanged = vi.fn()
    render(PlanCard, { card: PENDING, onChanged })
    await fireEvent.click(screen.getByRole('button', { name: '取消计划' }))
    expect(await screen.findByRole('dialog')).toHaveTextContent('将取消计划 41。确认后写入。')
    await fireEvent.click(screen.getAllByRole('button', { name: '取消计划' }).at(-1)!)
    await waitFor(() => expect(calls.filter((c) => c.url === '/api/plans/41/cancel')).toHaveLength(2))
    const bodies = calls.filter((c) => c.url === '/api/plans/41/cancel').map((c) => c.body)
    expect(bodies[0].confirmed).toBe(false)
    expect(bodies[1].confirmed).toBe(true)
    await waitFor(() => expect(onChanged).toHaveBeenCalled())
  })

  it('pending and open cards fetch the backtest reference; ended cards do not', async () => {
    const reference = { status: 'no_run', note: '还没有回测结果', run: null, kind: 'pullback_end', kind_text: '回调结束', level: null, level_text: null, optimistic: false, stats: null, control: null, others: [] }
    const fetcher = vi.fn(async () => json(reference))
    vi.stubGlobal('fetch', fetcher)
    const pending = render(PlanCard, { card: PENDING })
    expect(await screen.findByText('还没有回测结果')).toBeInTheDocument()
    expect(fetcher).toHaveBeenCalledWith('/api/backtest/reference?plan_id=41', expect.anything())
    // 历史参照在价位之后
    const text = pending.container.textContent ?? ''
    expect(text.indexOf('还没有回测结果')).toBeGreaterThan(text.indexOf('T1 $104.70'))
    pending.unmount()
    render(PlanCard, { card: OPEN })
    expect(await screen.findByText('还没有回测结果')).toBeInTheDocument()
    cleanup()
    fetcher.mockClear()
    render(PlanCard, { card: CLOSED })
    expect(fetcher).not.toHaveBeenCalled()
  })
})
