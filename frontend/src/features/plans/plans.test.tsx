import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { PlanCardData, PlanDetail } from '@/api/types'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { PlansPage } from './PlansPage'

afterEach(() => vi.unstubAllGlobals())

const NO_SIGNAL = { status: 200, body: fixture('GET_backtest_reference__plan_id') }
const REFERENCES = {
  'GET /api/backtest/reference?plan_id=2': NO_SIGNAL,
  'GET /api/backtest/reference?plan_id=3': NO_SIGNAL,
}
const card = (ticker: string) => screen.getByRole('article', { name: new RegExp(`^${ticker} `) })

describe('plans', () => {
  it('shows the three groups with the numbers of the snapshots', async () => {
    mockApi(REFERENCES)
    renderWithClient(<PlansPage id={null} />)
    expect(screen.getByRole('heading', { level: 1, name: '计划与持仓' })).toBeInTheDocument()
    const holdings = await screen.findByRole('region', { name: '持仓' })
    await within(holdings).findByRole('article', { name: /^CCC / })
    const ccc = card('CCC')
    for (const text of ['已买入', '补录', '计划 2', '建立 2026-10-28', '入场 $41.97–$43.97 · 止损 $38.98 · T1 $50.98', '浮动盈亏', '$10.00', '1000 股', '$42.97', '已持有 5 个交易日', '未挂止损单', '下一个交易日', '未确认止损单']) {
      expect(ccc).toHaveTextContent(text)
    }
    expect(within(ccc).getByRole('list', { name: '目标位' })).toHaveTextContent('第一目标位 $50.98')
    const pending = screen.getByRole('region', { name: '待入场' })
    for (const text of ['NVDA', '待入场', '有效至 2026-11-09', '缺日线，未复查', '论点', '入场 $99.00–$101.00']) {
      expect(pending).toHaveTextContent(text)
    }
  })

  it('opens the ended group and says it is empty', async () => {
    mockApi(REFERENCES)
    renderWithClient(<PlansPage id={null} />)
    const trigger = screen.getByRole('button', { name: '已结束' })
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByText('暂无已结束计划')).not.toBeInTheDocument()
    await userEvent.click(trigger)
    expect(await screen.findByText('暂无已结束计划')).toBeInTheDocument()
  })

  it('shows the closing result of an ended plan', async () => {
    const [holding] = fixture<{ plans: PlanCardData[] }>('GET_plans__group_holdings').plans
    const ended: PlanCardData = {
      ...holding,
      status: 'closed',
      position: null,
      next_action: null,
      outcome: { realized_pnl: '-42.50', r_text: '亏损 0.5 倍风险', exit_reason: 'initial_stop', stop_delay_sessions: 2 },
    }
    mockApi({ ...REFERENCES, 'GET /api/plans?group=ended': { status: 200, body: { plans: [ended] } }, 'GET /api/plans?group=holdings': { status: 200, body: { plans: [] } } })
    renderWithClient(<PlansPage id={null} />)
    expect(await screen.findByText('暂无持仓')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '已结束' }))
    await screen.findByRole('article', { name: /^CCC / })
    for (const text of ['已平仓', '-$42.50', '亏损 0.5 倍风险', '离场原因：初始止损', '止损拖延 2 个交易日']) {
      expect(card('CCC')).toHaveTextContent(text)
    }
  })

  it('expands the timeline of the plan in the address', async () => {
    const detail = fixture<PlanDetail>('GET_plans_1')
    const events = [
      { session: '2026-10-28', event: 'created', reason: '按回调结束信号建立', before: {}, after: {}, source: 'agent', created_at: '2026-10-28T00:00:00Z' },
      { session: '2026-10-29', event: 'stop_raised', reason: null, before: {}, after: {}, source: 'job', created_at: '2026-10-29T00:00:00Z' },
    ]
    const api = mockApi({ ...REFERENCES, 'GET /api/plans/1': { status: 200, body: { ...detail, events } } })
    renderWithClient(<PlansPage id={1} />)
    expect(await screen.findByText('2026-10-28：按回调结束信号建立')).toBeInTheDocument()
    expect(screen.getByText('2026-10-29：stop_raised')).toBeInTheDocument()
    expect(within(card('AAA')).getByRole('button', { name: '变化记录' })).toHaveAttribute('aria-expanded', 'true')
    expect(api.urls().filter((u) => u === 'GET /api/plans/1')).toHaveLength(1)
  })

  it('shows a plan that is in none of the lists, and the reason when there is none', async () => {
    const detail = fixture<PlanDetail>('GET_plans_1')
    mockApi({
      ...REFERENCES,
      'GET /api/plans/77': { status: 200, body: { ...detail, plan_id: 77, ticker: 'OLD', status: 'cancelled', position: null, next_action: null } },
      'GET /api/backtest/reference?plan_id=77': NO_SIGNAL,
    })
    renderWithClient(<PlansPage id={77} />)
    expect(await screen.findByRole('article', { name: /^OLD / })).toHaveTextContent('已取消')
  })

  it('F9 不存在的计划显示中文原因，页面上没有错误码', async () => {
    mockApi({ ...REFERENCES, 'GET /api/plans/999999': { status: 404, body: { error: 'unknown_plan' } } })
    const { container } = renderWithClient(<PlansPage id={999999} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('找不到这份计划')
    expect(container).not.toHaveTextContent('unknown_plan')
  })

  it('shows the reference of a plan that came from a signal, and its error alone', async () => {
    const reference = {
      status: 'ok', note: null, run: { id: 1, through: '2026-11-19', stale: true }, kind: 'pullback_end', kind_text: '回调结束', level: 'kind',
      level_text: '回调结束（全部）', optimistic: true,
      stats: { signals: 40, filled: 30, fill_rate: '0.75', tickers: 12, months: 18, win_rate: '0.5333', avg_r: '0.42', median_r: '0.10', q1_r: '-1.00', q3_r: '1.50', payoff: '1.80', max_losing_streak: 4, hold_median: 11, hold_q1: 5, hold_q3: 20, exits: {}, targets: {}, ret: {} },
      control: { level_text: '随机日（全部）', filled: 100, avg_r: '0.10', ret20: '0.01', edge_r: '0.32', edge_ret20: '-0.012' },
      others: [{ kind: 'breakout', kind_text: '放量突破', level: null, level_text: null, signals: 3, avg_r: null }],
    }
    mockApi({
      ...REFERENCES,
      'GET /api/backtest/reference?plan_id=2': { status: 200, body: reference },
      'GET /api/backtest/reference?plan_id=3': { status: 500, body: { error: 'boom' } },
    })
    renderWithClient(<PlansPage id={null} />)
    const region = await within(await screen.findByRole('article', { name: /^CCC / })).findByRole('region', { name: '历史参照' })
    await waitFor(() => expect(region).toHaveTextContent('回调结束（全部） · 回测截至 2026-11-19'))
    for (const text of ['偏乐观', '回测已超过 90 天，建议重跑', '出现 40 次 · 成交率 75.0% · 已结束 30 笔', '胜率 53.3%', '每笔平均 R 0.42', '持有天数中位数 11 天', 'R 四分位 -1.00 ~ 1.50', '比对照高 0.32 R', '20 日涨幅比对照低 1.2%', '放量突破：样本不足']) {
      expect(region).toHaveTextContent(text)
    }
    await waitFor(() => expect(card('NVDA')).toHaveTextContent('服务暂时不可用，请稍后重试'))
    expect(card('NVDA')).toHaveTextContent('入场 $99.00–$101.00')
  })

  it('leaves the group level of the reference blank when there is none', async () => {
    const base = fixture<Record<string, unknown>>('GET_backtest_reference__plan_id')
    const stats = { signals: 4, filled: 3, fill_rate: '0.75', tickers: 2, months: 2, win_rate: null, avg_r: null, median_r: null, q1_r: null, q3_r: null, payoff: null, max_losing_streak: 0, hold_median: 1, hold_q1: 1, hold_q3: 1, exits: {}, targets: {}, ret: {} }
    const body = { ...base, status: 'ok', kind: 'pullback_end', level_text: null, run: { id: 1, through: '2026-11-19', stale: false }, stats, control: null, others: [] }
    mockApi({ ...REFERENCES, 'GET /api/backtest/reference?plan_id=2': { status: 200, body } })
    renderWithClient(<PlansPage id={null} />)
    const region = await within(await screen.findByRole('article', { name: /^CCC / })).findByRole('region', { name: '历史参照' })
    await waitFor(() => expect(region).toHaveTextContent('回测截至 2026-11-19'))
    expect(region).not.toHaveTextContent('null')
  })

  const pending = fixture<{ plans: PlanCardData[] }>('GET_plans__group_pending').plans[0]
  const pendingPlan = (patch: Partial<PlanCardData>) => ({
    ...REFERENCES,
    'GET /api/plans?group=pending': { status: 200, body: { plans: [{ ...pending, ...patch }] } },
  })

  it.each<[string, Partial<PlanCardData>, string]>([
    ['the latest close is above the entry range', { close_above_entry: true }, '最新收盘高于入场区间'],
    ['the position cap leaves no room', { shares: 0, warnings: ['no_room'] }, '仓位已到上限'],
    ['cash is short', { short: true, short_amount: '35.5' }, '钱不够，差 $35.50'],
  ])('warns on a pending plan when %s', async (_name, patch, message) => {
    mockApi(pendingPlan(patch))
    renderWithClient(<PlansPage id={null} />)
    const nvda = await screen.findByRole('article', { name: /^NVDA / })
    expect(within(nvda).getByText(message)).toHaveClass('text-warn')
    // a plan without room suggests no number of shares, not "0 股"
    expect(nvda).not.toHaveTextContent('0 股')
  })

  it('says the entry range of a plan was not computed', async () => {
    mockApi(pendingPlan({ levels: { ...pending.levels, entry_low: null, entry_high: null } }))
    renderWithClient(<PlansPage id={null} />)
    expect(await screen.findByRole('article', { name: /^NVDA / })).toHaveTextContent('入场 没算 · 止损 $96.00')
  })

  const referenceOfCcc = async (body: unknown) => {
    mockApi({ ...REFERENCES, 'GET /api/backtest/reference?plan_id=2': { status: 200, body } })
    renderWithClient(<PlansPage id={null} />)
    return within(await screen.findByRole('article', { name: /^CCC / })).findByRole('region', { name: '历史参照' })
  }
  const noStats = fixture<Record<string, unknown>>('empty/GET_backtest_reference')

  it.each<[string, Record<string, unknown>, string]>([
    ['there is no finished backtest', noStats, '还没有回测结果'],
    ['the sample is too small', { ...noStats, status: 'insufficient', note: '样本不足', run: { id: 1, through: '2026-11-19', stale: false } }, '样本不足'],
    ['the answer carries neither figures nor a reason', { ...noStats, status: 'insufficient', note: null }, '这份计划没有历史参照'],
  ])('says why a plan has no reference figures when %s', async (_name, body, message) => {
    const region = await referenceOfCcc(body)
    await waitFor(() => expect(region.textContent).toBe(message))
  })

  it('dashes the hold and losing streak figures the reference does not have', async () => {
    const stats = { signals: 4, filled: 0, fill_rate: '0', tickers: 2, months: 2, win_rate: null, avg_r: null, median_r: null, q1_r: null, q3_r: null, payoff: null, max_losing_streak: null, hold_median: null, hold_q1: null, hold_q3: null, exits: {}, targets: {}, ret: {} }
    const region = await referenceOfCcc({ ...noStats, status: 'ok', note: null, stats })
    await waitFor(() => expect(region).toHaveTextContent('持有天数中位数 —'))
    expect(region).toHaveTextContent('最长连亏 —')
  })
})
