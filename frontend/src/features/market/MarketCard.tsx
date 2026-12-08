// The market figures, in the forms the pages use: `brief` beside the day's brief, `full` on the market page, `pane` in
// the side panel.
import type { BriefMarket, MarketData, WatchRow } from '@/api/types'
import { DataTable, type Column } from '@/components/domain/DataTable'
import { MetricValue } from '@/components/domain/MetricValue'
import { Section } from '@/components/domain/Section'
import { StatusPill } from '@/components/domain/StatusPill'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import type { ContextChip } from '@/features/chat/context'
import { num } from '@/lib/data'

type ETF = MarketData['etf_table'][number]

// The today aside is 320px wide: percentages stay on one line, 12px text and tight cells.
const COMPACT = [
  '[&_[data-slot=table]]:text-xs',
  '[&_th]:px-1',
  '[&_td]:px-1',
  '[&_th:first-child]:pl-0',
  '[&_td:first-child]:pl-0',
  '[&_th:last-child]:pr-0',
  '[&_td:last-child]:pr-0',
  '[&_td_.tabular-nums]:whitespace-nowrap',
].join(' ')

const percent = (key: 'ret20' | 'rs20' | 'rs60') => (row: ETF) => <MetricValue value={row[key]} percent tone="updown" />

const ETF_COLUMNS: Column<ETF>[] = [
  { key: 'etf', header: 'ETF' },
  { key: 'ret20', header: '20 日', align: 'num', cell: percent('ret20') },
  { key: 'rs20', header: 'RS20', align: 'num', cell: percent('rs20') },
  { key: 'rs60', header: 'RS60', align: 'num', cell: percent('rs60') },
  {
    key: 'state',
    header: '状态',
    cell: (row) => (row.state ? <StatusPill domain="etf_state" value={row.state} /> : <StatusPill domain="block" value="not_computed" />),
  },
]

const WATCH_COLUMNS: Column<WatchRow>[] = [
  { key: 'ticker', header: '股票' },
  { key: 'last_close', header: '最新收盘', align: 'num', cell: (row) => <MetricValue value={num(row.last_close)} currency /> },
  {
    key: 'change_pct',
    header: '当日涨跌',
    align: 'num',
    // change_pct is in percentage points
    cell: (row) => <MetricValue value={num(row.change_pct) === null ? null : num(row.change_pct)! / 100} percent tone="updown" />,
  },
  {
    key: 'links',
    header: '关联',
    cell: (row) => (
      <span className="flex flex-wrap gap-2">
        {row.plan_id !== null && (
          <a className="underline" href={`#plans/${row.plan_id}`}>
            计划 #{row.plan_id}
          </a>
        )}
        <a className="underline" href={`#watch/${encodeURIComponent(row.ticker)}`}>
          体检
        </a>
      </span>
    ),
  },
]

type Bring = (chip: ContextChip) => void

const bringButton = (chip: ContextChip, onBring: Bring) => (
  <Button size="sm" variant="ghost" onClick={() => onBring(chip)}>
    带进对话
  </Button>
)

/** The columns with 「带进对话」: as one more link of a watched stock, and in the side panel (`etfs`) beside the ETF's
 * code too. */
function bringable(onBring: Bring, etfs: boolean): [Column<ETF>[], Column<WatchRow>[]] {
  const [etf, ...restEtf] = ETF_COLUMNS
  const watch = WATCH_COLUMNS.map((column) =>
    column.key === 'links'
      ? {
          ...column,
          cell: (row: WatchRow) => (
            <span className="flex flex-wrap items-center gap-2">
              {column.cell?.(row)}
              {bringButton({ ticker: row.ticker, id: row.plan_id }, onBring)}
            </span>
          ),
        }
      : column,
  )
  const cell = (row: ETF) => (
    <span className="flex flex-wrap items-center gap-1">
      {row.etf}
      {bringButton({ ticker: row.etf, id: null }, onBring)}
    </span>
  )
  return [etfs ? [{ ...etf, cell }, ...restEtf] : ETF_COLUMNS, watch]
}

type Data = BriefMarket & { watch?: WatchRow[] }

type Mode = 'brief' | 'full' | 'pane'

const byStrength = (rows: ETF[]) => [...rows].sort((a, b) => (b.rs20 ?? -Infinity) - (a.rs20 ?? -Infinity))

