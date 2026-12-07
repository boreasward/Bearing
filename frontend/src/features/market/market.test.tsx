import { screen, waitFor, within } from '@testing-library/react'
import { mockApi } from '@/test/fixtures'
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
    await waitFor(() => expect(screen.getAllByText('还没有运行记录').length).toBeGreaterThan(0))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('shows a failure with a retry', async () => {
    mockApi({ 'GET /api/market': { status: 500, body: { error: 'boom' } } })
    renderWithClient(<MarketPage />)
    expect(await screen.findByRole('alert')).toHaveTextContent('服务暂时不可用，请稍后重试')
    expect(screen.getByRole('button', { name: '重试' })).toBeInTheDocument()
  })
})
