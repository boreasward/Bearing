import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { AccountData, LedgerData } from '@/api/types'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { AccountPage } from './AccountPage'

afterEach(() => vi.unstubAllGlobals())

const region = (name: string) => screen.getByRole('region', { name })

describe('account', () => {
  it('shows the overview, positions and exposure of the snapshot', async () => {
    mockApi()
    renderWithClient(<AccountPage />)
    expect(screen.getByRole('heading', { level: 1, name: '账户' })).toBeInTheDocument()
    expect(screen.getByText('金额为美元 · 页面时间为北京')).toBeInTheDocument()
    await waitFor(() => expect(region('概览')).toHaveTextContent('$45140.50'))
    const overview = region('概览')
    for (const text of ['现金', '总资产', '$100160.50', '浮动盈亏', '$160.50', '已实现盈亏', '$0.00', '对账差额', '没算', '仓位占比 54.9%（上限 80%），剩余额度 $25108.40', '仓位快照来源：ledger · 2026-11-04']) {
      expect(overview).toHaveTextContent(text)
    }
    const table = within(region('持仓')).getByRole('table', { name: '持仓' })
    const rows = within(table).getAllByRole('row')
    expect(rows[1]).toHaveTextContent('AAA')
    for (const text of ['301.000000', '39.500000', '$150.50']) expect(rows[1]).toHaveTextContent(text)
    for (const text of ['CCC', '1000.000000', '42.970000', '$10.00']) expect(rows[2]).toHaveTextContent(text)
  })

  it('shows the recent ledger, voided rows muted, and loads more on demand', async () => {
    const ledger = fixture<LedgerData>('GET_ledger')
    const many = Array.from({ length: 20 }, (_, i) => ({ ...ledger.trades[0], id: 100 + i }))
    many[0] = { ...many[0], voided_by: 9, void_reason: '录错价格' }
    const api = mockApi({
      'GET /api/ledger': { status: 200, body: { ...ledger, trades: many } },
      'GET /api/ledger?limit=40': { status: 200, body: { ...ledger, trades: many } },
    })
    renderWithClient(<AccountPage />)
    const trades = await screen.findByRole('table', { name: '成交流水' })
    expect(region('成交')).toHaveTextContent('20 条')
    for (const text of ['CCC', '买入', '1000.000000', '$42.97', '$0.00', '有效', '已作废：录错价格']) expect(trades).toHaveTextContent(text)
    expect(within(trades).getByText('已作废：录错价格').closest('tr')).toHaveAttribute('data-muted', 'true')
    const flows = within(region('出入金')).getByRole('table', { name: '出入金流水' })
    expect(flows).toHaveTextContent('期初')
    expect(flows).toHaveTextContent('$100000.00')
    expect(within(region('对账')).getByText('没有对账流水')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: '显示更多' }))
    await waitFor(() => expect(api.urls()).toContain('GET /api/ledger?limit=40'))
  })

  it('warns about negative cash, incomplete exposure and a missing equity', async () => {
    const account = fixture<AccountData>('GET_account') as AccountData & { exposure: { pct: string | null; incomplete: boolean } }
    mockApi({
      'GET /api/account': {
        status: 200,
        body: {
          ...account,
          ledger: { ...account.ledger, cash_negative: true, notes: ['缺少期初资金'], positions: [] },
          exposure: { ...account.exposure, pct: null, incomplete: true },
          reconciliation: { as_of: '2026-11-03', reported: '100000', computed: '99990', difference: '10.00' },
        },
      },
    })
    renderWithClient(<AccountPage />)
    await waitFor(() => expect(region('概览')).toHaveTextContent('现金为负，请核对账本'))
    for (const text of ['缺少期初资金', '仓位占比 —（未提供账户资金）', '有持仓缺日线，占比偏低', '$10.00']) expect(region('概览')).toHaveTextContent(text)
    expect(region('持仓')).toHaveTextContent('没有持仓记录')
  })

  it('shows the reason and a retry when the account cannot be read', async () => {
    mockApi({ 'GET /api/account': { status: 502, body: { error: 'upstream_unavailable' } } })
    renderWithClient(<AccountPage />)
    await waitFor(() => expect(within(region('概览')).getByRole('alert')).toHaveTextContent('服务暂时不可用，请稍后重试'))
    expect(within(region('概览')).getByRole('button', { name: '重试' })).toBeInTheDocument()
  })

  it.each<[string, Partial<LedgerData>, string, string]>([
    ['trades', { trades: [] }, '成交', '没有成交流水'],
    ['cash flows', { cash_flows: [] }, '出入金', '没有出入金流水'],
  ])('says there are no %s', async (_name, patch, block, message) => {
    mockApi({ 'GET /api/ledger': { status: 200, body: { ...fixture<LedgerData>('GET_ledger'), ...patch } } })
    renderWithClient(<AccountPage />)
    expect(await within(await screen.findByRole('region', { name: block })).findByText(message)).toBeInTheDocument()
    expect(region(block)).toHaveTextContent('0 条')
  })

  it('says the unrealized P&L of a position without daily bars was not computed', async () => {
    const account = fixture<AccountData>('GET_account') as AccountData & { ledger: { positions: { unrealized_pnl: string | null }[] } }
    account.ledger.positions[0].unrealized_pnl = null
    mockApi({ 'GET /api/account': { status: 200, body: account } })
    renderWithClient(<AccountPage />)
    const table = await screen.findByRole('table', { name: '持仓' })
    const cells = within(within(table).getAllByRole('row')[1]).getAllByRole('cell')
    expect(cells.at(-1)?.textContent).toBe('没算')
  })

  it('says the room left was not computed', async () => {
    const account = fixture<AccountData>('GET_account') as AccountData & { exposure: Record<string, unknown> }
    mockApi({ 'GET /api/account': { status: 200, body: { ...account, exposure: { ...account.exposure, room: null } } } })
    renderWithClient(<AccountPage />)
    await waitFor(() => expect(region('概览')).toHaveTextContent('仓位占比 54.9%（上限 80%），剩余额度 没算'))
  })
})
