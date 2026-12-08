import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { RetroRecord, RetrospectData } from '@/api/types'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { RetrospectPage } from './RetrospectPage'

afterEach(() => vi.unstubAllGlobals())

const record: RetroRecord = {
  plan_id: 7, ticker: 'MU', status: 'closed', kind: 'planned', origin_kind: 'planned', session: '2026-10-01', ended_session: '2026-10-20', end_reason: null,
  planned: { entry_low: '95.10', entry_high: '97.30', initial_stop: '91.40', target1: '104.70', valid_from: '2026-10-01', valid_until: '2026-10-08', shares: 120 },
  actual: { first_buy: { price: '96.00', session: '2026-10-02', quantity: '120' }, last_sell: { price: '90.00', session: '2026-10-20' }, quantity: '0' },
  outcome: {}, r_multiple: '-1.30', r_text: null, tags: [{ code: 'late_sell_after_stop', text: '止损触及后晚卖 2 个交易日', sessions: 2 }], followed: false,
  hypothetical: { status: 'closed', reason: null, fill_session: '2026-10-02', fill_price: '96.00', exit_session: '2026-10-16', exit_price: '91.40', exit_reason: 'initial_stop', sessions_held: 10, r_multiple: '-1.00' },
  groups: { signal_kinds: ['回调结束'], industry: '半导体' },
}

function filled(): RetrospectData {
  const base = fixture<RetrospectData>('GET_retrospect')
  return {
    ...base,
    empty: false,
    records: [record, { ...record, plan_id: 8, ticker: 'KO', followed: true, tags: [], r_multiple: null, r_text: '没有止损，无法算 R', actual: { first_buy: null, last_sell: null, quantity: '0' }, hypothetical: { ...record.hypothetical!, status: 'not_filled', reason: 'close_below_stop' } }],
    weekly: {
      ...base.weekly,
      ended: 2, followed: 1, deviated: 1, total_r: '-1.30', realized_pnl: '-720.00',
      tag_counts: { 止损触及后晚卖: 1 },
      closed: [{ plan_id: 7, ticker: 'MU', r_multiple: '-1.30', exit_reason: 'initial_stop', tags: ['止损触及后晚卖'] }],
      not_bought: [{ plan_id: 8, ticker: 'KO', end_reason: '过期', hypothetical: null }],
    },
    rules: {
      realized: { signal_kinds: [{ group: '回调结束', sample: 12, win_rate: '0.5', avg_r: '0.25', total_r: '3.00', insufficient: false }], industry: [{ group: '半导体', sample: 2, win_rate: null, avg_r: null, total_r: null, insufficient: true }] },
      hypothetical: { signal_kinds: [], industry: [] },
    },
  }
}

const region = (name: string) => screen.getByRole('region', { name })

