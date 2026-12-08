import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { LedgerData, PlansData, TodayData } from '@/api/types'
import { notify } from '@/components/ui/sonner'
import { AccountPage } from '@/features/account/AccountPage'
import { ACTION_EVENT } from '@/features/chat/actions'
import { PlansPage } from '@/features/plans/PlansPage'
import { AccountStrip } from '@/features/today/AccountStrip'
import { TodayPage } from '@/features/today/TodayPage'
import { nowInNewYork } from '@/lib/format'
import { fixture, mockApi, type Call, type Reply } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'

let success: ReturnType<typeof vi.spyOn>
let failure: ReturnType<typeof vi.spyOn>
beforeEach(() => {
  success = vi.spyOn(notify, 'success').mockImplementation(() => '')
  failure = vi.spyOn(notify, 'error').mockImplementation(() => '')
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const ok = (body: unknown): Reply => ({ status: 200, body })
const confirmed = (call: Call) => (call.body as { confirmed: boolean }).confirmed
/** Step one answers a preview, step two a written reply. */
const twoStep = (preview: string, onWrite: () => void = () => {}) => (call: Call) => {
  if (!confirmed(call)) return ok({ write: false, preview })
  onWrite()
  return ok({ write: true })
}
const ledger = () => ok(fixture<LedgerData>('GET_ledger'))
const posts = (calls: Call[]) => calls.filter((c) => c.method !== 'GET')
const dialog = (name: string) => screen.getByRole('dialog', { name })
const field = (label: string) => within(dialog('记成交')).getByLabelText(new RegExp(`^${label}`))

async function openTrade() {
  await userEvent.click(within(await screen.findByRole('region', { name: '成交' })).getByRole('button', { name: '记成交' }))
  return dialog('记成交')
}
async function fillTrade() {
  await userEvent.type(field('股票'), 'msft')
  await userEvent.type(field('股数'), '10')
  await userEvent.type(field('价格'), '150.5')
}

describe('record a trade', () => {
  it('starts with the web defaults and refuses incomplete or negative input', async () => {
    mockApi({ 'GET /api/ledger': ledger() })
    renderWithClient(<AccountPage />)
    const form = await openTrade()
    expect(form).toHaveTextContent('记录一笔买入或卖出；买入会关联或补录计划并给出止损单指令。')
    const now = nowInNewYork()
    expect(field('日期（美东）')).toHaveValue(now.date)
    expect(field('时间（美东）')).toHaveValue(now.time)
    expect(field('股数')).toHaveValue('')
    expect(field('手续费')).toHaveValue('')
    expect(within(form).getByRole('combobox', { name: /^方向/ })).toHaveTextContent('买入')
    for (const hint of ['买入时关联到计划的建议股数', '每股成交价', '成交发生在美股交易所，按美东日期', '按美东时间', '可空，默认 0']) {
      expect(form).toHaveTextContent(hint)
    }
    const submit = within(form).getByRole('button', { name: '提交' })
    expect(submit).toBeDisabled()
    await fillTrade()
    expect(submit).toBeEnabled()
    await userEvent.type(field('手续费'), '-1')
    expect(submit).toBeDisabled()
    await userEvent.clear(field('手续费'))
    await userEvent.clear(field('股数'))
    await userEvent.type(field('股数'), '0')
    expect(submit).toBeDisabled()
  })

  it('previews, confirms with the same request_id, and re-reads the account', async () => {
    let written = false
    const after = fixture<LedgerData>('GET_ledger')
    after.trades.unshift({ ...after.trades[0], id: 3, ticker: 'MSFT', quantity: '10', price: '150.50' })
    const api = mockApi({
      'GET /api/ledger': () => (written ? ok(after) : ledger()),
      'POST /api/trades': twoStep('将记录买入 MSFT 10 股，确认后写入。', () => (written = true)),
    })
    renderWithClient(<AccountPage />)
    await openTrade()
    await fillTrade()
    await userEvent.type(field('备注'), ' 开仓 ')
    await userEvent.click(within(dialog('记成交')).getByRole('button', { name: '提交' }))
    const confirm = await screen.findByRole('dialog', { name: '确认记成交' })
    expect(confirm).toHaveTextContent('将记录买入 MSFT 10 股，确认后写入。')
    expect(posts(api.calls)).toHaveLength(1)
    await userEvent.click(within(confirm).getByRole('button', { name: '写入' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    const [first, second] = posts(api.calls).map((c) => c.body as Record<string, unknown>)
    const now = nowInNewYork()
    expect(first).toMatchObject({ ticker: 'msft', side: 'buy', quantity: 10, price: 150.5, fee: 0, note: '开仓', confirmed: false })
    expect(first.executed_at).toMatch(new RegExp(`^${now.date}T\\d\\d:\\d\\d:00-0[45]:00$`))
    expect(first).not.toHaveProperty('plan_id')
    expect(second).toEqual({ ...first, confirmed: true })
    expect(success).toHaveBeenCalledWith('已记录成交')
    expect(await within(screen.getByRole('table', { name: '成交流水' })).findByText('MSFT')).toBeInTheDocument()
    expect(api.urls().filter((u) => u === 'GET /api/account')).toHaveLength(2)
  })

  it.each([
    ['a refusal with its reason', { status: 400, body: { error: 'insufficient_position', detail: '可卖股数不足' } }, '可卖股数不足'],
    ['a missing object', { status: 404, body: { error: 'unknown_plan' } }, '找不到这份计划'],
    ['an unreachable service', { status: 502, body: { error: 'upstream_unavailable' } }, '服务暂时不可用，请稍后重试'],
    ['a network failure', null, '网络连接失败，请稍后重试'],
  ])('keeps the form after %s', async (_name, reply, message) => {
    mockApi({
      'GET /api/ledger': ledger(),
      'POST /api/trades': () => {
        if (!reply) throw new TypeError('Failed to fetch')
        return reply as Reply
      },
    })
    renderWithClient(<AccountPage />)
    await openTrade()
    await fillTrade()
    await userEvent.click(within(dialog('记成交')).getByRole('button', { name: '提交' }))
    expect(await within(dialog('记成交')).findByRole('alert')).toHaveTextContent(message)
    expect(field('股票')).toHaveValue('msft')
    expect(field('价格')).toHaveValue('150.5')
    expect(within(dialog('记成交')).getByRole('button', { name: '提交' })).toBeEnabled()
    expect(success).not.toHaveBeenCalled()
  })

  it('sends one request however often the button is pressed', async () => {
    let release: (reply: Reply) => void = () => {}
    const api = mockApi({ 'GET /api/ledger': ledger(), 'POST /api/trades': () => new Promise<Reply>((r) => (release = r)) })
    renderWithClient(<AccountPage />)
    await openTrade()
    await fillTrade()
    const submit = within(dialog('记成交')).getByRole('button', { name: '提交' })
    await userEvent.dblClick(submit)
    await userEvent.type(field('价格'), '{Enter}')
    expect(posts(api.calls)).toHaveLength(1)
    expect(submit).toBeDisabled()
    release(ok({ write: false, preview: '复述' }))
    expect(await screen.findByRole('dialog', { name: '确认记成交' })).toBeInTheDocument()
  })
})

describe('cash flows and reconciliation', () => {
  it('records a withdrawal with the date at local midnight', async () => {
    const api = mockApi({ 'GET /api/ledger': ledger(), 'POST /api/cash-flows': twoStep('将记录出金 500 美元。') })
    const told = vi.fn()
    window.addEventListener(ACTION_EVENT, told)
    renderWithClient(<AccountPage />)
    await userEvent.click(within(await screen.findByRole('region', { name: '出入金' })).getByRole('button', { name: '记出入金' }))
    const form = dialog('记出入金')
    expect(form).toHaveTextContent('期初、入金、出金或调整；同一时间只有一笔有效期初。')
    const submit = within(form).getByRole('button', { name: '提交' })
    expect(within(form).getByRole('combobox', { name: /^类型/ })).toHaveTextContent('入金')
    await userEvent.type(within(form).getByLabelText(/^金额/), '0')
    expect(submit).toBeDisabled()
    await userEvent.clear(within(form).getByLabelText(/^金额/))
    await userEvent.type(within(form).getByLabelText(/^金额/), '500')
    await userEvent.click(within(form).getByRole('combobox', { name: /^类型/ }))
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['期初', '入金', '出金', '调整'])
    await userEvent.click(screen.getByRole('option', { name: '出金' }))
    await userEvent.type(within(form).getByLabelText(/^生效日期/), '2026-11-03')
    await userEvent.click(submit)
    await userEvent.click(within(await screen.findByRole('dialog', { name: '确认记出入金' })).getByRole('button', { name: '写入' }))
    await waitFor(() => expect(success).toHaveBeenCalledWith('已记录出入金'))
    expect(told.mock.calls.map(([event]) => (event as CustomEvent<string>).detail)).toEqual(['已记录出入金'])
    window.removeEventListener(ACTION_EVENT, told)
    const [first, second] = posts(api.calls).map((c) => c.body as Record<string, unknown>)
    expect(first).toMatchObject({ kind: 'withdrawal', amount: 500, note: '', confirmed: false })
    expect(first.effective_at).toMatch(/^2026-11-03T00:00:00[+-]\d\d:\d\d$/)
    expect(second).toEqual({ ...first, confirmed: true })
  })

  it('records the broker equity from the today page and refreshes the account strip', async () => {
    let written = false
    const today = fixture<TodayData>('GET_today')
    const after = fixture<TodayData>('GET_today')
    after.account.equity = '123456.00'
    const api = mockApi({
      'GET /api/today': () => ok(written ? after : today),
      'POST /api/reconcile': twoStep('将记录对账。', () => (written = true)),
    })
    renderWithClient(<AccountStrip />)
    await userEvent.click(await screen.findByRole('button', { name: '对账' }))
    const form = dialog('对账')
    expect(form).toHaveTextContent('记下券商总资产，系统算出它与账本的差额。')
    expect(form).toHaveTextContent('可空，默认当前交易日')
    expect(within(form).getByRole('button', { name: '提交' })).toBeDisabled()
    await userEvent.type(within(form).getByLabelText(/^券商总资产/), '123456')
    await userEvent.click(within(form).getByRole('button', { name: '提交' }))
    await userEvent.click(within(await screen.findByRole('dialog', { name: '确认对账' })).getByRole('button', { name: '写入' }))
    await waitFor(() => expect(screen.getByRole('region', { name: '账户' })).toHaveTextContent('$123456.00'))
    expect(success).toHaveBeenCalledWith('已记录对账')
    const [first] = posts(api.calls).map((c) => c.body as Record<string, unknown>)
    expect(first).toMatchObject({ equity: 123456, note: '', confirmed: false })
    expect(first).not.toHaveProperty('as_of')
  })
})

describe('void', () => {
  it('writes only after the confirmation, and offers nothing on a voided row', async () => {
    const book = fixture<LedgerData>('GET_ledger')
    book.trades[1] = { ...book.trades[1], voided_by: 1, void_reason: '记错了' }
    const api = mockApi({ 'GET /api/ledger': ok(book), 'POST /api/voids': twoStep('将作废成交记录 2（原因：重复）。确认后写入。') })
    renderWithClient(<AccountPage />)
    const trades = await screen.findByRole('table', { name: '成交流水' })
    await waitFor(() => expect(within(trades).getAllByRole('button', { name: /^作废/ })).toHaveLength(1))
    await userEvent.click(within(trades).getByRole('button', { name: '作废成交 2' }))
    const form = dialog('作废记录')
    expect(posts(api.calls)).toHaveLength(0)
    await userEvent.type(within(form).getByLabelText(/^原因/), '重复')
    await userEvent.click(within(form).getByRole('button', { name: '提交' }))
    const confirm = await screen.findByRole('dialog', { name: '确认作废' })
    expect(confirm).toHaveTextContent('将作废成交记录 2')
    expect(posts(api.calls).every((c) => !confirmed(c))).toBe(true)
    await userEvent.click(within(confirm).getByRole('button', { name: '作废' }))
    await waitFor(() => expect(success).toHaveBeenCalledWith('已作废'))
    expect(posts(api.calls)[1].body).toMatchObject({ kind: 'trade', target_id: 2, reason: '重复', confirmed: true })
    expect(api.urls().filter((u) => u === 'GET /api/ledger').length).toBeGreaterThan(1)
  })

  it('voids a cash flow by its own kind', async () => {
    const api = mockApi({ 'GET /api/ledger': ledger(), 'POST /api/voids': twoStep('将作废出入金记录 1。') })
    renderWithClient(<AccountPage />)
    await userEvent.click(await screen.findByRole('button', { name: '作废出入金 1' }))
    await userEvent.click(within(dialog('作废记录')).getByRole('button', { name: '提交' }))
    await screen.findByRole('dialog', { name: '确认作废' })
    expect(posts(api.calls)[0].body).toMatchObject({ kind: 'cash_flow', target_id: 1, confirmed: false })
  })
})

describe('today actions', () => {
  it('confirms a placed stop order and drops the action', async () => {
    let written = false
    const before = fixture<TodayData>('GET_today')
    const after = { ...before, actions: before.actions.slice(0, 1) }
    const api = mockApi({
      'GET /api/today': () => ok(written ? after : before),
      'POST /api/plans/1/stop-order': twoStep('将确认 AAA 的止损单 36.00。', () => (written = true)),
    })
    const told = vi.fn()
    window.addEventListener(ACTION_EVENT, told, { once: true })
    renderWithClient(<TodayPage session={null} />)
    const actions = await screen.findByRole('region', { name: '今日操作' })
    await waitFor(() => expect(within(actions).getAllByRole('listitem')).toHaveLength(2))
    const row = within(actions).getAllByRole('listitem').find((li) => li.textContent?.includes('AAA'))!
    await userEvent.click(within(row).getByRole('button', { name: '确认已挂单' }))
    const confirm = await screen.findByRole('dialog', { name: '确认已挂单' })
    expect(confirm).toHaveTextContent('将确认 AAA 的止损单 36.00。')
    await userEvent.click(within(confirm).getByRole('button', { name: '确认已挂单' }))
    await waitFor(() => expect(within(screen.getByRole('region', { name: '今日操作' })).getAllByRole('listitem')).toHaveLength(1))
    expect(success).toHaveBeenCalledWith('已确认挂单')
    expect(told).toHaveBeenCalledTimes(1)
    expect(posts(api.calls).map((c) => c.body)).toEqual([
      expect.objectContaining({ price: 36, confirmed: false }),
      expect.objectContaining({ price: 36, confirmed: true }),
    ])
  })

  it('shows a refused stop confirmation as a message', async () => {
    mockApi({ 'POST /api/plans/1/stop-order': { status: 400, body: { error: 'invalid_state', detail: '计划不在持仓中' } } })
    renderWithClient(<TodayPage session={null} />)
    const actions = await screen.findByRole('region', { name: '今日操作' })
    await waitFor(() => expect(within(actions).getAllByRole('listitem')).toHaveLength(2))
    const row = within(actions).getAllByRole('listitem').find((li) => li.textContent?.includes('AAA'))!
    await userEvent.click(within(row).getByRole('button', { name: '确认已挂单' }))
    await waitFor(() => expect(failure).toHaveBeenCalledWith('计划不在持仓中'))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('pre-fills a target sale with the shares to sell', async () => {
    const today = fixture<TodayData>('GET_today')
    today.actions = [{ ...today.actions[1], kind: 'target_sell', sell_quantity: '100', text: '卖出一档' }]
    const api = mockApi({ 'GET /api/today': ok(today), 'POST /api/trades': twoStep('复述') })
    renderWithClient(<TodayPage session={null} />)
    await userEvent.click(await screen.findByRole('button', { name: '记成交' }))
    expect(field('股票')).toHaveValue('AAA')
    expect(field('股数')).toHaveValue('100')
    expect(within(dialog('记成交')).getByRole('combobox', { name: /^方向/ })).toHaveTextContent('卖出')
    await userEvent.type(field('价格'), '44')
    await userEvent.click(within(dialog('记成交')).getByRole('button', { name: '提交' }))
    await screen.findByRole('dialog', { name: '确认记成交' })
    expect(posts(api.calls)[0].body).toMatchObject({ plan_id: 1, side: 'sell', quantity: 100 })
  })
})

describe('plan cards', () => {
  it('raises the stop and shows the new level', async () => {
    let written = false
    const before = fixture<PlansData>('GET_plans__group_holdings')
    const after = fixture<PlansData>('GET_plans__group_holdings')
    after.plans[0].levels.stop = '40.250000'
    const api = mockApi({
      'GET /api/plans?group=holdings': () => ok(written ? after : before),
      'POST /api/plans/2/raise-stop': twoStep('将把止损上调到 40.25。', () => (written = true)),
    })
    renderWithClient(<PlansPage id={null} />)
    const card = await screen.findByRole('article', { name: /^CCC / })
    expect(within(card).queryByRole('button', { name: '取消计划' })).not.toBeInTheDocument()
    await userEvent.click(within(card).getByRole('button', { name: '调高止损' }))
    const form = dialog('调高止损')
    expect(form).toHaveTextContent('止损只上调不下调，且需低于最新收盘。')
    expect(within(form).getByRole('button', { name: '提交' })).toBeDisabled()
    await userEvent.type(within(form).getByLabelText(/^新止损价/), '40.25')
    await userEvent.click(within(form).getByRole('button', { name: '提交' }))
    await userEvent.click(within(await screen.findByRole('dialog', { name: '确认调高止损' })).getByRole('button', { name: '写入' }))
    await waitFor(() => expect(screen.getByRole('article', { name: /^CCC / })).toHaveTextContent('止损 $40.25'))
    expect(success).toHaveBeenCalledWith('已上调止损')
    expect(posts(api.calls)[1].body).toMatchObject({ stop: 40.25, confirmed: true })
  })

  it('cancels a pending plan after the confirmation', async () => {
    let written = false
    const before = fixture<PlansData>('GET_plans__group_pending')
    const api = mockApi({
      'GET /api/plans?group=pending': () => ok(written ? { plans: [] } : before),
      'POST /api/plans/3/cancel': twoStep('将取消 NVDA 的计划。', () => (written = true)),
    })
    renderWithClient(<PlansPage id={null} />)
    const card = await screen.findByRole('article', { name: /^NVDA / })
    expect(within(card).queryByRole('button', { name: '调高止损' })).not.toBeInTheDocument()
    await userEvent.click(within(card).getByRole('button', { name: '取消计划' }))
    const confirm = await screen.findByRole('dialog', { name: '取消计划' })
    expect(confirm).toHaveTextContent('将取消 NVDA 的计划。')
    expect(posts(api.calls)).toHaveLength(1)
    await userEvent.click(within(confirm).getByRole('button', { name: '取消计划' }))
    expect(await screen.findByText('暂无待入场计划')).toBeInTheDocument()
    expect(success).toHaveBeenCalledWith('已取消计划')
  })

  it('records a trade against the plan and adopts a position without one', async () => {
    const api = mockApi({ 'POST /api/trades': twoStep('复述') })
    renderWithClient(<PlansPage id={null} />)
    const card = await screen.findByRole('article', { name: /^NVDA / })
    await userEvent.click(within(card).getByRole('button', { name: '记成交' }))
    expect(field('股票')).toHaveValue('NVDA')
    await userEvent.type(field('股数'), '5')
    await userEvent.type(field('价格'), '100')
    await userEvent.click(within(dialog('记成交')).getByRole('button', { name: '提交' }))
    await screen.findByRole('dialog', { name: '确认记成交' })
    expect(posts(api.calls)[0].body).toMatchObject({ plan_id: 3 })
    await userEvent.keyboard('{Escape}')
    await userEvent.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    await userEvent.click(screen.getByRole('button', { name: '补录持仓' }))
    expect(field('股票')).toHaveValue('')
  })
})

describe('refusals that carry only a code read in Chinese', () => {
  /** The preview succeeds and the write itself is refused. */
  const refusedOnWrite = (error: string) => (call: Call) =>
    confirmed(call) ? { status: 400, body: { error } } : ok({ write: false, preview: '复述' })

  it('shows a bad ticker in the trade form', async () => {
    mockApi({ 'GET /api/ledger': ledger(), 'POST /api/trades': { status: 400, body: { error: 'invalid_ticker' } } })
    renderWithClient(<AccountPage />)
    await openTrade()
    await fillTrade()
    await userEvent.click(within(dialog('记成交')).getByRole('button', { name: '提交' }))
    expect(await within(dialog('记成交')).findByRole('alert')).toHaveTextContent('股票代码不合法，请填美股代码')
  })

  it.each([
    ['not_open', '这份计划不在持仓中，请刷新页面后再试'],
    ['no_bars', '这只股票还没有日线数据'],
  ])('shows %s in the raise-stop form', async (code, message) => {
    mockApi({ 'POST /api/plans/2/raise-stop': refusedOnWrite(code) })
    renderWithClient(<PlansPage id={null} />)
    await userEvent.click(within(await screen.findByRole('article', { name: /^CCC / })).getByRole('button', { name: '调高止损' }))
    await userEvent.type(within(dialog('调高止损')).getByLabelText(/^新止损价/), '40.25')
    await userEvent.click(within(dialog('调高止损')).getByRole('button', { name: '提交' }))
    await userEvent.click(within(await screen.findByRole('dialog', { name: '确认调高止损' })).getByRole('button', { name: '写入' }))
    expect(await within(dialog('调高止损')).findByRole('alert')).toHaveTextContent(message)
  })

  it('says a plan to cancel is no longer pending', async () => {
    mockApi({ 'POST /api/plans/3/cancel': refusedOnWrite('not_pending') })
    renderWithClient(<PlansPage id={null} />)
    await userEvent.click(within(await screen.findByRole('article', { name: /^NVDA / })).getByRole('button', { name: '取消计划' }))
    await userEvent.click(within(await screen.findByRole('dialog', { name: '取消计划' })).getByRole('button', { name: '取消计划' }))
    await waitFor(() => expect(failure).toHaveBeenCalledWith('这份计划已经不是待入场状态，请刷新页面后再试'))
  })

  it('says a stop order was confirmed for a plan that is no longer held', async () => {
    mockApi({ 'POST /api/plans/1/stop-order': refusedOnWrite('not_open') })
    renderWithClient(<TodayPage session={null} />)
    const actions = await screen.findByRole('region', { name: '今日操作' })
    await waitFor(() => expect(within(actions).getAllByRole('listitem')).toHaveLength(2))
    const row = within(actions).getAllByRole('listitem').find((li) => li.textContent?.includes('AAA'))!
    await userEvent.click(within(row).getByRole('button', { name: '确认已挂单' }))
    await userEvent.click(within(await screen.findByRole('dialog', { name: '确认已挂单' })).getByRole('button', { name: '确认已挂单' }))
    await waitFor(() => expect(failure).toHaveBeenCalledWith('这份计划不在持仓中，请刷新页面后再试'))
  })
})
