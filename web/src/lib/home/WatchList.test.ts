import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/svelte'
import WatchList from './WatchList.svelte'
import { ITEMS } from './watch-fixtures'

afterEach(cleanup)

describe('WatchList', () => {
  it('renders one row per stock with trend, today and nearest level', () => {
    render(WatchList, { items: ITEMS, cap: 30 })
    const rows = screen.getAllByRole('row').slice(1) // the first row is the header
    expect(rows).toHaveLength(5)
    const [signal, holding, warning, quiet, short] = rows
    expect(signal).toHaveTextContent('AAAA')
    expect(signal).toHaveTextContent('上升')
    expect(signal).toHaveTextContent('回调结束')
    expect(signal).toHaveTextContent('上方 3.1% 波段高点')
    expect(signal).toHaveTextContent('下方 4.2% 波段低点')
    expect(holding).toHaveTextContent('持仓')
    expect(holding).toHaveTextContent('下次开盘卖出 4 股（第 1 目标位）')
    expect(warning).toHaveTextContent('形态走弱')
    expect(quiet).toHaveTextContent('无信号')
    expect(quiet).toHaveTextContent('上方 1.8% 缺口上沿')
    expect(short).toHaveTextContent('数据不足')
    expect(within(signal).getByRole('link', { name: 'AAAA' })).toHaveAttribute('href', '#watch/AAAA')
  })

  it('shows count against the cap', () => {
    render(WatchList, { items: ITEMS, cap: 30 })
    expect(screen.getByRole('heading', { name: /5 \/ 30/ })).toBeInTheDocument()
  })

  it('marks the selected stock', () => {
    render(WatchList, { items: ITEMS, cap: 30, selected: 'BBBB' })
    expect(screen.getByRole('link', { name: 'BBBB' }).closest('tr')).toHaveAttribute('aria-current', 'true')
    expect(screen.getByRole('link', { name: 'AAAA' }).closest('tr')).not.toHaveAttribute('aria-current')
  })

  it('says so when the list is empty', () => {
    render(WatchList, { items: [], cap: 30 })
    expect(screen.getByRole('heading', { name: /0 \/ 30/ })).toBeInTheDocument()
    expect(screen.getByText(/关注名单是空的/)).toBeInTheDocument()
  })
})
