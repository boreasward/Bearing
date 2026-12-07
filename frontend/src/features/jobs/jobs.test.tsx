import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { RunsData } from '@/api/types'
import { fixture, mockApi } from '@/test/fixtures'
import { renderWithClient } from '@/test/render'
import { JobsPage } from './JobsPage'

afterEach(() => vi.unstubAllGlobals())

describe('jobs', () => {
  it('shows the schedule and the run records', async () => {
    const data = fixture<RunsData>('GET_runs')
    data.schedule.next_at = '2026-11-06T11:30:00+08:00'
    data.runs[0] = { ...data.runs[0], started_at: '2026-11-04T03:30:00Z', finished_at: '2026-11-04T03:31:30Z' }
    data.runs[1] = { ...data.runs[1], trigger: 'manual_batch', status: 'error', error: '行情没取到', brief: null, finished_at: null }
    mockApi({ 'GET /api/runs': { status: 200, body: data } })
    renderWithClient(<JobsPage />)
    expect(screen.getByRole('heading', { level: 1, name: '定时任务' })).toBeInTheDocument()
    const schedule = await screen.findByRole('table', { name: '计划表' })
    for (const text of ['周二、周三、周四、周五、周六', '11:30', 'Asia/Shanghai']) expect(schedule).toHaveTextContent(text)
    expect(screen.getByText('下次运行：2026-11-06 11:30:00 北京')).toBeInTheDocument()
    const rows = within(screen.getByRole('table', { name: '运行记录' })).getAllByRole('row')
    for (const text of ['2026-11-04', '定时', '成功', '90.00 秒', '无', '周报：未推送']) expect(rows[1]).toHaveTextContent(text)
    for (const text of ['手动', '失败', '没算', '待运行', '简报：未推送', '行情没取到']) expect(rows[2]).toHaveTextContent(text)
    expect(within(rows[1]).getByRole('link', { name: '打开当天简报' })).toHaveAttribute('href', '#today?session=2026-11-04')
    await userEvent.click(within(rows[1]).getByRole('button', { name: '展开详情' }))
    expect(screen.getByText('模型：model-a1 · 运行方式：fake')).toBeInTheDocument()
    expect(screen.getByText(/"total": 9/)).toBeInTheDocument()
  })

  it('says there is no record yet, and shows a failure', async () => {
    const data = fixture<RunsData>('GET_runs')
    mockApi({ 'GET /api/runs': { status: 200, body: { ...data, runs: [] } } })
    const first = renderWithClient(<JobsPage />)
    expect(await screen.findByText('还没有运行记录')).toBeInTheDocument()
    first.unmount()
    mockApi({ 'GET /api/runs': { status: 502, body: { error: 'upstream_unavailable' } } })
    renderWithClient(<JobsPage />)
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('服务暂时不可用，请稍后重试'))
  })

  it('marks a brief that was left unfinished', async () => {
    const data = fixture<RunsData>('GET_runs')
    data.runs[0].brief = { ...data.runs[0].brief!, status: 'draft', unfinished: true }
    mockApi({ 'GET /api/runs': { status: 200, body: data } })
    renderWithClient(<JobsPage />)
    const row = within(await screen.findByRole('table', { name: '运行记录' })).getAllByRole('row')[1]
    expect(row).toHaveTextContent('降级')
    expect(row).toHaveTextContent('未做完')
  })
})
