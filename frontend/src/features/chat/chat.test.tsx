import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { ChatPage } from './ChatPage'

afterEach(() => vi.unstubAllGlobals())

const ID = '00000000-0000-4000-8000-000000000001'
const SESSION = `chat-${ID}-1`
const callKey = (ref: string) => `GET /api/chats/${ID}/calls?agent_session=${SESSION}&ref=${ref}`
const call = (tool: string, result: unknown, extra: object = {}) => ({
  status: 200,
  body: { ref: 'call:1', tool, args: {}, result, error: null, called_at: '2026-11-04T03:30:00Z', truncated: false, result_available: true, ...extra },
})

type Detail = { chat: Record<string, unknown>; messages: Record<string, unknown>[] }
function detail(patch: { content?: string; refs?: string[]; user?: string; agentSession?: string | null; readOnly?: boolean } = {}) {
  const body = fixture<Detail>(`GET_chats_${ID}`)
  const [user, assistant] = body.messages
  if (patch.user) user.content = patch.user
  if (patch.content) assistant.content = patch.content
  if (patch.refs) assistant.tool_refs = patch.refs
  if (patch.agentSession !== undefined) assistant.agent_session = patch.agentSession
  if (patch.readOnly) body.chat.read_only = true
  return { status: 200, body }
}

