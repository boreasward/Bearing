// F5: a part that fails to render takes only itself down.
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { App } from '@/App'
import { ResultCard } from '@/features/chat/ResultCards'
import { resetLayout } from '@/shell/layout'
import { mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'

const broken = vi.hoisted(() => ({ page: false, market: false }))
vi.mock('@/features/jobs/JobsPage', () => ({
  JobsPage: () => {
    if (broken.page) throw new Error('page')
    return <p>任务页内容</p>
  },
}))
vi.mock('@/features/market/MarketCard', () => ({
  MarketCard: () => null,
  MarketBody: () => {
    if (broken.market) throw new Error('card')
    return <p>市场内容</p>
  },
}))

beforeEach(() => {
  localStorage.clear()
  resetLayout()
  mockApi()
  vi.spyOn(console, 'error').mockImplementation(() => {}) // React reports what a boundary caught
})
afterEach(() => {
  broken.page = broken.market = false
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const meta = (tool: string, ref: string) => ({ tool, ref, session: null, calledAt: null })

describe('error boundaries', () => {
  it('F5 页面抛错时只有内容区显示错误与重试，壳照常，重试后重新渲染', async () => {
    broken.page = true
    window.history.replaceState(null, '', '/#jobs')
    render(<App />)
    const main = screen.getByTestId('shell-main')
    expect(within(main).getByRole('alert')).toHaveTextContent('这部分内容显示出错')
    expect(screen.getByTestId('shell-rail')).toBeInTheDocument()
    broken.page = false
    await userEvent.click(within(main).getByRole('button', { name: '重试' }))
    expect(within(main).getByText('任务页内容')).toBeInTheDocument()
  })

  it('F5 一张结果卡抛错不影响同一轮的其他卡', () => {
    broken.market = true
    renderWithClient(
      <>
        <ResultCard data={{ label: 'neutral' }} meta={meta('get_market', 'call:1')} />
        <ResultCard data={{ ticker: 'MU' }} meta={meta('get_checkup', 'call:2')} />
      </>,
    )
    expect(screen.getByRole('alert')).toHaveTextContent('这部分内容显示出错')
    expect(screen.getByText('MU')).toBeInTheDocument()
  })
})
