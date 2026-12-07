// The backtest: the run and its fixed notes, then four tables that each state their grouping and cutoff.
import { useBacktest } from '@/api/queries'
import type { BacktestPage as Data, BacktestStats } from '@/api/types'
import { PageCard } from '@/components/domain/PageCard'
import { PageHeader } from '@/components/domain/PageHeader'
import { QueryBlock } from '@/components/domain/QueryBlock'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ByKindTable } from './ByKindTable'
import { Num, Optimistic, StatCells, StatHeads } from './cells'
import { RunInfo } from './RunInfo'

const KIND_TEXT: Record<string, string> = { pullback_end: '回调结束', range_breakout: '整理突破', oversold_base: '超跌企稳' }
const OPTIMISTIC_KIND = 'oversold_base'

type Group = { key: string; kind: string; level_text: string; stats: BacktestStats | null }

function GroupTable({ label, rows }: { label: string; rows: Group[] }) {
  return (
    <Table aria-label={label}>
      <TableHeader>
        <TableRow>
          <TableHead>分组</TableHead>
          <StatHeads />
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => (
          <TableRow key={row.key}>
            <TableCell className="whitespace-nowrap">
              {row.level_text}
              <Optimistic show={row.kind === OPTIMISTIC_KIND} />
            </TableCell>
            <StatCells stats={row.stats} />
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

function Results({ data }: { data: Data }) {
  const through = data.run?.through ?? ''
  const kindText = (kind: string) => data.by_kind.find((row) => row.kind === kind)?.kind_text ?? KIND_TEXT[kind] ?? kind
  return (
    <>
      <PageCard title="按信号类型" tag={`分组层级：信号类型，不分市场环境与行业 · 回测截至 ${through}`}>
        <ByKindTable rows={data.by_kind} />
      </PageCard>
      <PageCard title="信号类型 × 市场环境" tag={`分组层级：信号类型 × 市场环境，不分行业 · 回测截至 ${through}`}>
        <GroupTable label="信号类型 × 市场环境" rows={data.by_kind_regime.map((r) => ({ ...r, key: `${r.kind}|${r.regime}` }))} />
      </PageCard>
      <PageCard title="信号类型 × 行业" tag={`分组层级：信号类型 × 行业，不分市场环境 · 回测截至 ${through}`}>
        <GroupTable label="信号类型 × 行业" rows={data.by_kind_industry.map((r) => ({ ...r, key: `${r.kind}|${r.industry}` }))} />
      </PageCard>
      <PageCard title="按年份" tag={`分组层级：信号类型 × 年份，不分市场环境与行业 · 回测截至 ${through}`}>
        <Table aria-label="按年份">
          <TableHeader>
            <TableRow>
              <TableHead>年份</TableHead>
              <TableHead>信号类型</TableHead>
              <TableHead className="text-right">出现</TableHead>
              <TableHead className="text-right">已结束</TableHead>
              <TableHead className="text-right">平均 R</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {data.by_year.map((row) => (
              <TableRow key={`${row.year}|${row.kind}`}>
                <TableCell className="tabular-nums">{row.year}</TableCell>
                <TableCell>
                  {kindText(row.kind)}
                  <Optimistic show={row.kind === OPTIMISTIC_KIND} />
                </TableCell>
                <Num>{row.signals}</Num>
                <Num>{row.filled}</Num>
                <Num>{row.avg_r === null ? <span className="text-muted-foreground">样本不足</span> : row.avg_r}</Num>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </PageCard>
    </>
  )
}

export function BacktestPage() {
  const page = useBacktest()
  const data = page.data
  return (
    <div className="grid gap-4 p-4">
      <PageHeader level={1} title="回测" />
      <QueryBlock query={page} emptyMessage="还没有回测结果">
        {data && (
          <>
            {data.run && <RunInfo run={data.run} notes={data.notes} />}
            {data.status === 'ok' ? (
              <Results data={data} />
            ) : (
              <p className="text-sm text-muted-foreground">{data.note ?? '还没有回测结果'}</p>
            )}
          </>
        )}
      </QueryBlock>
    </div>
  )
}
