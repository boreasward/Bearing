import { screen, waitFor, within } from '@testing-library/react'
import type { WatchDetail } from '@/api/types'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { WatchPage } from './WatchPage'

afterEach(() => vi.unstubAllGlobals())

const HISTORY = { 'GET /api/backtest/history?ticker=MSFT': { status: 200, body: fixture('GET_backtest_history') } }
const region = (name: string) => screen.getByRole('region', { name })

describe('watch', () => {
  it('lists the watched stocks and the signal scores', async () => {
    mockApi()
    renderWithClient(<WatchPage ticker={null} />)
    expect(screen.getByRole('heading', { level: 1, name: '关注' })).toBeInTheDocument()
    const list = await screen.findByRole('region', { name: '关注名单' })
    expect(within(list).getByRole('heading', { name: '关注名单 · 3 / 30' })).toBeInTheDocument()
    const rows = within(list).getAllByRole('row')
    for (const text of ['MSFT', '软件', '上升', '回调结束', '上方 0.7% 缺口下沿', '下方 0.3% 缺口上沿']) expect(rows[1]).toHaveTextContent(text)
    for (const text of ['AAA', '持仓', '数据不足', '无信号', '没算']) expect(rows[2]).toHaveTextContent(text)
    expect(within(rows[1]).getByRole('link', { name: 'MSFT' })).toHaveAttribute('href', '#watch/MSFT')
    const score = await screen.findByRole('region', { name: '回调结束' })
    expect(score).toHaveTextContent('出现 1 次')
    expect(score).toHaveTextContent('样本不足')
    expect(score).toHaveTextContent('5 个交易日后：还没有计分')
    expect(screen.getByText('从左边选一只股票，看它的体检。')).toBeInTheDocument()
  })

  it('shows the checkup of one stock with the numbers of the snapshot', async () => {
    mockApi(HISTORY)
    renderWithClient(<WatchPage ticker="MSFT" />)
    const checkup = await screen.findByRole('region', { name: '单只体检' })
    await waitFor(() => expect(checkup).toHaveTextContent('2026-11-04 · 收盘 $150.50 · ATR 2.35'))
    for (const text of ['软件 · 办公与云平台', '收盘在 50 日线上方，50 日线向上', '关注理由：云业务扩张', '$151.50', '缺口下沿 · 2026-10-30', '今天收盘', '$146.68', '20 日线', '不触发买卖', '无数据', '没有已知的财报日', '没有行业数据', '今天有买入信号，还没有计划']) {
      expect(checkup).toHaveTextContent(text)
    }
    const levels = within(region('关键价位')).getAllByRole('listitem').map((li) => li.textContent)
    expect(levels[0]).toContain('$154.50') // far to near above the close
    expect(levels[4]).toContain('今天收盘')
    expect(levels[5]).toContain('$150.00')
    expect(within(region('该信号的计分')).getByRole('region', { name: '回调结束' })).toHaveTextContent('出现 1 次')
  })

  it('shows the plan and the background figures when there are any, and the history table', async () => {
    const detail = fixture<WatchDetail>('GET_watchlist_MSFT')
    const plan = fixture<{ plans: WatchDetail['plan'][] }>('GET_plans__group_pending').plans[0]!
    detail.plan = { ...plan, ticker: 'MSFT', plan_id: 9, shares: 12, short: true, short_amount: '35.5', warnings: ['钱不够，差 35.5 美元', '财报前不追'] }
    detail.checkup.background = {
      pe: { status: 'ok', pe: '32.1', low: '25', high: '40', position: '0.47' },
      earnings: { next_date: '2026-11-20', sessions_to: 12, growth: [{ period: '2026Q3', revenue_yoy: '0.18', net_income_yoy: '-0.02' }], last_gap: { date: '2026-08-01', direction: 'up', pct: '0.041' } },
      industry: { group: '软件', tier: 'favorable', rs20: '0.0451', rs60: '-0.01' },
    }
    const history = {
      status: 'ok', note: null, run: { id: 1, through: '2026-11-19', stale: false }, total: 3,
      rows: [{ session: '2026-03-02', kinds_text: ['回调结束'], status: 'closed', status_text: '已结束', r_net: '1.20', sessions_held: 14, exit_reason_text: '移动止损' }],
    }
    mockApi({ 'GET /api/watchlist/MSFT': { status: 200, body: detail }, 'GET /api/backtest/history?ticker=MSFT': { status: 200, body: history } })
    renderWithClient(<WatchPage ticker="MSFT" />)
    const card = await screen.findByRole('region', { name: '买入计划' })
    for (const text of ['待入场', '$99.00–$101.00', '$96.00', '$108.00', '12 股', '有效至', '2026-11-09', '钱不够，差 $35.50', '财报前不追']) expect(card).toHaveTextContent(text)
    expect(within(card).getByRole('link', { name: '打开计划' })).toHaveAttribute('href', '#plans/9')
    const background = region('背景')
    for (const text of ['PE 32.1，处在自己近一年区间（25–40）的 47% 位置', '下次财报 2026-11-20（12 个交易日后）', '2026Q3 营收同比 +18.0%，利润同比 -2.0%', '上次财报（2026-08-01）后跳空上涨 4.1%', '软件（有利）：相对大盘，近 20 日 +4.5%，近 60 日 -1.0%']) {
      expect(background).toHaveTextContent(text)
    }
    const table = await screen.findByRole('table', { name: '历史信号' })
    for (const text of ['2026-03-02', '回调结束', '已结束（移动止损）', '1.20', '14']) expect(table).toHaveTextContent(text)
    expect(region('这只股票的历史信号')).toHaveTextContent('共 3 次，上面是最近 1 次 · 回测截至 2026-11-19')
  })

  it('names the reason for a stock that is not watched', async () => {
    mockApi({ 'GET /api/watchlist/NOPE': { status: 404, body: { error: 'unknown_ticker' } } })
    renderWithClient(<WatchPage ticker="NOPE" />)
    expect(await screen.findByRole('alert')).toHaveTextContent('这只股票不在关注名单，也没有持仓')
  })

  it('says what to do with an empty list', async () => {
    mockApi({ 'GET /api/watchlist': { status: 200, body: { session: '2026-11-04', cap: 30, items: [] } } })
    renderWithClient(<WatchPage ticker={null} />)
    expect(await screen.findByText('关注名单是空的：在对话里让助手把股票加进关注名单。')).toBeInTheDocument()
  })

  const stock = (patch: (detail: WatchDetail) => void) => {
    const detail = fixture<WatchDetail>('GET_watchlist_MSFT')
    patch(detail)
    return { ...HISTORY, 'GET /api/watchlist/MSFT': { status: 200, body: detail } }
  }
  const pendingPlan = () => fixture<{ plans: WatchDetail['plan'][] }>('GET_plans__group_pending').plans[0]!

  it('says there is no signal record yet', async () => {
    mockApi({ 'GET /api/signals/stats': { status: 200, body: { kinds: [] } } })
    renderWithClient(<WatchPage ticker={null} />)
    expect(await within(await screen.findByRole('region', { name: '信号计分' })).findByText('还没有信号记录')).toBeInTheDocument()
  })

  it('says a stock without daily bars was not computed, whatever levels it carries', async () => {
    const list = fixture<{ items: Record<string, unknown>[] }>('GET_watchlist')
    list.items[0].status = 'no_bar'
    mockApi({ 'GET /api/watchlist': { status: 200, body: list } })
    renderWithClient(<WatchPage ticker={null} />)
    const row = within(await screen.findByRole('region', { name: '关注名单' })).getAllByRole('row')[1]
    expect(row).toHaveTextContent('缺日线')
    expect(row).toHaveTextContent('没算')
    expect(row).not.toHaveTextContent('缺口下沿')
  })

  it.each([
    ['no_bar', '缺日线'],
    ['insufficient', '数据不足'],
  ] as const)('flags a checkup whose status is %s and shows no key levels', async (status, label) => {
    mockApi(stock((detail) => { detail.checkup.status = status; detail.checkup.trend_text = '没有走势' }))
    renderWithClient(<WatchPage ticker="MSFT" />)
    expect(await screen.findByRole('region', { name: '结论' })).toHaveTextContent(label)
    expect(screen.queryByRole('region', { name: '关键价位' })).not.toBeInTheDocument()
  })

  it('says no plan is made on a day without a buy signal', async () => {
    mockApi(stock((detail) => { detail.plan = null; detail.checkup.signals = [] }))
    renderWithClient(<WatchPage ticker="MSFT" />)
    expect(await screen.findByRole('region', { name: '买入计划' })).toHaveTextContent('今天没有买入信号，不出计划。')
  })

  it('says the shares of a plan were not computed', async () => {
    mockApi(stock((detail) => { detail.plan = { ...pendingPlan(), ticker: 'MSFT', shares: null } }))
    renderWithClient(<WatchPage ticker="MSFT" />)
    const card = await screen.findByRole('region', { name: '买入计划' })
    expect(within(card).getByText('股数').nextElementSibling?.textContent).toBe('没算')
  })

  it('says a loss-making stock has no PE', async () => {
    mockApi(stock((detail) => { detail.checkup.background.pe = { status: 'loss', pe: null, low: null, high: null, position: null } }))
    renderWithClient(<WatchPage ticker="MSFT" />)
    expect(await screen.findByRole('region', { name: '背景' })).toHaveTextContent('亏损，无 PE')
  })

  it.each<[string, WatchDetail['checkup']['background']['industry'], string]>([
    ['has too small a sample', { group: '软件', tier: 'insufficient', rs20: '0.01', rs60: '0.02' }, '软件（样本不足）'],
    ['has no strength figures', { group: '软件', tier: 'neutral', rs20: null, rs60: null }, '近 20 日 没算，近 60 日 没算'],
  ])('says the industry of a stock %s', async (_name, industry, message) => {
    mockApi(stock((detail) => { detail.checkup.background.industry = industry }))
    renderWithClient(<WatchPage ticker="MSFT" />)
    expect(await screen.findByRole('region', { name: '背景' })).toHaveTextContent(message)
  })

  it('says there is nothing to score on a day without signals', async () => {
    mockApi(stock((detail) => { detail.stats = [] }))
    renderWithClient(<WatchPage ticker="MSFT" />)
    expect(await screen.findByRole('region', { name: '该信号的计分' })).toHaveTextContent('今天没有信号，没有计分可看。')
  })

  const pastSignals = async (body: unknown) => {
    mockApi({ 'GET /api/backtest/history?ticker=MSFT': { status: 200, body } })
    renderWithClient(<WatchPage ticker="MSFT" />)
    return screen.findByRole('region', { name: '这只股票的历史信号' })
  }
  const noHistory = fixture<Record<string, unknown>>('empty/GET_backtest_history')
  const run = { id: 1, through: '2026-11-19', stale: false }

  it.each<[string, Record<string, unknown>, string]>([
    ['there is no finished backtest', noHistory, '还没有回测结果'],
    ['the last backtest left the stock out', { ...noHistory, status: 'insufficient', note: '上次回测不含这只股票，重跑后才有', run }, '上次回测不含这只股票，重跑后才有'],
    ['the stock never had a buy signal', { ...noHistory, status: 'ok', note: null, run }, '回测区间里这只股票没有出现过买入信号'],
  ])('says why there is no past signal to list when %s', async (_name, body, message) => {
    const block = await pastSignals(body)
    expect(await within(block).findByText(message)).toBeInTheDocument()
    expect(within(block).queryByRole('table')).not.toBeInTheDocument()
  })

  it('warns that the backtest behind the past signals is old', async () => {
    const block = await pastSignals({ ...noHistory, status: 'ok', note: null, run: { ...run, stale: true } })
    await waitFor(() => expect(block).toHaveTextContent('回测已超过 90 天，建议重跑'))
  })
})
