// Every data block of every page and side panel, while its request is unanswered and when it fails with a 500. The
// other states (no data, not computed, degraded) are tested beside each page.
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import type { Brief } from '@/api/types'
import { AccountPage } from '@/features/account/AccountPage'
import { BacktestPage } from '@/features/backtest/BacktestPage'
import { ChatPage } from '@/features/chat/ChatPage'
import { JobsPage } from '@/features/jobs/JobsPage'
import { MarketPage } from '@/features/market/MarketPage'
import { PlansPage } from '@/features/plans/PlansPage'
import { RetrospectPage } from '@/features/retrospect/RetrospectPage'
import { SettingsView } from '@/features/settings/SettingsView'
import { TodayPage } from '@/features/today/TodayPage'
import { WatchPage } from '@/features/watch/WatchPage'
import { resetLayout } from '@/shell/layout'
import { drawerPane } from '@/shell/panes'
import { fixture, mockApi, type Reply } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { App } from './App'

afterEach(() => vi.unstubAllGlobals())

const CHAT = '00000000-0000-4000-8000-000000000001'
const CALL = `GET /api/chats/${CHAT}/calls?agent_session=chat-${CHAT}-1&ref=call:1`
const REASON = '服务暂时不可用，请稍后重试'

const never = () => new Promise<Reply>(() => {})
const broken: Reply = { status: 500, body: { error: 'internal_error' } }
const noBrief: Reply = { status: 404, body: { error: 'no_brief' } }
// the snapshots only have the reference of plan 1
const reference: Reply = { status: 200, body: fixture('GET_backtest_reference__plan_id') }
const REFERENCES = { 'GET /api/backtest/reference?plan_id=2': reference, 'GET /api/backtest/reference?plan_id=3': reference }

const region = (name: string) => screen.getByRole('region', { name })
const article = (name: RegExp) => screen.findByRole('article', { name })
const loadingIn = (scope: HTMLElement) => within(scope).queryAllByRole('status', { name: '加载中' })
const loading = () => screen.queryAllByRole('status', { name: '加载中' })
const alerts = () => screen.queryAllByRole('alert')
const openEnded = () => userEvent.click(screen.getByRole('button', { name: '已结束' }))

type Case = {
  name: string
  ui: ReactElement
  /** The blocks that have a name; each must be in the state under test. */
  blocks?: string[]
  /** How many blocks of the page are in it, named or not. */
  total: number
  act?: () => Promise<void>
}

