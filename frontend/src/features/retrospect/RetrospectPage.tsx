// The review: the week's summary, one row per ended plan, and the rule checks. One request reads all of it.
import { useState } from 'react'
import { loadErrorText } from '@/api/errors'
import { useRetrospect } from '@/api/queries'
import { DataBlock, type BlockState } from '@/components/domain/DataBlock'
import { MetricValue } from '@/components/domain/MetricValue'
import { PageHeader } from '@/components/domain/PageHeader'
import { PlanLevels } from '@/components/domain/PlanLevels'
import { Section } from '@/components/domain/Section'
import { StatusPill } from '@/components/domain/StatusPill'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { BringButton } from '@/features/chat/BringButton'
import { num } from '@/lib/data'
import { RuleSide } from './RulesSection'
import { actualText, hypotheticalText } from './text'
import { WeeklySection, type Week } from './WeeklySection'

const LIMITS = [20, 50, 100] // the contract caps the records at 100

function shiftDay(day: string, days: number): string {
  const date = new Date(`${day}T00:00:00Z`)
  date.setUTCDate(date.getUTCDate() + days)
  return date.toISOString().slice(0, 10)
}

export function RetrospectPage() {
  const [week, setWeek] = useState<string | null>(null) // null = this week
  const [limit, setLimit] = useState(20)
  // the Monday of the current week, kept from the first answer so that the choices stay the same
  const [current, setCurrent] = useState<string | null>(null)
  const retrospect = useRetrospect(week, limit)
  const view = retrospect.data
  if (!current && week === null && view) setCurrent(view.weekly.week_start)

  const weeks: Week[] = current
    ? Array.from({ length: 9 }, (_, i) => {
        const monday = shiftDay(current, -7 * i)
        return { monday, friday: shiftDay(monday, 4) }
      })
    : []
  const next = LIMITS.find((step) => step > limit)
  const state: BlockState = retrospect.isError ? 'error' : !view ? 'loading' : view.empty ? 'empty' : 'ready'

  return (
    <div className="grid gap-4 p-4">
      <PageHeader level={1} title="复盘" />
      <Section title="复盘" level={2}>
        <DataBlock
          state={state}
          message={retrospect.isError ? loadErrorText(retrospect.error) : '还没有已结束的计划'}
          onRetry={() => void retrospect.refetch()}
          skeleton="table"
        >
          {view && (
            <div className="grid gap-4">
              <WeeklySection
                weekly={view.weekly}
                weeks={weeks}
                selected={week ?? (current ? shiftDay(current, 4) : '')}
                onSelect={setWeek}
              />
              <section className="grid gap-2" aria-label="执行复盘">
                <h3 className="text-base font-medium">执行复盘</h3>
                {view.records.length === 0 ? (
                  <p className="text-xs text-muted-foreground">还没有已结束的计划</p>
                ) : (
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>股票</TableHead>
                        <TableHead>起止</TableHead>
                        <TableHead>计划说的</TableHead>
                        <TableHead>实际做的</TableHead>
                        <TableHead className="text-right">R</TableHead>
                        <TableHead>标签</TableHead>
                        <TableHead>假设结果</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {view.records.map((record) => (
                        <TableRow key={record.plan_id}>
                          <TableCell>
                            {record.ticker} <BringButton ticker={record.ticker} planId={record.plan_id} />
                          </TableCell>
                          <TableCell className="text-xs whitespace-nowrap">
                            {`${record.session}${record.ended_session ? `–${record.ended_session}` : ''}`}
                          </TableCell>
                          <TableCell>
                            <PlanLevels
                              low={num(record.planned.entry_low)}
                              high={num(record.planned.entry_high)}
                              stop={num(record.planned.initial_stop)}
                              target1={num(record.planned.target1)}
                              shares={record.planned.shares}
                            />
                          </TableCell>
                          <TableCell className="text-xs whitespace-nowrap">{actualText(record)}</TableCell>
                          <TableCell className="text-right">
                            {record.r_text ? (
                              <span className="text-xs text-muted-foreground">{record.r_text}</span>
                            ) : (
                              <MetricValue raw={record.r_multiple} />
                            )}
                          </TableCell>
                          <TableCell>
                            <span className="flex flex-wrap gap-1">
                              {record.followed ? (
                                <StatusPill domain="retro_tag" value="followed" />
                              ) : (
                                record.tags.map((tag) => <StatusPill key={tag.code} domain="retro_tag" value={tag.code} text={tag.text} />)
                              )}
                            </span>
                          </TableCell>
                          <TableCell className="text-xs">{hypotheticalText(record.hypothetical)}</TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                )}
                {view.records.length >= limit && next !== undefined && (
                  <div>
                    <Button size="sm" onClick={() => setLimit(next)}>
                      显示更多
                    </Button>
                  </div>
                )}
              </section>
              <section className="grid gap-2" aria-label="规则检验">
                <h3 className="text-base font-medium">规则检验</h3>
                <p className="text-xs text-muted-foreground">{view.note}</p>
                <RuleSide title="真实成交" side={view.rules.realized} />
                <RuleSide title="假设结果" side={view.rules.hypothetical} />
              </section>
            </div>
          )}
        </DataBlock>
      </Section>
    </div>
  )
}
