// The daily brief schedule and the run records.
import { useRuns } from '@/api/queries'
import type { RunsData } from '@/api/types'
import { DataBlock } from '@/components/domain/DataBlock'
import { DataTable, type Column } from '@/components/domain/DataTable'
import { MetricValue } from '@/components/domain/MetricValue'
import { PageHeader } from '@/components/domain/PageHeader'
import { QueryBlock } from '@/components/domain/QueryBlock'
import { Section } from '@/components/domain/Section'
import { StatusPill } from '@/components/domain/StatusPill'
import { fmtBeijing } from '@/lib/format'
import { hrefOf } from '@/lib/router'
import { RunStatus } from './RunStatus'

type Run = RunsData['runs'][number] & { displayKey: string }
type Schedule = RunsData['schedule']

const WEEKDAYS = ['', '周一', '周二', '周三', '周四', '周五', '周六', '周日']
const two = (n: number) => String(n).padStart(2, '0')

function duration(row: Run): number | null {
  if (!row.finished_at) return null
  const seconds = (new Date(row.finished_at).getTime() - new Date(row.started_at).getTime()) / 1000
  return Number.isFinite(seconds) ? seconds : null
}

const pushed = (at: string | null | undefined) => (at ? fmtBeijing(at) : '未推送')

const SCHEDULE_COLUMNS: Column<Schedule>[] = [
  { key: 'weekdays', header: '周几', value: (row) => row.weekdays.map((day) => WEEKDAYS[day]).join('、') },
  { key: 'time', header: '时间', value: (row) => `${two(row.hour)}:${two(row.minute)}` },
  { key: 'tz', header: '时区' },
]

const RUN_COLUMNS: Column<Run>[] = [
  { key: 'session', header: '交易日' },
  { key: 'trigger', header: '触发', value: (row) => (row.trigger === 'manual_batch' ? '手动' : '定时') },
  {
    key: 'status',
    header: '事实状态与耗时',
    cell: (row) => (
      <span className="flex flex-wrap items-center gap-1">
        <StatusPill domain="run" value={row.status === 'ok' ? 'success' : row.status} />
        <MetricValue value={duration(row)} unit="秒" />
      </span>
    ),
  },
  { key: 'brief', header: '简报状态', cell: (row) => <RunStatus brief={row.brief} /> },
  { key: 'push', header: '推送', cell: (row) => `简报：${pushed(row.brief?.pushed_final_at)} · 周报：${pushed(row.brief?.weekly.pushed_at)}` },
  { key: 'error', header: '错误原因', value: (row) => row.error ?? row.brief?.error ?? '无' },
  {
    key: 'open',
    header: '简报',
    cell: (row) => (
      <a className="underline" href={`${hrefOf({ kind: 'view', view: 'today', id: null })}?session=${encodeURIComponent(row.session)}`}>
        打开当天简报
      </a>
    ),
  },
]

const details = (row: Run) => (
  <div className="grid gap-2 text-xs">
    <p>{`模型：${row.brief?.model ?? '未记录'} · 运行方式：${row.brief?.runtime ?? '未记录'}`}</p>
    <p>
      简报耗时 <MetricValue value={row.brief?.elapsed_seconds} unit="秒" />
    </p>
    <pre className="overflow-x-auto font-mono whitespace-pre-wrap">{JSON.stringify(row.brief?.usage ?? {}, null, 2)}</pre>
  </div>
)

export function JobsPage() {
  const runs = useRuns()
  const data = runs.data
  const rows: Run[] = (data?.runs ?? []).map((row, index) => ({ ...row, displayKey: `${row.session}:${row.started_at}:${index}` }))
  return (
    <div className="grid gap-5 p-4">
      <PageHeader title="定时任务" level={1} meta="每日简报计划与运行记录" />
      <QueryBlock query={runs} emptyMessage="还没有运行记录">
        {data && (
          <>
            <Section title="计划表">
              <DataTable ariaLabel="计划表" columns={SCHEDULE_COLUMNS} rows={[data.schedule]} rowKey={() => 'daily'} />
              <p className="text-sm">下次运行：{fmtBeijing(data.schedule.next_at)}</p>
            </Section>
            <Section title="运行记录">
              <DataBlock state={rows.length ? 'ready' : 'empty'} message="还没有运行记录">
                <DataTable
                  ariaLabel="运行记录"
                  columns={RUN_COLUMNS}
                  rows={rows}
                  rowKey={(row) => row.displayKey}
                  expandable={details}
                  pageSize={20}
                />
              </DataBlock>
            </Section>
          </>
        )}
      </QueryBlock>
    </div>
  )
}