describe('chat history', () => {
  it('shows the messages and the result of each call', async () => {
    const api = mockApi({ [`GET /api/chats/${ID}`]: detail(), [callKey('call:1')]: call('get_account', { equity: '100000.00', as_of: '2026-11-03' }) })
    renderWithClient(<ChatPage chatId={ID} />)
    expect(await screen.findByText('现在的持仓怎么样？')).toBeInTheDocument()
    const turn = screen.getByRole('article', { name: '助手回合' })
    expect(turn).toHaveTextContent('持有 AAA 与 CCC，详见账户页。')
    const card = await within(turn).findByRole('region', { name: '账户' })
    await waitFor(() => expect(card).toHaveTextContent('对账总资产：$100000.00 · 2026-11-03'))
    expect(card).toHaveTextContent('get_account · call:1 · 2026-11-04 11:30:00 北京')
    expect(card).toHaveTextContent('没有持仓记录')
    expect(api.calls.every((c) => c.method === 'GET')).toBe(true)
    expect(screen.queryByRole('button', { name: '取消' })).not.toBeInTheDocument()
  })

  it('renders each kind of result as the web cards do', async () => {
    const refs = [1, 2, 3, 4, 5, 6, 7, 8, 9].map((n) => `call:${n}`)
    const results: Record<string, ReturnType<typeof call>> = {
      'call:1': call('get_agenda', { session: '2026-11-04', holdings: [{ ticker: 'AAA', done: true, plan_id: 1 }], signals: [], summary_done: false }),
      'call:2': call('get_price_bars', [{ date: '2026-11-04', open: '10.00', high: '11.00', low: '9.50', close: '10.50', volume: 1200 }]),
      'call:3': call('compute_plan_levels', {
        levels: { entry_low: '99.00', entry_high: '101.00', stop: '96.00', target1: '108.00' }, target_sources: ['前高'], sizing: { shares: 12 },
        signals: [{ text: '回调结束' }], atr: '2.35', ref_price: '100.00', session: '2026-11-04', valid_until: '2026-11-09',
      }),
      'call:4': call('get_plans', [{ id: 7, ticker: 'MU', status: 'open', entry_low: '95', entry_high: '97', stop: '91', target1: '104', quantity: '10', avg_cost: '96', thesis: '周期向上' }]),
      'call:5': call('record_trade', { trade: { ticker: 'MU', side: 'buy', quantity: '10', price: '96.00' }, plan: { id: 7 }, stop_order: { quantity: '10', price: '91.00' }, outcome: null }),
      'call:6': call('save_summary', { summary: '今天没有操作' }),
      'call:7': call('get_earnings', { ticker: 'MU', next_date: '2026-12-18' }),
      'call:8': call('record_cash_flow', { write: false, preview: '入金 1000 美元，确认吗？' }),
      'call:9': call('get_market', { error: 'no_run' }),
    }
    mockApi({ [`GET /api/chats/${ID}`]: detail({ refs }), ...Object.fromEntries(refs.map((ref) => [callKey(ref), results[ref]])) })
    renderWithClient(<ChatPage chatId={ID} />)
    const card = (name: string) => screen.findByRole('region', { name })
    const expectIn = async (name: string, texts: string[]) => {
      const region = await card(name)
      await waitFor(() => {
        for (const text of texts) expect(region).toHaveTextContent(text)
      })
    }
    await expectIn('待办清单', ['持仓复查', 'AAA · 已完成 · 计划 #1', '信号确认', '无', '一句话总结：还没写'])
    await expectIn('日线', ['日期', '2026-11-04', '10.50', '1200'])
    await expectIn('计划价位', ['第一目标位 $108.00 前高', '信号：回调结束', 'ATR 2.35', '参考价 $100.00', '2026-11-04 · 有效至 2026-11-09'])
    await expectIn('计划快照', ['MU', '已买入', '持仓 10 股 · 成本 $96.00', '周期向上', '打开计划'])
    await expectIn('成交记录', ['MU · 买入 10 股 @ $96.00', '计划 #7', '止损挂单：10 股 @ $91.00', '平仓结果：没算', '已写入'])
    await expectIn('记录', ['今天没有操作'])
    await expectIn('财报日', ['股票', 'MU', '2026-12-18'])
    await expectIn('账户', ['待确认', '入金 1000 美元，确认吗？'])
    await expectIn('市场温度', ['还没有运行记录'])
  })

  it('says when a result cannot be shown', async () => {
    let attempts = 0
    mockApi({
      [`GET /api/chats/${ID}`]: detail({ refs: ['call:1', 'call:2', 'call:3'], readOnly: true }),
      [callKey('call:1')]: call('get_account', null, { result_available: false }),
      [callKey('call:2')]: call('get_news', {}, { truncated: true }),
      [callKey('call:3')]: () => (++attempts === 1 ? { status: 500, body: { error: 'boom' } } : call('save_summary', { summary: '补上了' })),
    })
    renderWithClient(<ChatPage chatId={ID} />)
    expect(await screen.findByText('这次调用早于 v3.2.1，没有保留结果')).toBeInTheDocument()
    expect(await screen.findByText('调用结果过大，只保留了截断记录')).toBeInTheDocument()
    expect(await screen.findByText('调用结果加载失败，请重试')).toBeInTheDocument()
    expect(screen.getByText('该对话在切换运行时后变为只读，可看不可写。')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '重试' }))
    expect(await screen.findByText('补上了')).toBeInTheDocument()
  })

  it('marks a call without an agent session as not traceable', async () => {
    mockApi({ [`GET /api/chats/${ID}`]: detail({ agentSession: null }) })
    renderWithClient(<ChatPage chatId={ID} />)
    expect(await screen.findByText('调用已完成，结果不可追溯')).toBeInTheDocument()
  })

  it('shows the context chips of a question and links the refs in an answer', async () => {
    mockApi({ [`GET /api/chats/${ID}`]: detail({ user: '[MU · 计划 #7] [AAA] 还拿着吗', content: '见 call:1。' }), [callKey('call:1')]: call('save_summary', { summary: '拿着' }) })
    renderWithClient(<ChatPage chatId={ID} />)
    expect(await screen.findByText('还拿着吗')).toBeInTheDocument()
    expect(screen.getByText('MU · 计划 #7')).toBeInTheDocument()
    expect(screen.getByText('AAA')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'call:1' })).toBeInTheDocument()
  })

  it('shows why a chat cannot be opened', async () => {
    mockApi({ 'GET /api/chats/nope': { status: 404, body: { error: 'no_chat' } } })
    renderWithClient(<ChatPage chatId="nope" />)
    expect(await screen.findByRole('alert')).toHaveTextContent('找不到这段对话')
  })

  /** The card of the one call the answer refers to. */
  const resultCard = async (reply: ReturnType<typeof call>, title: string) => {
    mockApi({ [`GET /api/chats/${ID}`]: detail({ refs: ['call:1'] }), [callKey('call:1')]: reply })
    renderWithClient(<ChatPage chatId={ID} />)
    return screen.findByRole('region', { name: title })
  }

  it.each<[string, unknown, string, string]>([
    ['get_news', [], '新闻', '这次查询没有返回记录'],
    ['get_price_bars', [], '日线', '没有可用的日线'],
    ['get_plans', { plans: [] }, '计划快照', '没有符合条件的计划'],
  ])('says %s found nothing', async (tool, result, title, message) => {
    const card = await resultCard(call(tool, result), title)
    expect(within(card).getByText(message)).toBeInTheDocument()
    expect(within(card).queryByRole('table')).not.toBeInTheDocument()
  })

  it('shows the error a call was recorded with', async () => {
    const card = await resultCard(call('get_account', null, { error: 'unknown_plan' }), '账户')
    expect(within(card).getByRole('alert')).toHaveTextContent('找不到这份计划')
  })

  it.each<[string, unknown, string, string]>([
    ['get_account', { ledger: { cash: '-1.00', cash_negative: true } }, '账户', '现金为负，请核对账本'],
    ['get_account', { ledger: { cash: '-1.00', notes: ['缺少期初资金'] } }, '账户', '缺少期初资金'],
    ['compute_plan_levels', { levels: { stop: '96.00' }, short: true, short_amount: '35.5' }, '计划价位', '钱不够，差 $35.50'],
  ])('carries the warning of a %s result', async (tool, result, title, message) => {
    const card = await resultCard(call(tool, result), title)
    expect(card).toHaveTextContent(message)
  })

  it('says which parts of a trade record were not computed', async () => {
    const card = await resultCard(call('record_trade', { trade: { ticker: 'MU', quantity: '10', price: '96.00' } }), '成交记录')
    expect(card).toHaveTextContent('MU · 没算 10 股 @ $96.00')
    expect(card).toHaveTextContent('计划变化：没算')
  })
})

