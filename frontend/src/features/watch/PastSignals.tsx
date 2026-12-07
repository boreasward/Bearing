// The stock's own signals in the backtest: listed only, one stock is too small a sample for a rate.
import { loadErrorText } from '@/api/errors'
import { useBacktestHistory } from '@/api/queries'
import { DataBlock, type BlockState } from '@/components/domain/DataBlock'
import { PageCard } from '@/components/domain/PageCard'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { plain } from '@/lib/backtest-text'

export function PastSignals({ ticker }: { ticker: string }) {
  const history = useBacktestHistory(ticker)
  const past = history.data
  const rows = past?.status === 'ok' ? (past.rows ?? []) : []
  const state: BlockState = history.isError ? 'error' : history.isPending ? 'loading' : past?.status === 'ok' ? 'ready' : 'empty'
  return (
    <PageCard title="这只股票的历史信号" tag={past?.run ? `回测截至 ${past.run.through}` : undefined}>
      {past?.run?.stale && <p className="text-xs text-warn">回测已超过 90 天，建议重跑</p>}
      <DataBlock
        state={state}
        message={history.isError ? loadErrorText(history.error) : (past?.note ?? '没有回测记录')}
        onRetry={() => void history.refetch()}
        skeleton="row"
      >
        {past?.status === 'ok' &&
          (past.total === 0 ? (
            <p className="text-sm text-muted-foreground">回测区间里这只股票没有出现过买入信号</p>
          ) : (
            <>
              <Table aria-label="历史信号">
                <TableHeader>
                  <TableRow>
                    <TableHead>信号日</TableHead>
                    <TableHead>类型</TableHead>
                    <TableHead>结果</TableHead>
                    <TableHead className="text-right">R</TableHead>
                    <TableHead className="text-right">持有天数</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {rows.map((row, i) => (
                    <TableRow key={i}>
                      <TableCell className="whitespace-nowrap tabular-nums">{row.session}</TableCell>
                      <TableCell>{row.kinds_text.join('、')}</TableCell>
                      <TableCell>{`${row.status_text}${row.exit_reason_text ? `（${row.exit_reason_text}）` : ''}`}</TableCell>
                      <TableCell className="text-right tabular-nums">{plain(row.r_net)}</TableCell>
                      <TableCell className="text-right tabular-nums">{plain(row.sessions_held)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <p className="text-xs text-muted-foreground">
                {`共 ${past.total} 次${(past.total ?? 0) > rows.length ? `，上面是最近 ${rows.length} 次` : ''}${past.run ? ` · 回测截至 ${past.run.through}` : ''}`}
              </p>
            </>
          ))}
      </DataBlock>
    </PageCard>
  )
}
