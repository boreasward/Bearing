import { screen, waitFor, within } from '@testing-library/react'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { MarketPage } from './MarketPage'

afterEach(() => vi.unstubAllGlobals())

describe('market', () => {
  it('shows every figure of the snapshot', async () => {
    mockApi()
    renderWithClient(<MarketPage />)
    expect(screen.getByRole('heading', { level: 1, name: '行情' })).toBeInTheDocument()
    const card = await screen.findByRole('region', { name: '市场温度' })
    for (const text of ['中性', '口径 regime-v3', '交易日 2026-11-04', '50 日 50.00%（45/90）', '200 日 50.00%（40/80）', '4 / 2（样本 70）', '1.00%', '领涨', 'DGS10 4.10 · 观测日 2026-11-04 · 20 期变化 0.10（起点 2026-10-05）']) {
      expect(card).toHaveTextContent(text)
    }
    const etf = within(card).getByRole('table', { name: '板块 ETF' })
    for (const text of ['XLK', '2.00%', '1.00%', '没算', '混合']) expect(etf).toHaveTextContent(text)
    const watch = within(card).getByRole('table', { name: '关注的标的' })
    for (const text of ['CCC', '$42.98', '0.00%', 'AAA', '$40.00', 'NVDA']) expect(watch).toHaveTextContent(text)
    expect(within(watch).getByRole('link', { name: '计划 #2' })).toHaveAttribute('href', '#plans/2')
    expect(within(watch).getAllByRole('link', { name: '体检' })[0]).toHaveAttribute('href', '#watch/CCC')
  })

  it('is empty, not broken, before the first run', async () => {
    mockApi({ 'GET /api/market': { status: 404, body: { error: 'no_run' } } })
    renderWithClient(<MarketPage />)
    // the header already reads 还没有运行记录 while loading, so wait for the block itself to settle
    await waitFor(() => expect(document.querySelector('[data-slot="data-block"][data-state="empty"]')).toHaveTextContent('还没有运行记录'))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '重试' })).not.toBeInTheDocument()
  })

  it('shows a failure with a retry', async () => {
    mockApi({ 'GET /api/market': { status: 500, body: { error: 'boom' } } })
    renderWithClient(<MarketPage />)
    expect(await screen.findByRole('alert')).toHaveTextContent('服务暂时不可用，请稍后重试')
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument()
  })

  const withMarket = async (patch: Record<string, unknown>) => {
    mockApi({ 'GET /api/market': { status: 200, body: { ...fixture<Record<string, unknown>>('GET_market'), ...patch } } })
    renderWithClient(<MarketPage />)
    return screen.findByRole('region', { name: '市场温度' })
  }

  it.each<[string, Record<string, unknown>, string, string]>([
    ['ETF figures', { etf_table: [] }, '板块 ETF', '没有 ETF 数据'],
    ['macro series', { macro: {} }, '宏观', '没有宏观数据'],
    ['watched stocks', { watch: [] }, '关注的标的', '没有关注的标的'],
  ])('says there are no %s', async (_name, patch, section, message) => {
    const card = await withMarket(patch)
    expect(within(within(card).getByRole('region', { name: section })).getByText(message)).toBeInTheDocument()
  })

  it('says which figures were not computed', async () => {
    const card = await withMarket({ session: null, breadth: {}, etf_table: [], macro: { DGS10: { value: 4.1, change: 0.1, obs_date: null, change_from: null } } })
    for (const text of ['交易日 没算', '（没算/没算）', '没算 / 没算（样本 没算）', '领涨没算', '观测日 没算', '（起点 没算）']) {
      expect(card).toHaveTextContent(text)
    }
  })

  it('says the state of an ETF was not computed', async () => {
    const card = await withMarket({ etf_table: [{ etf: 'XLK', ret20: 0.02, rs20: 0.01, rs60: 0.03, state: null }] })
    const row = within(within(card).getByRole('table', { name: '板块 ETF' })).getAllByRole('row')[1]
    expect(within(row).getAllByRole('cell').at(-1)).toHaveTextContent('没算')
  })
})
