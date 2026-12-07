import { screen, within } from '@testing-library/react'
import type { BacktestPage as Data } from '@/api/types'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { BacktestPage } from './BacktestPage'

afterEach(() => vi.unstubAllGlobals())

describe('backtest', () => {
  it('shows the run and the four tables of the snapshot', async () => {
    mockApi()
    renderWithClient(<BacktestPage />)
    const data = fixture<Data>('GET_backtest')
    expect(screen.getByRole('heading', { level: 1, name: '回测' })).toBeInTheDocument()
    const run = await screen.findByRole('region', { name: '运行信息' })
    expect(run).toHaveTextContent(`回测截至 ${data.run!.through} · 起算 ${data.run!.start}`)
    expect(run).toHaveTextContent(`股票池 ${data.run!.pool_size} 只（成分股截至 ${data.run!.pool_as_of}）`)
    expect(run).toHaveTextContent(`信号 ${data.run!.counts.signals} 次 · 对照 ${data.run!.counts.controls} 次`)
    for (const note of data.notes) expect(within(run).getByText(note)).toBeInTheDocument()
    const byKind = screen.getByRole('table', { name: '按信号类型' })
    // signals, filled, tickers, months, fill rate, win rate, avg R, payoff, hold, 5/10/20
    for (const text of ['回调结束', '40', '7', '13', '100.0%', '65.0%', '0.30', '1.00', '1.0%', '2.0%', '3.0%', '样本不足', '全部股票', '-0.13', '比对照高 0.43 R']) {
      expect(byKind).toHaveTextContent(text)
    }
    expect(screen.getByRole('table', { name: '信号类型 × 市场环境' })).toHaveTextContent(data.by_kind_regime[0].level_text)
    expect(screen.getByRole('table', { name: '信号类型 × 行业' })).toHaveTextContent('回调结束 × 电子')
    const year = screen.getByRole('table', { name: '按年份' })
    for (const row of data.by_year) expect(year).toHaveTextContent(String(row.year))
  })

  it('shows only the note when the result cannot be used', async () => {
    const data = fixture<Data>('GET_backtest')
    mockApi({ 'GET /api/backtest': { status: 200, body: { ...data, status: 'stale_params', note: '参数改过了，请重跑回测', by_kind: [], by_kind_regime: [], by_kind_industry: [], by_year: [] } } })
    renderWithClient(<BacktestPage />)
    expect(await screen.findByText('参数改过了，请重跑回测')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: '运行信息' })).toBeInTheDocument()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
  })

  it('shows a failure', async () => {
    mockApi({ 'GET /api/backtest': { status: 500, body: { error: 'boom' } } })
    renderWithClient(<BacktestPage />)
    expect(await screen.findByRole('alert')).toHaveTextContent('服务暂时不可用，请稍后重试')
  })

  it('names the stocks the run could not use in full, and warns that it is old', async () => {
    const data = fixture<Data>('GET_backtest')
    const run = { ...data.run!, stale: true, errors: ['ERR1'], market_missing: ['MISS1', 'MISS2'], behind: ['OLD1'] }
    mockApi({ 'GET /api/backtest': { status: 200, body: { ...data, run } } })
    renderWithClient(<BacktestPage />)
    const info = await screen.findByRole('region', { name: '运行信息' })
    for (const text of ['重放出错 1 只：ERR1', '纳指 100 里没有日线 2 只：MISS1、MISS2', '日线不是最新 1 只：OLD1', '回测已超过 90 天，建议重跑']) {
      expect(info).toHaveTextContent(text)
    }
  })

  it.each([
    ['信号类型 × 市场环境', 1],
    ['信号类型 × 行业', 1],
    ['按年份', -1],
  ])('says the sample is too small in the first row of %s', async (name, column) => {
    const data = fixture<Data>('GET_backtest')
    data.by_kind_regime[0].stats = null
    data.by_kind_industry[0].stats = null
    data.by_year[0].avg_r = null
    mockApi({ 'GET /api/backtest': { status: 200, body: data } })
    renderWithClient(<BacktestPage />)
    const row = within(await screen.findByRole('table', { name })).getAllByRole('row')[1]
    expect(within(row).getAllByRole('cell').at(column)?.textContent).toBe('样本不足')
  })

  it('says there is no result before the first backtest', async () => {
    mockApi({ 'GET /api/backtest': { status: 200, body: fixture('empty/GET_backtest') } })
    renderWithClient(<BacktestPage />)
    expect(await screen.findByText('还没有回测结果')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: '运行信息' })).not.toBeInTheDocument()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
  })
})
