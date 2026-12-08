import { DataTable, type Column } from '@/components/domain/DataTable'
import { MetricValue } from '@/components/domain/MetricValue'
import { Button } from '@/components/ui/button'
import { num, record, records, text, type Row } from '@/lib/data'

const COLUMNS: Column<Row>[] = [
  { key: 'ticker', header: '股票', value: (p) => text(p.ticker) },
  { key: 'quantity', header: '股数', align: 'num', value: (p) => text(p.quantity) },
  { key: 'avg_cost', header: '成本', align: 'num', value: (p) => text(p.avg_cost) },
  { key: 'unrealized_pnl', header: '浮动盈亏', align: 'num', cell: (p) => <MetricValue value={num(p.unrealized_pnl)} currency tone="updown" /> },
]

/** The open positions of an account payload (the page's own, or one stored with a chat call). With `onBring`, each row
 * can be taken into the question. */
export function AccountPositions({ data, onBring }: { data: unknown; onBring?: (ticker: string) => void }) {
  const positions = records(record(record(data).ledger).positions)
  const columns: Column<Row>[] = onBring
    ? [
        {
          ...COLUMNS[0],
          cell: (p) => (
            <>
              {text(p.ticker)}{' '}
              <Button size="sm" variant="ghost" onClick={() => onBring(String(p.ticker))}>
                带进对话
              </Button>
            </>
          ),
        },
        ...COLUMNS.slice(1),
      ]
    : COLUMNS
  return (
    <>
      <DataTable ariaLabel="持仓" columns={columns} rows={positions} rowKey={(p) => String(p.ticker)} />
      {positions.length === 0 && <p className="text-sm text-muted-foreground">没有持仓记录</p>}
    </>
  )
}