/** The figures themselves; `tool` is the form inside a chat result. */
export function MarketBody({ data, mode, onBring }: { data: Data; mode: Mode | 'tool'; onBring?: Bring }) {
  const [etfColumns, watchColumns] = onBring ? bringable(onBring, mode === 'pane') : [ETF_COLUMNS, WATCH_COLUMNS]
  const brief = mode === 'brief'
  const breadth = data.breadth ?? ({} as Partial<MarketData['breadth']>)
  const all = data.etf_table ?? []
  const etfs = mode === 'tool' ? all.slice(0, 6) : mode === 'pane' ? byStrength(all) : all
  const count = (n: number | null | undefined) => n ?? '没算'
  return (
    <>
        <p className="text-xs text-muted-foreground">交易日 {data.session ?? '没算'}</p>
        {brief ? (
          <div className="grid grid-cols-2 gap-3 text-sm">
            <div>
              区制 <StatusPill domain="regime" value={data.label} />
            </div>
            <div>
              广度
              <p>
                50 日 <MetricValue value={breadth.pct_50} percent />
              </p>
              <p>
                200 日 <MetricValue value={breadth.pct_200} percent />
              </p>
            </div>
            <div>
              52 周新高 / 新低
              <p>{`${count(breadth.new_highs)} / ${count(breadth.new_lows)}`}</p>
            </div>
            <div>
              SPY 20 日
              <p>
                <MetricValue value={data.spy_ret20} percent tone="updown" />
              </p>
            </div>
          </div>
        ) : mode === 'pane' ? (
          <div className="grid gap-2 text-sm">
            <p>
              区制 <StatusPill domain="regime" value={data.label} />
            </p>
            <p>{`52 周新高 / 新低：${count(breadth.new_highs)} / ${count(breadth.new_lows)}`}</p>
            <p>
              50 日线上方占比 <MetricValue value={breadth.pct_50} percent />
            </p>
          </div>
        ) : (
          <div className="grid grid-cols-2 gap-3 text-sm">
            <div>
              广度
              <p>
                50 日 <MetricValue value={breadth.pct_50} percent />
                {`（${count(breadth.above_50)}/${count(breadth.eligible_50)}）`}
              </p>
              <p>
                200 日 <MetricValue value={breadth.pct_200} percent />
                {`（${count(breadth.above_200)}/${count(breadth.eligible_200)}）`}
              </p>
            </div>
            <div>
              SPY 20 日
              <p>
                <MetricValue value={data.spy_ret20} percent tone="updown" />
              </p>
            </div>
            <div>
              52 周新高 / 新低
              <p>{`${count(breadth.new_highs)} / ${count(breadth.new_lows)}（样本 ${count(breadth.eligible_52w)}）`}</p>
            </div>
            <div>
              领涨
              <p>{all.slice(0, 2).map((row) => row.etf).join('、') || '没算'}</p>
            </div>
          </div>
        )}
        <Section title="板块 ETF" level={4}>
          <div className={brief ? COMPACT : 'contents'} data-density={brief ? 'compact' : undefined}>
            <DataTable ariaLabel="板块 ETF" columns={etfColumns} rows={etfs} rowKey={(row) => row.etf} pageSize={0} />
          </div>
          {etfs.length === 0 && <p className="text-sm text-muted-foreground">没有 ETF 数据</p>}
        </Section>
        {mode === 'full' && (
            <Section title="宏观" level={4}>
              {Object.entries(data.macro ?? {}).map(([name, series]) => (
                <p key={name} className="text-sm">
                  {name} <MetricValue value={series?.value} /> · 观测日 {series?.obs_date ?? '没算'} · 20 期变化 <MetricValue value={series?.change} />
                  （起点 {series?.change_from ?? '没算'}）
                </p>
              ))}
              {Object.keys(data.macro ?? {}).length === 0 && <p className="text-sm text-muted-foreground">没有宏观数据</p>}
            </Section>
        )}
        {(mode === 'full' || mode === 'pane') && (
            <Section title="关注的标的" level={4}>
              <DataTable ariaLabel="关注的标的" columns={watchColumns} rows={data.watch ?? []} rowKey={(row) => row.ticker} pageSize={0} />
              {!data.watch?.length && <p className="text-sm text-muted-foreground">没有关注的标的</p>}
            </Section>
        )}
        {brief && (
          <a href="#market" className="text-sm underline">
            打开完整行情 ›
          </a>
        )}
    </>
  )
}

export function MarketCard({ data, mode, onBring }: { data: Data; mode: Mode; onBring?: Bring }) {
  const brief = mode === 'brief'
  return (
    <Card role="region" aria-label={brief ? '行情' : '市场温度'}>
      <CardHeader>
        <div className="grid gap-0.5">
          <CardTitle className="flex flex-wrap items-center gap-2">
            {brief ? '行情' : '市场温度'}
            {mode === 'full' && data.label && <StatusPill domain="regime" value={data.label} />}
          </CardTitle>
          {data.calc_version && <CardDescription>口径 {data.calc_version}</CardDescription>}
        </div>
      </CardHeader>
      <CardContent className="grid gap-3">
        <MarketBody data={data} mode={mode} onBring={onBring} />
      </CardContent>
    </Card>
  )
}
