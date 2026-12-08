import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { MarketData, RunsData, TodayData } from '@/api/types'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { drawerPane } from './panes'

const today = () => fixture<TodayData>('GET_today')
const region = (name: RegExp | string) => screen.findByRole('region', { name })

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('仪表', () => {
  it('shows the five blocks with the figures of the day', async () => {
    mockApi()
    renderWithClient(<>{drawerPane('dash')}</>)
    const actions = await region('今日操作（2）')
    expect(within(actions).getByText('CCC · 未确认止损单')).toBeInTheDocument()
    expect(within(actions).getAllByRole('button', { name: '确认已挂单' })).toHaveLength(2)
    expect(within(actions).getByRole('link', { name: '打开今日' })).toHaveAttribute('href', '#today')

    const account = await region('账户')
    for (const text of ['$100160.50', '$45140.50', '$160.50']) expect(account).toHaveTextContent(text)

    const plans = await region('持仓与计划')
    await waitFor(() => expect(plans).toHaveTextContent('NVDA'))
    expect(plans).toHaveTextContent('入场 $41.97–$43.97 · 止损 $38.98 · T1 $50.98')
    expect(plans).toHaveTextContent('持仓 1000 股 · 成本 $42.97')
    expect(plans).toHaveTextContent('待入场')

    const signals = await region('今日信号（1）')
    expect(signals).toHaveTextContent('MSFT · 回调结束')
    expect(signals).toHaveTextContent('待处理')
    expect(within(signals).getByRole('link', { name: 'MSFT' })).toHaveAttribute('href', '#watch/MSFT')

    const market = await region('市场温度')
    await waitFor(() => expect(market).toHaveTextContent('中性'))
    expect(market).toHaveTextContent('广度 50.00%')
    expect(market).toHaveTextContent('SPY 20 日 1.00%')
    expect(screen.queryByRole('button', { name: '带进对话' })).toBeNull() // without a chat to bring it into
  })

  it('orders the actions and offers to record the target sale with its own quantity', async () => {
    const base = today().actions[0]
    const row = (plan_id: number, ticker: string, kind: string) => ({ ...base, plan_id, ticker, kind, text: kind, sell_quantity: null })
    const target = { ...base, plan_id: 11, ticker: 'AAA', kind: 'target_sell', text: '下次开盘卖出 3 股', quantity: '9', sell_quantity: '3' }
    mockApi({
      'GET /api/today': {
        status: 200,
        body: { ...today(), actions: [row(5, 'HLD', 'hold'), row(6, 'UNC', 'unchecked'), target, row(7, 'SEL', 'sell_next_open'), row(8, 'STP', 'stop_hit_unresolved')] },
      },
    })
    renderWithClient(<>{drawerPane('dash')}</>)
    const actions = await region('今日操作（5）')
    expect(within(actions).getAllByRole('listitem').map((item) => (item.textContent ?? '').slice(0, 3))).toEqual(['STP', 'SEL', 'AAA', 'UNC', 'HLD'])
    const aaa = within(actions).getAllByRole('listitem')[2]
    await userEvent.click(within(aaa).getByRole('button', { name: '记成交' }))
    expect(await screen.findByLabelText('股票')).toHaveValue('AAA')
    expect(screen.getByLabelText('股数')).toHaveValue('3')
  })

  it('explains the empty blocks', async () => {
    mockApi({
      'GET /api/today': { status: 200, body: { ...today(), session: null, actions: [], signals: [] } },
      'GET /api/plans?group=holdings': { status: 200, body: { plans: [] } },
      'GET /api/plans?group=pending': { status: 200, body: { plans: [] } },
      'GET /api/market': { status: 404, body: { error: 'no_run' } },
    })
    renderWithClient(<>{drawerPane('dash')}</>)
    for (const text of ['今日无操作', '无持仓与计划', '今天没有买入信号', '还没有运行记录']) expect(await screen.findByText(text)).toBeInTheDocument()
  })
})

describe('行情', () => {
  it('shows the regime, every ETF by RS20 and the watched stocks', async () => {
    const market = fixture<MarketData>('GET_market')
    const etf = market.etf_table[0]
    const etf_table = Array.from({ length: 9 }, (_, i) => ({ ...etf, etf: `ETF${i}`, rs20: i / 100 }))
    mockApi({ 'GET /api/market': { status: 200, body: { ...market, etf_table } } })
    renderWithClient(<>{drawerPane('market')}</>)
    const card = await region('市场温度')
    expect(card).toHaveTextContent('区制 中性')
    expect(card).toHaveTextContent('52 周新高 / 新低：4 / 2')
    expect(card).toHaveTextContent('50 日线上方占比 50.00%')
    const rows = within(within(card).getByRole('table', { name: '板块 ETF' })).getAllByRole('row').slice(1)
    expect(rows).toHaveLength(9)
    expect(rows[0]).toHaveTextContent('ETF8')
    expect(within(card).getByRole('table', { name: '关注的标的' })).toHaveTextContent('NVDA')
    expect(card).not.toHaveTextContent('宏观')
    expect(screen.getByRole('link', { name: '打开完整行情 ›' })).toHaveAttribute('href', '#market')
  })
})

