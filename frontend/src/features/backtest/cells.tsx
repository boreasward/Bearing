// The statistic columns shared by the grouped tables, and the "偏乐观" mark.
import type { BacktestStats } from '@/api/types'
import { TonePill } from '@/components/domain/TonePill'
import { TableCell, TableHead } from '@/components/ui/table'
import { plain, ratioPct } from '@/lib/backtest-text'

export const RETURN_DAYS = ['5', '10', '20']
const HEADS = ['出现', '已结束', '股票数', '月份数', '成交率', '胜率', '平均 R', '盈亏比', '持有中位（天）', ...RETURN_DAYS.map((d) => `回测 ${d} 日涨跌`)]

export const Num = ({ children }: { children: React.ReactNode }) => <TableCell className="text-right tabular-nums">{children}</TableCell>

export function StatHeads() {
  return HEADS.map((head) => (
    <TableHead key={head} className="text-right">
      {head}
    </TableHead>
  ))
}

/** The figures of one group, or one cell across all of them when the sample is too small. */
export function StatCells({ stats }: { stats: BacktestStats | null }) {
  if (!stats) {
    return (
      <TableCell colSpan={HEADS.length} className="text-muted-foreground">
        样本不足
      </TableCell>
    )
  }
  const values = [
    stats.signals,
    stats.filled,
    stats.tickers,
    stats.months,
    ratioPct(stats.fill_rate),
    ratioPct(stats.win_rate),
    plain(stats.avg_r),
    plain(stats.payoff),
    plain(stats.hold_median),
    ...RETURN_DAYS.map((day) => ratioPct(stats.ret?.[day])),
  ]
  return values.map((value, i) => <Num key={i}>{value}</Num>)
}

/** Every row of the oversold signal is optimistic: the pool only holds today's members. */
export function Optimistic({ show }: { show: boolean }) {
  if (!show) return null
  return (
    <>
      {' '}
      <TonePill tone="warn" text="偏乐观" />
    </>
  )
}
