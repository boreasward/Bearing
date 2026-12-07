import type { WeeklySummary } from '@/api/types'
import { MetricValue } from '@/components/domain/MetricValue'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { EXIT_TEXT, hypotheticalText, signalsText } from './text'

export type Week = { monday: string; friday: string }
type Props = { weekly: WeeklySummary; weeks: Week[]; selected: string; onSelect: (friday: string) => void }

export function WeeklySection({ weekly, weeks, selected, onSelect }: Props) {
  const tags = Object.entries(weekly.tag_counts)
  const signals = signalsText(weekly.signals)
  return (
    <section className="grid gap-2" aria-label="周汇总">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-base font-medium">周汇总</h3>
        {weeks.length > 0 && (
          <Select value={selected} onValueChange={onSelect}>
            <SelectTrigger aria-label="选择周" size="sm">
              <SelectValue>{selected}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              {weeks.map((week) => (
                <SelectItem key={week.friday} value={week.friday}>
                  {`${week.monday}–${week.friday}`}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>
      <div className="grid gap-1 text-sm">
        <p className="text-xs text-muted-foreground">{`${weekly.week_start}–${weekly.week_end}`}</p>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
          <span>已结束 {weekly.ended} 份</span>
          <span className="text-muted-foreground">{`照做 ${weekly.followed} 份 · 有偏差 ${weekly.deviated} 份`}</span>
          <span className="flex items-center gap-1">
            R 合计 <MetricValue raw={weekly.total_r} />
          </span>
          <span className="flex items-center gap-1">
            本周已实现盈亏 <MetricValue raw={weekly.realized_pnl} currency tone="updown" />
          </span>
          <span className="flex items-center gap-1">
            周初总资产 <MetricValue raw={weekly.equity_start} currency />
          </span>
          <span className="flex items-center gap-1">
            周末总资产 <MetricValue raw={weekly.equity_end} currency />
          </span>
        </div>
        {(tags.length > 0 || weekly.closed.length > 0 || weekly.not_bought.length > 0 || signals) && (
          <ul className="grid gap-1 text-xs text-muted-foreground">
            {tags.length > 0 && <li>本周偏差：{tags.map(([tag, count]) => `${tag} ×${count}`).join('；')}</li>}
            {weekly.closed.map((row) => (
              <li key={row.plan_id}>
                {`${row.ticker}：R ${row.r_multiple ?? ''}（${EXIT_TEXT[row.exit_reason ?? ''] ?? row.exit_reason}）${row.tags.length ? ` · ${row.tags.join('、')}` : ''}`}
              </li>
            ))}
            {weekly.not_bought.map((row) => (
              <li key={row.plan_id}>{`${row.ticker}：${row.end_reason ?? ''}${row.hypothetical ? `；${hypotheticalText(row.hypothetical)}` : ''}`}</li>
            ))}
            {signals && <li>本周信号：{signals}</li>}
          </ul>
        )}
      </div>
    </section>
  )
}