describe('while nothing has answered', () => {
  it.each<Case>([
    { name: '今日', ui: <TodayPage session={null} />, blocks: ['账户', '行情'], total: 3 },
    { name: '账户', ui: <AccountPage />, blocks: ['概览', '持仓', '成交', '出入金', '对账'], total: 5 },
    { name: '计划', ui: <PlansPage id={null} />, blocks: ['持仓', '待入场'], total: 2 },
    { name: '计划，展开已结束', ui: <PlansPage id={null} />, total: 3, act: openEnded },
    { name: '关注', ui: <WatchPage ticker={null} />, blocks: ['信号计分'], total: 2 },
    { name: '个股', ui: <WatchPage ticker="MSFT" />, blocks: ['信号计分', '单只体检'], total: 3 },
    { name: '行情', ui: <MarketPage />, total: 1 },
    { name: '复盘', ui: <RetrospectPage />, total: 1 },
    { name: '回测', ui: <BacktestPage />, total: 1 },
    { name: '定时任务', ui: <JobsPage />, total: 1 },
    { name: '对话列表', ui: <ChatPage chatId={null} />, total: 1 },
    { name: '对话', ui: <ChatPage chatId={CHAT} />, total: 1 },
    { name: '设置', ui: <SettingsView onSaved={() => {}} />, total: 1 },
    { name: '仪表面板', ui: drawerPane('dash'), blocks: ['今日操作（0）', '账户', '持仓与计划', '今日信号（0）', '市场温度'], total: 5 },
    { name: '行情面板', ui: drawerPane('market'), total: 1 },
    { name: '任务面板', ui: drawerPane('jobs'), blocks: ['每日简报', '周报'], total: 2 },
  ])('$name says it is loading', async ({ ui, blocks = [], total, act }) => {
    vi.stubGlobal('fetch', vi.fn(never))
    renderWithClient(ui)
    await act?.()
    for (const name of blocks) expect(loadingIn(region(name)), name).toHaveLength(1)
    expect(loading()).toHaveLength(total)
    expect(alerts()).toHaveLength(0)
  })

  it('keeps the actions of the day loading after the brief has arrived', async () => {
    mockApi({ 'GET /api/today': never })
    renderWithClient(<TodayPage session={null} />)
    // three blocks wait at first; the brief's own goes when it arrives
    await waitFor(() => expect(loading()).toHaveLength(2))
    expect(loadingIn(region('账户'))).toHaveLength(1)
  })

  it('keeps the stand-in market loading on a day without a brief', async () => {
    const api = mockApi({ 'GET /api/briefs/latest': noBrief, 'GET /api/market': never })
    renderWithClient(<TodayPage session={null} />)
    await waitFor(() => expect(api.urls()).toContain('GET /api/market'))
    expect(loadingIn(region('行情'))).toHaveLength(1)
  })

  it('shows a plan outside the lists as loading', async () => {
    mockApi({ ...REFERENCES, 'GET /api/plans/999999': never })
    renderWithClient(<PlansPage id={999999} />)
    await article(/^CCC /)
    await article(/^NVDA /)
    // the cards have loading blocks of their own: the one under test stands outside them
    expect(loading().filter((block) => !block.closest('[role="article"]'))).toHaveLength(1)
  })

  it.each([
    ['历史参照', <PlansPage id={null} />, 'GET /api/backtest/reference?plan_id=2', async () => within(await article(/^CCC /)).getByRole('region', { name: '历史参照' })],
    ['这只股票的历史信号', <WatchPage ticker="MSFT" />, 'GET /api/backtest/history?ticker=MSFT', () => screen.findByRole('region', { name: '这只股票的历史信号' })],
    ['工具调用结果', <ChatPage chatId={CHAT} />, CALL, () => screen.findByRole('region', { name: '调用结果' })],
  ])('%s says it is loading', async (_name, ui, request, find) => {
    mockApi({ ...REFERENCES, [request]: never })
    renderWithClient(ui)
    const block = await find()
    expect(loadingIn(block)).toHaveLength(1)
  })

  it('holds the place of a plan history with a skeleton', async () => {
    mockApi({ ...REFERENCES, 'GET /api/plans/2': never })
    renderWithClient(<PlansPage id={2} />)
    const card = await article(/^CCC /)
    // the reference of the same card loads with a skeleton too: wait for it to be done
    await waitFor(() => expect(loading()).toHaveLength(0))
    expect(card.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(1)
  })
})

type Failure = Case & { requests: string[] }

describe('when a request answers 500', () => {
  it.each<Failure>([
    { name: '账户概览与持仓', ui: <AccountPage />, requests: ['GET /api/account'], blocks: ['概览', '持仓'], total: 2 },
    { name: '账本三块', ui: <AccountPage />, requests: ['GET /api/ledger'], blocks: ['成交', '出入金', '对账'], total: 3 },
    { name: '持仓分组', ui: <PlansPage id={null} />, requests: ['GET /api/plans?group=holdings'], blocks: ['持仓'], total: 1 },
    { name: '待入场分组', ui: <PlansPage id={null} />, requests: ['GET /api/plans?group=pending'], blocks: ['待入场'], total: 1 },
    { name: '已结束分组', ui: <PlansPage id={null} />, requests: ['GET /api/plans?group=ended'], total: 1, act: openEnded },
    { name: '关注名单', ui: <WatchPage ticker={null} />, requests: ['GET /api/watchlist'], total: 1 },
    { name: '信号计分', ui: <WatchPage ticker={null} />, requests: ['GET /api/signals/stats'], blocks: ['信号计分'], total: 1 },
    { name: '单只体检', ui: <WatchPage ticker="MSFT" />, requests: ['GET /api/watchlist/MSFT'], blocks: ['单只体检'], total: 1 },
    { name: '历史信号', ui: <WatchPage ticker="MSFT" />, requests: ['GET /api/backtest/history?ticker=MSFT'], blocks: ['这只股票的历史信号'], total: 1 },
    { name: '历史参照', ui: <PlansPage id={null} />, requests: ['GET /api/backtest/reference?plan_id=3'], blocks: ['历史参照'], total: 1 },
    { name: '行情页', ui: <MarketPage />, requests: ['GET /api/market'], total: 1 },
    { name: '复盘页', ui: <RetrospectPage />, requests: ['GET /api/retrospect?limit=20'], total: 1 },
    { name: '回测页', ui: <BacktestPage />, requests: ['GET /api/backtest'], total: 1 },
    { name: '定时任务页', ui: <JobsPage />, requests: ['GET /api/runs'], total: 1 },
    { name: '对话列表页', ui: <ChatPage chatId={null} />, requests: ['GET /api/chats'], total: 1 },
    { name: '对话页', ui: <ChatPage chatId={CHAT} />, requests: [`GET /api/chats/${CHAT}`], total: 1 },
    { name: '设置值', ui: <SettingsView onSaved={() => {}} />, requests: ['GET /api/settings'], total: 1 },
    { name: '设置可选项', ui: <SettingsView onSaved={() => {}} />, requests: ['GET /api/settings/options'], total: 1 },
    { name: '仪表的今日数据', ui: drawerPane('dash'), requests: ['GET /api/today'], blocks: ['今日操作（0）', '账户', '今日信号（0）'], total: 3 },
    { name: '仪表的持仓', ui: drawerPane('dash'), requests: ['GET /api/plans?group=holdings'], blocks: ['持仓与计划'], total: 1 },
    { name: '仪表的待入场', ui: drawerPane('dash'), requests: ['GET /api/plans?group=pending'], blocks: ['持仓与计划'], total: 1 },
    { name: '仪表的市场温度', ui: drawerPane('dash'), requests: ['GET /api/market'], blocks: ['市场温度'], total: 1 },
    { name: '行情面板', ui: drawerPane('market'), requests: ['GET /api/market'], total: 1 },
    { name: '任务面板', ui: drawerPane('jobs'), requests: ['GET /api/runs'], blocks: ['每日简报', '周报'], total: 2 },
  ])('$name gives the Chinese reason and a retry', async ({ ui, requests, blocks = [], total, act }) => {
    mockApi({ ...REFERENCES, ...Object.fromEntries(requests.map((request) => [request, broken])) })
    renderWithClient(ui)
    await act?.()
    // a plan card appears only after its list, and the reference inside it after that
    await waitFor(() => expect(alerts().length).toBeGreaterThanOrEqual(total))
    await waitFor(() => expect(loading()).toHaveLength(0))
    expect(alerts()).toHaveLength(total)
    for (const alert of alerts()) expect(alert).toHaveTextContent(REASON)
    expect(screen.getAllByRole('button', { name: '重试' })).toHaveLength(total)
    for (const name of blocks) {
      const found = screen.getAllByRole('region', { name }).flatMap((block) => within(block).queryAllByRole('alert'))
      expect(found, name).toHaveLength(1)
    }
  })

  it('reads again when 重试 is pressed', async () => {
    let answers = 0
    mockApi({ 'GET /api/market': () => (answers++ === 0 ? broken : { status: 200, body: fixture('GET_market') }) })
    renderWithClient(<MarketPage />)
    await userEvent.click(await screen.findByRole('button', { name: '重试' }))
    expect(await screen.findByRole('region', { name: '市场温度' })).toBeInTheDocument()
    expect(alerts()).toHaveLength(0)
  })

  it('fails the account strip and the actions of the day, and keeps the brief', async () => {
    const brief = { ...fixture<Brief>('GET_briefs_latest'), sections: [{ key: 'summary', title: '总结', markdown: '大盘平稳' }] }
    mockApi({ 'GET /api/today': broken, 'GET /api/briefs/latest': { status: 200, body: brief } })
    renderWithClient(<TodayPage session={null} />)
    await waitFor(() => expect(alerts()).toHaveLength(2))
    for (const alert of alerts()) expect(alert).toHaveTextContent(REASON)
    expect(within(region('账户')).getByRole('alert')).toBeInTheDocument()
    expect(await screen.findByRole('region', { name: '总结' })).toHaveTextContent('大盘平稳')
  })

  it('says why in the brief and the market when the brief cannot be read, and keeps the rest', async () => {
    mockApi({ 'GET /api/briefs/latest': broken })
    renderWithClient(<TodayPage session={null} />)
    await waitFor(() => expect(within(region('行情')).getByRole('alert')).toHaveTextContent(REASON))
    expect(region('简报')).toHaveTextContent(REASON)
    expect(await screen.findByRole('region', { name: '今日操作' })).toHaveTextContent('AAA')
    await waitFor(() => expect(region('账户')).toHaveTextContent('$100160.50'))
  })

  it('only drops the brief picker when the list of briefs cannot be read', async () => {
    const api = mockApi({ 'GET /api/briefs?limit=30': broken })
    renderWithClient(<TodayPage session={null} />)
    await screen.findByRole('region', { name: '今日操作' })
    await waitFor(() => expect(loading()).toHaveLength(0))
    expect(api.urls()).toContain('GET /api/briefs?limit=30')
    expect(screen.queryByRole('combobox', { name: '选择简报' })).toBeNull()
    expect(alerts()).toHaveLength(0)
  })

  it('says why the stand-in market of a day without a brief is missing', async () => {
    mockApi({ 'GET /api/briefs/latest': noBrief, 'GET /api/market': broken })
    renderWithClient(<TodayPage session={null} />)
    await waitFor(() => expect(region('行情')).toHaveTextContent(REASON))
  })

  it('says a tool call result could not be read', async () => {
    mockApi({ [CALL]: broken })
    renderWithClient(<ChatPage chatId={CHAT} />)
    const block = await screen.findByRole('region', { name: '调用结果' })
    await waitFor(() => expect(within(block).getByRole('alert')).toHaveTextContent('调用结果加载失败，请重试'))
    expect(within(block).getByRole('button', { name: '重试' })).toBeInTheDocument()
  })

  // neither of these two is put into Chinese: web/ shows the code for the first and "HTTP 500" for the second
  it('shows the answer for a plan outside the lists that cannot be read', async () => {
    mockApi({ ...REFERENCES, 'GET /api/plans/999999': broken })
    renderWithClient(<PlansPage id={999999} />)
    expect(await screen.findByRole('alert')).toHaveTextContent('internal_error')
  })

  it('shows the answer for a plan history that cannot be read', async () => {
    mockApi({ ...REFERENCES, 'GET /api/plans/2': broken })
    renderWithClient(<PlansPage id={2} />)
    const card = await article(/^CCC /)
    expect(await within(card).findByText('internal_error')).toBeInTheDocument()
  })
})

// web/'s rail has no loading or failure state of its own: until the chats arrive it lists none
describe('the chat list of the rail', () => {
  beforeEach(() => {
    localStorage.clear()
    localStorage.setItem('ws.nav.segment', 'chats')
    resetLayout()
  })
  afterEach(() => {
    localStorage.clear()
    resetLayout()
  })

  it.each([
    ['unanswered', never],
    ['failing', broken],
  ])('lists none while the request is %s', async (_name, reply) => {
    const api = mockApi({ 'GET /api/chats': reply })
    window.history.replaceState(null, '', '/#jobs')
    render(<App />)
    await waitFor(() => expect(api.urls()).toContain('GET /api/chats'))
    expect(screen.getByRole('navigation', { name: '对话列表' })).toHaveTextContent('还没有对话')
  })
})
