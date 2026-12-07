// The rules checked against real trades and against the hypothetical ones; small groups get no figures.
import type { RuleKey, RuleStatRow } from '@/api/types'
import { MetricValue } from '@/components/domain/MetricValue'
import { StatusPill } from '@/components/domain/StatusPill'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'

const GROUPS: [RuleKey, string][] = [
  ['signal_kinds', '信号类型'],
  ['industry', '行业组'],
]

export function RuleSide({ title, side }: { title: string; side: Record<RuleKey, RuleStatRow[]> }) {
  const filled = GROUPS.filter(([key]) => side[key].length > 0)
  return (
    <div className="grid gap-2">
      <h4 className="text-sm font-medium">{title}</h4>
      {filled.length === 0 && <p className="text-xs text-muted-foreground">暂无</p>}
      {filled.map(([key, label]) => (
        <div key={key} className="grid gap-1">
          <p className="text-xs text-muted-foreground">{label}</p>
          <Table aria-label={`${title} · ${label}`}>
            <TableHeader>
              <TableRow>
                <TableHead>组</TableHead>
                <TableHead className="text-right">样本</TableHead>
                <TableHead className="text-right">胜率</TableHead>
                <TableHead className="text-right">平均 R</TableHead>
                <TableHead className="text-right">R 合计</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {side[key].map((row) => (
                <TableRow key={row.group}>
                  <TableCell>{row.group}</TableCell>
                  <TableCell className="text-right tabular-nums">{row.sample}</TableCell>
                  <TableCell className="text-right">
                    {row.insufficient ? (
                      <StatusPill domain="block" value="insufficient" />
                    ) : (
                      <MetricValue value={Number(row.win_rate)} percent digits={1} />
                    )}
                  </TableCell>
                  <TableCell className="text-right">{!row.insufficient && <MetricValue value={Number(row.avg_r)} />}</TableCell>
                  <TableCell className="text-right">{!row.insufficient && <MetricValue value={Number(row.total_r)} />}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      ))}
    </div>
  )
}