describe('retrospect', () => {
  it('says there is nothing to review in an empty ledger', async () => {
    mockApi({ 'GET /api/retrospect?limit=20': { status: 200, body: fixture('GET_retrospect') } })
    renderWithClient(<RetrospectPage />)
    expect(screen.getByRole('heading', { level: 1, name: '复盘' })).toBeInTheDocument()
    expect(await screen.findByText('还没有已结束的计划')).toBeInTheDocument()
  })

  it('shows the week, the records and the rule tables', async () => {
    mockApi({ 'GET /api/retrospect?limit=20': { status: 200, body: filled() } })
    renderWithClient(<RetrospectPage />)
    const week = await screen.findByRole('region', { name: '周汇总' })
    for (const text of ['2026-11-02–2026-11-04', '已结束 2 份', '照做 1 份 · 有偏差 1 份', 'R 合计 -1.30', '本周已实现盈亏 -$720.00', '周初总资产 $100160.50', '本周偏差：止损触及后晚卖 ×1', 'MU：R -1.30（初始止损） · 止损触及后晚卖', 'KO：过期', '本周信号：回调结束 1 次（出计划 0 次）']) {
      expect(week).toHaveTextContent(text)
    }
    const rows = within(within(region('执行复盘')).getByRole('table')).getAllByRole('row')
    for (const text of ['MU', '2026-10-01–2026-10-20', '入场 $95.10–$97.30 · 止损 $91.40 · T1 $104.70 · 建议 120 股', '买 $96.00 × 120（2026-10-02） → 卖 $90.00（2026-10-20）', '-1.30', '止损触及后晚卖 2 个交易日', '照做会在 2026-10-02 成交于 $96.00，2026-10-16 以初始止损 $91.40 离场，R -1.00']) {
      expect(rows[1]).toHaveTextContent(text)
    }
    for (const text of ['KO', '未买入', '没有止损，无法算 R', '照做', '照做未成交：收盘跌破止损']) expect(rows[2]).toHaveTextContent(text)
    const rules = region('规则检验')
    for (const text of ['规则未经验证；样本不足的组不给数', '真实成交', '信号类型', '12', '50.0%', '0.25', '3.00', '假设结果', '暂无']) {
      expect(rules).toHaveTextContent(text)
    }
    // the fixed note above also says 样本不足, so look at the row of the small group itself
    const small = within(rules).getByText('半导体').closest('tr')!
    expect(within(small).getAllByRole('cell').map((cell) => cell.textContent)).toEqual(['半导体', '2', '样本不足', '', ''])
  })

  it('says the equity at both ends of the week was not computed', async () => {
    const data = filled()
    data.weekly = { ...data.weekly, equity_start: null, equity_end: null }
    mockApi({ 'GET /api/retrospect?limit=20': { status: 200, body: data } })
    renderWithClient(<RetrospectPage />)
    const week = await screen.findByRole('region', { name: '周汇总' })
    expect(week).toHaveTextContent('周初总资产 没算')
    expect(week).toHaveTextContent('周末总资产 没算')
  })

  it('says the R of a plan that never bought was not computed', async () => {
    const unbought: RetroRecord = { ...record, status: 'expired', r_multiple: null, r_text: null, actual: { first_buy: null, last_sell: null, quantity: '0' }, hypothetical: null }
    mockApi({ 'GET /api/retrospect?limit=20': { status: 200, body: { ...filled(), records: [unbought] } } })
    renderWithClient(<RetrospectPage />)
    const row = within(await screen.findByRole('region', { name: '执行复盘' })).getAllByRole('row')[1]
    expect(within(row).getAllByRole('cell')[4].textContent).toBe('没算')
  })

  it('leaves the missing R and end reason of the week blank', async () => {
    const data = filled()
    data.weekly = {
      ...data.weekly,
      closed: [{ plan_id: 9, ticker: 'ZZZ', r_multiple: null, exit_reason: 'manual', tags: [] }],
      not_bought: [{ plan_id: 10, ticker: 'KO', end_reason: null, hypothetical: null }],
    }
    mockApi({ 'GET /api/retrospect?limit=20': { status: 200, body: data } })
    renderWithClient(<RetrospectPage />)
    const week = await screen.findByRole('region', { name: '周汇总' })
    expect(week).toHaveTextContent('ZZZ：R （手动）')
    expect(week).toHaveTextContent('KO：')
    expect(week).not.toHaveTextContent('null')
  })

  it('reads another week when one is picked', async () => {
    const other = filled()
    other.weekly = { ...other.weekly, week_start: '2026-10-26', week_end: '2026-10-30', ended: 5 }
    const api = mockApi({
      'GET /api/retrospect?limit=20': { status: 200, body: filled() },
      'GET /api/retrospect?limit=20&week=2026-10-30': { status: 200, body: other },
    })
    renderWithClient(<RetrospectPage />)
    await userEvent.click(await screen.findByRole('combobox', { name: '选择周' }))
    expect(screen.getAllByRole('option')).toHaveLength(9)
    await userEvent.click(screen.getByRole('option', { name: '2026-10-26–2026-10-30' }))
    await waitFor(() => expect(region('周汇总')).toHaveTextContent('已结束 5 份'))
    expect(api.urls()).toContain('GET /api/retrospect?limit=20&week=2026-10-30')
    // the closed trigger shows the Friday alone, as web/ does
    expect(screen.getByRole('combobox', { name: '选择周' })).toHaveTextContent(/^2026-10-30$/)
  })

  it('F7 换周后新数据未到时显示加载态，不显示上一周的数字', async () => {
    mockApi({
      'GET /api/retrospect?limit=20': { status: 200, body: filled() },
      'GET /api/retrospect?limit=20&week=2026-10-30': () => new Promise<never>(() => {}),
    })
    renderWithClient(<RetrospectPage />)
    await userEvent.click(await screen.findByRole('combobox', { name: '选择周' }))
    await userEvent.click(screen.getByRole('option', { name: '2026-10-26–2026-10-30' }))
    expect(await screen.findByRole('status', { name: '加载中' })).toBeInTheDocument()
    expect(screen.queryByText('已结束 2 份')).not.toBeInTheDocument()
    expect(screen.queryByText('MU')).not.toBeInTheDocument()
  })

  it('pages the records 20 → 50 and shows a failure', async () => {
    const many = { ...filled(), records: Array.from({ length: 20 }, (_, i) => ({ ...record, plan_id: i + 1 })) }
    const api = mockApi({
      'GET /api/retrospect?limit=20': { status: 200, body: many },
      'GET /api/retrospect?limit=50': { status: 200, body: many },
    })
    renderWithClient(<RetrospectPage />)
    await userEvent.click(await screen.findByRole('button', { name: '显示更多' }))
    await waitFor(() => expect(api.urls()).toContain('GET /api/retrospect?limit=50'))
    await waitFor(() => expect(screen.queryByRole('button', { name: '显示更多' })).not.toBeInTheDocument())
  })

  it('shows a failure', async () => {
    mockApi({ 'GET /api/retrospect?limit=20': { status: 500, body: { error: 'boom' } } })
    renderWithClient(<RetrospectPage />)
    expect(await screen.findByRole('alert')).toHaveTextContent('服务暂时不可用，请稍后重试')
  })
})
