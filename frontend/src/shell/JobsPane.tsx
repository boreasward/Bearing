import { useRuns } from '@/api/queries'
import { DataBlock } from '@/components/domain/DataBlock'
import { QueryBlock } from '@/components/domain/QueryBlock'
import { Section } from '@/components/domain/Section'
import { RunStatus } from '@/features/jobs/RunStatus'
import { fmtBeijing } from '@/lib/format'

/** Monday and Friday of the current week in New York. */
function week(now: Date): { start: string; end: string } {
  const parts = new Intl.DateTimeFormat('en-CA', { timeZone: 'America/New_York', year: 'numeric', month: '2-digit', day: '2-digit' }).formatToParts(now)
  const get = (key: string) => parts.find((part) => part.type === key)?.value ?? ''
  const start = new Date(`${get('year')}-${get('month')}-${get('day')}T00:00:00Z`)
  start.setUTCDate(start.getUTCDate() - ((start.getUTCDay() + 6) % 7))
  const end = new Date(start)
  end.setUTCDate(end.getUTCDate() + 4)
  return { start: start.toISOString().slice(0, 10), end: end.toISOString().slice(0, 10) }
}

function Open({ label }: { label: string }) {
  return (
    <a href="#jobs" aria-label={label}>
      ›
    </a>
  )
}

export function JobsPane() {
  const runs = useRuns()
  const rows = runs.data?.runs ?? []
  const recent = rows.slice(0, 4)
  const { start, end } = week(new Date())
  const weekly = rows.find((row) => row.session >= start && row.session <= end && row.brief?.weekly.present)
  return (
    <div className="grid gap-5 text-sm">
      <Section title="每日简报" actions={<Open label="打开定时任务" />}>
        <QueryBlock query={runs} emptyMessage="还没有运行记录">
          <p>下次 {fmtBeijing(runs.data?.schedule.next_at)}</p>
          <DataBlock state={recent.length ? 'ready' : 'empty'} message="还没有运行记录">
            <ul className="grid gap-2">
              {recent.map((row, index) => (
                <li key={`${row.session}:${index}`} className="flex flex-wrap items-center gap-1">
                  {row.session} <RunStatus brief={row.brief} />
                </li>
              ))}
            </ul>
          </DataBlock>
        </QueryBlock>
      </Section>
      <Section title="周报" actions={<Open label="打开周报任务" />}>
        <QueryBlock query={runs} emptyMessage="还没有运行记录">
          <p>{`本周窗口：${start} 至 ${end}`}</p>
          <p>{weekly ? `已生成 · ${weekly.brief?.weekly.pushed_at ? '已推送' : '未推送'}` : '本周还没有周报'}</p>
        </QueryBlock>
      </Section>
    </div>
  )
}