describe('actions on result cards, as in web/', () => {
  const show = async (reply: ReturnType<typeof call>, title: string) => {
    mockApi({ [`GET /api/chats/${ID}`]: detail({ refs: ['call:1'] }), [callKey('call:1')]: reply })
    renderWithClient(<ChatPage chatId={ID} />)
    const card = await screen.findByRole('region', { name: title })
    await waitFor(() => expect(card).toHaveTextContent('get_'))
    return card
  }
  const chips = () => screen.queryAllByRole('button', { name: /^移除/ }).map((button) => button.getAttribute('aria-label'))

  it.each<[string, unknown, string, string]>([
    ['get_earnings', { ticker: 'MU', next_date: '2026-12-18' }, '财报日', 'MU'],
    ['get_plans', [{ id: 7, ticker: 'MU', status: 'open' }], '计划快照', 'MU · 计划 #7'],
    ['record_trade', { trade: { ticker: 'MU', plan_id: 7 } }, '成交记录', 'MU · 计划 #7'],
    ['save_holding_review', { plan: { id: 7, ticker: 'MU' }, reasons: '仍成立' }, '记录', 'MU · 计划 #7'],
  ])('就这个继续问 on a %s card puts its subject into the question', async (tool, result, title, chip) => {
    mockApi({ [`GET /api/chats/${ID}`]: detail({ refs: ['call:1'] }), [callKey('call:1')]: call(tool, result) })
    renderWithClient(<ChatPage chatId={ID} />)
    const card = await screen.findByRole('region', { name: title })
    await userEvent.click(await within(card).findByRole('button', { name: '就这个继续问' }))
    expect(chips()).toEqual([`移除 ${chip}`])
    expect(screen.getByRole('textbox', { name: '提问' })).toHaveFocus()
  })

  it('offers no follow-up on a preview or an error', async () => {
    const card = await show(call('get_earnings', { ticker: 'MU', write: false, preview: '确认吗' }), '财报日')
    expect(within(card).queryByRole('button', { name: '就这个继续问' })).not.toBeInTheDocument()
  })

  it('has a follow-up and a trade form for each of several plans', async () => {
    const card = await show(call('get_plans', [{ id: 7, ticker: 'MU', shares: 10 }, { id: 8, ticker: 'AMD' }]), '计划快照')
    const follow = within(card).getAllByRole('button', { name: '就这个继续问' })
    expect(follow).toHaveLength(2)
    await userEvent.click(follow[1])
    expect(chips()).toEqual(['移除 AMD · 计划 #8'])
    await userEvent.click(within(card).getAllByRole('button', { name: '记成交' })[0])
    const form = await screen.findByRole('dialog')
    expect(within(form).getByDisplayValue('MU')).toBeInTheDocument()
    expect(within(form).getByDisplayValue('10')).toBeInTheDocument()
  })

  it('records cash and reconciles from the account card, and brings a position into the question', async () => {
    const card = await show(call('get_account', { ledger: { positions: [{ ticker: 'AAA', quantity: '10' }] } }), '账户')
    await userEvent.click(within(card).getByRole('button', { name: '带进对话' }))
    expect(chips()).toEqual(['移除 AAA'])
    expect(within(card).getByRole('button', { name: '对账' })).toBeEnabled()
    await userEvent.click(within(card).getByRole('button', { name: '记出入金' }))
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
  })
})
