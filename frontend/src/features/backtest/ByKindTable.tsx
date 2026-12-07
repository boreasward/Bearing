// One row per signal kind, with the live score and the control group beside the backtest.
import type { BacktestKindRow, BacktestLive } from '@/api/types'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { DASH, edgeText, plain, ratioPct } from '@/lib/backtest-text'
import { Num, Optimistic, RETURN_DAYS, StatCells, StatHeads } from './cells'

// a live horizon gives its average only with enough scored signals
const liveCell = (live: BacktestLive, day: string) =>
  live.sufficient?.[day] ? `${ratioPct(live.ret?.[day])}（${live.n?.[day] ?? 0} 次）` : null

export function ByKindTable({ rows }: { rows: BacktestKindRow[] }) {
  return (
    <Table aria-label="按信号类型">
      <TableHeader>
        <TableRow>
          <TableHead>信号类型</TableHead>
          <StatHeads />
          <TableHead className="text-right">实盘出现</TableHead>
          {RETURN_DAYS.map((day) => (
            <TableHead key={day} className="text-right">{`实盘 ${day} 日涨跌`}</TableHead>
          ))}
          <TableHead>对照层级</TableHead>
          <TableHead className="text-right">对照已结束</TableHead>
          <TableHead className="text-right">对照平均 R</TableHead>
          <TableHead>相对对照</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => (
          <TableRow key={row.kind}>
            <TableCell className="whitespace-nowrap">
              {row.kind_text}
              <Optimistic show={row.optimistic} />
            </TableCell>
            <StatCells stats={row.stats} />
            <Num>{row.live.count}</Num>
            {RETURN_DAYS.map((day) => {
              const cell = liveCell(row.live, day)
              return cell ? (
                <Num key={day}>{cell}</Num>
              ) : (
                <TableCell key={day} className="text-right text-muted-foreground">
                  样本不足
                </TableCell>
              )
            })}
            <TableCell className="text-xs whitespace-nowrap">{row.control?.level_text ?? DASH}</TableCell>
            <Num>{row.control ? row.control.filled : DASH}</Num>
            <Num>{plain(row.control?.avg_r)}</Num>
            <TableCell className="text-xs whitespace-nowrap">
              {edgeText('', row.control?.edge_r, ' R', (value) => Number(value).toFixed(2)) ?? DASH}
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}
