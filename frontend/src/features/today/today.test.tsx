import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { Brief, TodayData } from '@/api/types'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { TodayPage } from './TodayPage'

afterEach(() => vi.unstubAllGlobals())

const BRIEFS = { 'GET /api/briefs?limit=30': { status: 200, body: fixture('GET_briefs') } }
const brief = (extra: Partial<Brief>): Brief => ({ ...fixture<Brief>('GET_briefs_latest'), ...extra })
const region = (name: string) => screen.getByRole('region', { name })

describe('today', () => {
  it('shows the account and the actions of the snapshot', async () => {
    mockApi(BRIEFS)
    renderWithClient(<TodayPage session={null} />)
    expect(screen.getByRole('heading', { level: 1, name: '今日' })).toBeInTheDocument()
    const account = await screen.findByRole('region', { name: '账户' })
    for (const text of ['$45140.50', '$100160.50', '$160.50', '$0.00']) {
      await waitFor(() => expect(account).toHaveTextContent(text))
    }
    const actions = await screen.findByRole('region', { name: '今日操作' })
    expect(actions).toHaveTextContent('2 条')
    const rows = within(actions).getAllByRole('listitem')
    expect(rows[0]).toHaveTextContent('CCC')
    expect(rows[0]).toHaveTextContent('未确认止损单')
    expect(rows[0]).toHaveTextContent('止损 38.98 · 持仓 1000 股')
    expect(rows[1]).toHaveTextContent('止损 36.00 · 持仓 301 股')
    // the brief of the fixture has no sections and no market block
    expect(region('行情')).toHaveTextContent('这一天没有市场数据')
  })

  it('lays the brief sections out in the page order, whatever order they come in', async () => {
    const sections = [
      { key: 'stats', title: '信号计分', markdown: '样本 **3** 个' },
      { key: 'actions', title: '操作', markdown: '- 卖出 AAA' },
      { key: 'summary', title: '一句话', markdown: '今天没有新信号' },
      { key: 'extra', title: '另一节', markdown: '| 股票 | 结论 |\n| --- | --- |\n| MU | 延续 |' },
    ]
    mockApi({
      ...BRIEFS,
      'GET /api/briefs/latest': { status: 200, body: brief({ status: 'draft', lead: '开头一句', footer: '页脚', sections, market: { ...fixture('GET_market') as object } as Brief['market'] }) },
    })
    renderWithClient(<TodayPage session={null} />)
    await screen.findByRole('region', { name: '一句话' })
    const titles = screen.getAllByRole('region').map((r) => r.getAttribute('aria-label'))
    expect(titles.filter((t) => ['一句话', '信号计分', '另一节', '操作'].includes(t!))).toEqual(['一句话', '信号计分', '另一节'])
    expect(screen.getByText('二次确认未完成')).toBeInTheDocument()
    expect(screen.getByText('开头一句')).toBeInTheDocument()
    expect(screen.getByText('页脚')).toBeInTheDocument()
    expect(within(region('另一节')).getByRole('cell', { name: '延续' })).toBeInTheDocument()
    const market = region('行情')
    for (const text of ['口径 regime-v3', '交易日 2026-11-04', '中性', '50.0%', 'XLK', '混合', '打开完整行情']) {
      expect(market.textContent?.replace(/50\.00%/g, '50.0%')).toContain(text)
    }
  })

  it('without a brief it says so and shows the current market', async () => {
    mockApi({ ...BRIEFS, 'GET /api/briefs/latest': { status: 404, body: { error: 'no_brief' } } })
    renderWithClient(<TodayPage session={null} />)
    expect(await within(await screen.findByRole('region', { name: '简报' })).findByText('今天还没有简报')).toBeInTheDocument()
    await waitFor(() => expect(region('行情')).toHaveTextContent('XLK'))
    expect(region('今日操作')).toHaveTextContent('CCC')
  })

  it('for an older day shows that day’s actions text and marks the account as current', async () => {
    mockApi({
      ...BRIEFS,
      'GET /api/briefs/2026-11-03': {
        status: 200,
        body: brief({ session: '2026-11-03', sections: [{ key: 'actions', title: '操作', markdown: '- 卖出 AAA' }] }),
      },
    })
    renderWithClient(<TodayPage session="2026-11-03" />)
    await waitFor(() => expect(region('今日操作')).toHaveTextContent('卖出 AAA'))
    expect(region('账户')).toHaveTextContent('最新')
    expect(screen.queryByText('未确认止损单')).not.toBeInTheDocument()
    await userEvent.click(screen.getByRole('combobox', { name: '选择简报' }))
    expect(screen.getByRole('option', { name: '2026-11-03（草稿）' })).toBeInTheDocument()
  })

  it('F2 手动选过简报后，地址里的 session 一变就显示那一天', async () => {
    const day = (session: string) => ({ status: 200, body: brief({ session, lead: `这是 ${session} 的简报`, sections: [] }) })
    mockApi({ ...BRIEFS, 'GET /api/briefs/2026-11-02': day('2026-11-02'), 'GET /api/briefs/2026-11-03': day('2026-11-03'), 'GET /api/briefs/2026-11-04': day('2026-11-04') })
    const { rerender } = renderWithClient(<TodayPage session="2026-11-02" />)
    await screen.findByText('这是 2026-11-02 的简报')
    await userEvent.click(screen.getByRole('combobox', { name: '选择简报' }))
    await userEvent.click(screen.getByRole('option', { name: '2026-11-04' }))
    await screen.findByText('这是 2026-11-04 的简报')
    rerender(<TodayPage session="2026-11-03" />)
    expect(await screen.findByText('这是 2026-11-03 的简报')).toBeInTheDocument()
    expect(screen.queryByText('这是 2026-11-04 的简报')).not.toBeInTheDocument()
  })

  it('F4 简报下拉框显示当前期次', async () => {
    mockApi({ ...BRIEFS, 'GET /api/briefs/latest': { status: 200, body: brief({ session: '2026-11-04', status: 'final' }) } })
    renderWithClient(<TodayPage session={null} />)
    await waitFor(() => expect(screen.getByRole('combobox', { name: '选择简报' })).toHaveTextContent('2026-11-04'))
  })

  it('F4 请求的那一期没有简报时，下拉框仍写着它', async () => {
    mockApi({ ...BRIEFS, 'GET /api/briefs/2026-11-01': { status: 404, body: { error: 'no_brief' } } })
    renderWithClient(<TodayPage session="2026-11-01" />)
    await screen.findByRole('region', { name: '简报' })
    expect(screen.getByRole('combobox', { name: '选择简报' })).toHaveTextContent('2026-11-01')
  })

  it('says when there is nothing to do, and shows the account warning', async () => {
    const today = fixture<TodayData>('GET_today')
    mockApi({
      ...BRIEFS,
      'GET /api/today': { status: 200, body: { ...today, actions: [], account: { ...today.account, cash: null, cash_negative: true, notes: ['现金为负'] } } },
    })
    renderWithClient(<TodayPage session={null} />)
    expect(await screen.findByText('今天没有需要操作的事项')).toBeInTheDocument()
    expect(within(region('账户')).getByRole('alert')).toHaveTextContent('现金为负')
    expect(region('账户')).toHaveTextContent('没算')
  })

  it('shows the reason when the actions cannot be read', async () => {
    mockApi({ ...BRIEFS, 'GET /api/today': { status: 502, body: { error: 'upstream_unavailable' } } })
    renderWithClient(<TodayPage session={null} />)
    await waitFor(() => expect(screen.getAllByText('服务暂时不可用，请稍后重试').length).toBeGreaterThan(0))
    expect(screen.getAllByRole('button', { name: '重试' }).length).toBeGreaterThan(0)
  })

  it('says an older day had nothing to do when its brief has no actions', async () => {
    mockApi({ ...BRIEFS, 'GET /api/briefs/2026-11-03': { status: 200, body: brief({ session: '2026-11-03', sections: [] }) } })
    renderWithClient(<TodayPage session="2026-11-03" />)
    await waitFor(() => expect(region('今日操作')).toHaveTextContent('当天没有需要操作的事项'))
  })

  it.each<[string, Partial<Brief>, string]>([
    ['a failed brief by its stored error', { status: 'error', lead: null, error: 'model_error: 模型没有返回' }, '模型没有返回'],
    ['a failed brief by its lead', { status: 'error', lead: '今天的简报没写成', error: 'model_error: 模型没有返回' }, '今天的简报没写成'],
    ['the error beside a finished brief', { status: 'final', error: 'no_run' }, '还没有运行记录'],
  ])('shows %s', async (_name, patch, message) => {
    mockApi({ ...BRIEFS, 'GET /api/briefs/latest': { status: 200, body: brief(patch) } })
    renderWithClient(<TodayPage session={null} />)
    expect((await screen.findByRole('alert')).textContent).toBe(message)
  })

  it('warns about negative cash even when no note says why', async () => {
    const today = fixture<TodayData>('GET_today')
    mockApi({ ...BRIEFS, 'GET /api/today': { status: 200, body: { ...today, account: { ...today.account, cash_negative: true, notes: [] } } } })
    renderWithClient(<TodayPage session={null} />)
    await waitFor(() => expect(within(region('账户')).getByRole('alert').textContent).toBe('现金为负'))
  })
})