describe('带进对话', () => {
  it('brings the plan of an action, a plan or a signal, and the ticker of a signal without one', async () => {
    const today = fixture<TodayData>('GET_today')
    today.signals = [{ ...today.signals[0], ticker: 'ZZZ', plan_id: null }]
    mockApi({ 'GET /api/today': { status: 200, body: today } })
    const bring = vi.fn()
    renderWithClient(<>{drawerPane('dash', bring)}</>)
    const section = async (name: RegExp) => within(await screen.findByRole('region', { name }))
    const first = async (name: RegExp) => (await (await section(name)).findAllByRole('button', { name: '带进对话' }))[0]
    await userEvent.click(await first(/^今日操作/))
    expect(bring).toHaveBeenLastCalledWith({ ticker: expect.any(String), id: expect.any(Number) })
    await userEvent.click(await first(/^持仓与计划/))
    expect(bring).toHaveBeenLastCalledWith({ ticker: expect.any(String), id: expect.any(Number) })
    await userEvent.click(await first(/^今日信号/))
    expect(bring).toHaveBeenLastCalledWith({ ticker: 'ZZZ', id: null })
  })

  it('brings an ETF or a watched stock from the market panel', async () => {
    const market = fixture<MarketData>('GET_market')
    mockApi()
    const bring = vi.fn()
    renderWithClient(<>{drawerPane('market', bring)}</>)
    const etfs = await screen.findByRole('table', { name: '板块 ETF' })
    await userEvent.click(within(etfs).getAllByRole('button', { name: '带进对话' })[0])
    expect(bring).toHaveBeenLastCalledWith({ ticker: expect.any(String), id: null })
    const row = market.watch![0]
    await userEvent.click(within(screen.getByRole('table', { name: '关注的标的' })).getAllByRole('button', { name: '带进对话' })[0])
    expect(bring).toHaveBeenLastCalledWith({ ticker: row.ticker, id: row.plan_id })
  })
})

describe('定时任务', () => {
  const runs = () => fixture<RunsData>('GET_runs')

  it('shows the next run and the last four sessions', async () => {
    const one = runs().runs[0]
    const rows = ['2026-10-30', '2026-10-29', '2026-10-28', '2026-10-27', '2026-10-26'].map((session) => ({ ...one, session }))
    mockApi({ 'GET /api/runs': { status: 200, body: { runs: rows, schedule: { ...runs().schedule, next_at: '2026-11-10T03:30:00Z' } } } })
    renderWithClient(<>{drawerPane('jobs')}</>)
    const daily = await region('每日简报')
    await waitFor(() => expect(daily).toHaveTextContent('下次 2026-11-10 11:30:00 北京'))
    expect(within(daily).getAllByRole('listitem')).toHaveLength(4)
    expect(daily).not.toHaveTextContent('2026-10-26')
  })

  it('counts a weekly report only inside the current New York week', async () => {
    const one = runs().runs[0]
    const row = { ...one, session: '2026-11-06', brief: { ...one.brief!, weekly: { present: true, pushed_at: null } } }
    const reply = { status: 200, body: { runs: [row], schedule: runs().schedule } }
    // Sunday 19:30 in New York: still the week of 11-02
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2026-11-09T00:30:00Z'))
    mockApi({ 'GET /api/runs': reply })
    const first = renderWithClient(<>{drawerPane('jobs')}</>)
    const weekly = await region('周报')
    await waitFor(() => expect(weekly).toHaveTextContent('本周窗口：2026-11-02 至 2026-11-06'))
    expect(weekly).toHaveTextContent('已生成 · 未推送')
    first.unmount()
    vi.setSystemTime(new Date('2026-11-09T05:30:00Z'))
    renderWithClient(<>{drawerPane('jobs')}</>)
    const next = await region('周报')
    await waitFor(() => expect(next).toHaveTextContent('本周窗口：2026-11-09 至 2026-11-13'))
    expect(next).toHaveTextContent('本周还没有周报')
  })
})

describe('工具', () => {
  it('lists the 32 tools in four groups, marks the writing ones and collapses', async () => {
    const api = mockApi()
    renderWithClient(<>{drawerPane('tools')}</>)
    expect(screen.getByText('助手在对话里能调用的 32 个工具')).toBeInTheDocument()
    for (const name of ['看数据 · 17', '计划与持仓 · 8', '账本 · 4', '关注与数据 · 3']) expect(screen.getByRole('button', { name })).toBeInTheDocument()
    expect(document.querySelectorAll('code')).toHaveLength(32)
    const savePlan = screen.getByText('save_plan').closest('li')!
    expect(savePlan).toHaveTextContent('保存计划')
    expect(savePlan).toHaveTextContent('给已确认的买入信号保存交易计划；价位、目标位与股数都由系统计算。')
    expect(within(savePlan).getByText('写入')).toBeInTheDocument()
    expect(screen.getByText('raise_stop').closest('li')!).toHaveTextContent('写入 · 先确认')
    expect(screen.getByText('get_market').closest('li')!).not.toHaveTextContent('写入')
    expect(screen.queryByRole('link')).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: '关注与数据 · 3' }))
    expect(screen.queryByText('watchlist_remove')).toBeNull()
    expect(screen.getByText('save_plan')).toBeInTheDocument()
    expect(api.calls).toHaveLength(0)
  })
})
