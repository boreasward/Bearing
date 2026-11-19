import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, render, screen } from '@testing-library/svelte'
import SignalStats from './SignalStats.svelte'
import { STATS } from './watch-fixtures'

afterEach(cleanup)

describe('SignalStats', () => {
  it('marks small samples', () => {
    render(SignalStats, { kinds: STATS })
    expect(screen.getByText('回调结束')).toBeInTheDocument()
    expect(screen.getByText('样本不足')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: '回调结束' })).toHaveTextContent('出现 7 次')
  })

  it('does not mark a sample that is big enough, and shows the horizons', () => {
    render(SignalStats, { kinds: [{ ...STATS[0], count: 12, sufficient: true }] })
    expect(screen.queryByText('样本不足')).toBeNull()
    const block = screen.getByRole('region', { name: '回调结束' })
    expect(block).toHaveTextContent('5 个交易日后')
    expect(block).toHaveTextContent('已计分 7 次，上涨 5 次，平均 +1.9%')
    expect(block).toHaveTextContent('20 个交易日后')
    expect(block).toHaveTextContent('还没有计分')
  })

  it('says so when no signal has been scored yet', () => {
    render(SignalStats, { kinds: [] })
    expect(screen.getByText('还没有信号记录')).toBeInTheDocument()
  })
})
