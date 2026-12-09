// AC-14: every place of web/ where a row or a card can be taken into the chat, and what each one takes.
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { LedgerData, MarketData, Retrospect } from '@/api/types'
import { AccountPage } from '@/features/account/AccountPage'
import { MarketPage } from '@/features/market/MarketPage'
import { PlansPage } from '@/features/plans/PlansPage'
import { RetrospectPage } from '@/features/retrospect/RetrospectPage'
import { TodayPage } from '@/features/today/TodayPage'
import { WatchPage } from '@/features/watch/WatchPage'
import { listenForBrought } from '@/test/brought'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'

let brought: ReturnType<typeof listenForBrought>
beforeEach(() => void (brought = listenForBrought()))
afterEach(() => {
  brought.stop()
  vi.unstubAllGlobals()
})

const NO_SIGNAL = { status: 200, body: fixture('GET_backtest_reference__plan_id') }
const bringIn = (scope: HTMLElement) => userEvent.click(within(scope).getByRole('button', { name: '带进对话' }))

describe('带进对话 on the pages', () => {
  it('today: an action takes its plan', async () => {
    mockApi({ 'GET /api/briefs?limit=30': { status: 200, body: fixture('GET_briefs') } })
    renderWithClient(<TodayPage session={null} />)
    const actions = await screen.findByRole('region', { name: '今日操作' })
    const row = within(actions).getAllByRole('listitem')[0]
    await bringIn(row)
    expect(brought.chips).toEqual([{ ticker: 'CCC', id: 2 }])
  })

  it('account: a position takes its ticker, a trade its plan or else its ticker', async () => {
    const ledger = fixture<LedgerData>('GET_ledger')
    const trades = [
      { ...ledger.trades[0], id: 101, ticker: 'AAA', plan_id: 7 },
      { ...ledger.trades[0], id: 102, ticker: 'BBB', plan_id: null },
    ]
    mockApi({ 'GET /api/ledger': { status: 200, body: { ...ledger, trades } } })
    renderWithClient(<AccountPage />)
    const positions = await screen.findByRole('table', { name: '持仓' })
    await bringIn(within(positions).getAllByRole('row')[1])
    const rows = within(await screen.findByRole('table', { name: '成交流水' })).getAllByRole('row')
    await bringIn(rows[1])
    await bringIn(rows[2])
    expect(brought.chips).toEqual([
      { ticker: 'AAA', id: null },
      { ticker: 'AAA', id: 7 },
      { ticker: 'BBB', id: null },
    ])
  })

  it('plans: a plan card takes its plan', async () => {
    mockApi({ 'GET /api/backtest/reference?plan_id=2': NO_SIGNAL, 'GET /api/backtest/reference?plan_id=3': NO_SIGNAL })
    renderWithClient(<PlansPage id={null} />)
    await bringIn(await screen.findByRole('article', { name: /^CCC / }))
    await bringIn(screen.getByRole('article', { name: /^NVDA / }))
    expect(brought.chips).toEqual([
      { ticker: 'CCC', id: 2 },
      { ticker: 'NVDA', id: 3 },
    ])
  })

  it('retrospect: an ended plan takes that plan', async () => {
    const view = fixture<Retrospect>('GET_retrospect')
    const record = {
      plan_id: 11, ticker: 'MSFT', session: '2026-10-01', ended_session: '2026-10-20', end_reason: null,
      planned: { entry_low: '1', entry_high: '2', initial_stop: '1', target1: '3', shares: 10 }, actual: { first_buy: null, last_sell: null, quantity: '0' },
      r_multiple: null, r_text: null, followed: true, tags: [], hypothetical: null,
    }
    mockApi({ 'GET /api/retrospect?limit=20': { status: 200, body: { ...view, empty: false, records: [record] } } })
    renderWithClient(<RetrospectPage />)
    const section = await screen.findByRole('region', { name: '执行复盘' })
    await bringIn(within(section).getAllByRole('row')[1])
    expect(brought.chips).toEqual([{ ticker: 'MSFT', id: 11 }])
  })

  it('watch: a checkup takes its ticker', async () => {
    mockApi({ 'GET /api/backtest/history?ticker=MSFT': { status: 200, body: fixture('GET_backtest_history') } })
    renderWithClient(<WatchPage ticker="MSFT" />)
    const checkup = await screen.findByRole('region', { name: '单只体检' })
    await userEvent.click(await within(checkup).findByRole('button', { name: '带进对话' }))
    expect(brought.chips).toEqual([{ ticker: 'MSFT', id: null }])
  })

  it('market: a watched stock takes its plan or else its ticker; the ETF table offers nothing', async () => {
    mockApi()
    renderWithClient(<MarketPage />)
    const watch = await screen.findByRole('table', { name: '关注的标的' })
    const market = fixture<MarketData>('GET_market')
    const rows = within(watch).getAllByRole('row')
    for (const row of rows.slice(1)) await bringIn(row)
    expect(brought.chips).toEqual(market.watch!.map((row) => ({ ticker: row.ticker, id: row.plan_id })))
    expect(brought.chips.some((chip) => chip.id !== null)).toBe(true)
    expect(within(screen.getByRole('table', { name: '板块 ETF' })).queryByRole('button', { name: '带进对话' })).toBeNull()
  })

  it('today: the brief market card offers nothing, as in web/', async () => {
    mockApi({ 'GET /api/briefs?limit=30': { status: 200, body: fixture('GET_briefs') } })
    renderWithClient(<TodayPage session={null} />)
    const card = await screen.findByRole('region', { name: '行情' })
    expect(within(card).queryByRole('button', { name: '带进对话' })).toBeNull()
  })
})
