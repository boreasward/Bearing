// The account: overview, positions and the recent ledger.
import { useState } from 'react'
import { useAccount, useLedger } from '@/api/queries'
import type { CashFlowRow, EquityRow, LedgerData } from '@/api/types'
import { DataTable, type Column } from '@/components/domain/DataTable'
import { MetricValue } from '@/components/domain/MetricValue'
import { PageCard } from '@/components/domain/PageCard'
import { PageHeader } from '@/components/domain/PageHeader'
import { QueryBlock } from '@/components/domain/QueryBlock'
import { Button } from '@/components/ui/button'
import { bringToChat } from '@/features/chat/actions'
import { BringButton } from '@/features/chat/BringButton'
import { VOID_TEXT, VoidDialog, type VoidTarget } from '@/features/writes/VoidDialog'
import { CashFlowButton, ReconcileButton, TradeButton } from '@/features/writes/WriteButtons'
import { text } from '@/lib/data'
import { fmtBeijing } from '@/lib/format'
import { AccountMetrics } from './AccountMetrics'
import { AccountPositions } from './AccountPositions'

export type Trade = LedgerData['trades'][number]

const FLOW_KINDS: Record<string, string> = { opening: '期初', deposit: '入金', withdrawal: '出金', adjustment: '调整' }
const voided = (row: { voided_by: number | null; void_reason: string | null }) =>
  row.voided_by === null ? '有效' : `已作废：${row.void_reason ?? '未记录原因'}`

const TRADE_COLUMNS: Column<Trade>[] = [
  {
    key: 'ticker',
    header: '股票',
    cell: (row) => (
      <span className="flex items-center gap-1">
        {row.ticker}
        <BringButton ticker={row.ticker} planId={row.plan_id} />
      </span>
    ),
  },
  { key: 'side', header: '方向', value: (row) => (row.side === 'buy' ? '买入' : '卖出') },
  { key: 'quantity', header: '股数', align: 'num' },
  { key: 'price', header: '价格', align: 'num', cell: (row) => <MetricValue raw={row.price} currency /> },
  { key: 'fee', header: '手续费', align: 'num', cell: (row) => <MetricValue raw={row.fee} currency /> },
  { key: 'executed_at', header: '成交时间', value: (row) => fmtBeijing(row.executed_at) },
  { key: 'void_reason', header: '作废原因', value: voided },
]

const FLOW_COLUMNS: Column<CashFlowRow>[] = [
  { key: 'kind', header: '类型', value: (row) => FLOW_KINDS[row.kind] ?? row.kind },
  { key: 'amount', header: '金额', align: 'num', cell: (row) => <MetricValue raw={row.amount} currency /> },
  { key: 'effective_at', header: '生效时间', value: (row) => fmtBeijing(row.effective_at) },
  { key: 'note', header: '备注' },
  { key: 'void_reason', header: '作废原因', value: voided },
]

const EQUITY_COLUMNS: Column<EquityRow>[] = [
  { key: 'as_of', header: '截至日期' },
  { key: 'equity', header: '券商总资产', align: 'num', cell: (row) => <MetricValue raw={row.equity} currency /> },
  { key: 'note', header: '备注' },
]

const Note = ({ children }: { children: string }) => <p className="text-sm text-muted-foreground">{children}</p>

/** The ledger columns with 作废 on every record that still counts. */
function voidable<T extends { id: number; voided_by: number | null }>(
  columns: Column<T>[],
  kind: VoidTarget['kind'],
  onVoid: (target: VoidTarget) => void,
): Column<T>[] {
  const action: Column<T> = {
    key: 'void',
    header: '操作',
    cell: (row) =>
      row.voided_by === null && (
        <Button size="sm" variant="link" aria-label={`作废${VOID_TEXT[kind]} ${row.id}`} onClick={() => onVoid({ kind, id: row.id })}>
          作废
        </Button>
      ),
  }
  return [...columns, action]
}

export function AccountPage() {
  const [limit, setLimit] = useState(20)
  const [voiding, setVoiding] = useState<VoidTarget | null>(null)
  const account = useAccount()
  const ledger = useLedger(limit)
  const data = account.data
  const trades = ledger.data?.trades ?? []
  const flows = ledger.data?.cash_flows ?? []
  const equity = ledger.data?.equity ?? []
  const more = limit < 100 && [trades, flows, equity].some((rows) => rows.length >= limit)
  return (
    <div className="grid gap-5 p-4">
      <PageHeader title="账户" level={1} meta="金额为美元 · 页面时间为北京" />
      <PageCard title="概览">
        <QueryBlock query={account} emptyMessage="还没有账户记录">
          {data && (
            <>
              <AccountMetrics data={data} />
              {data.ledger.cash_negative && <p className="text-sm text-warn">现金为负，请核对账本</p>}
              {data.ledger.notes.map((note, i) => (
                <Note key={i}>{note}</Note>
              ))}
              <p className="text-xs text-muted-foreground">{`仓位快照来源：${text(data.sizing_snapshot?.source)} · ${text(data.sizing_snapshot?.as_of)}`}</p>
            </>
          )}
        </QueryBlock>
      </PageCard>
      <PageCard title="持仓">
        <QueryBlock query={account} emptyMessage="还没有账户记录">
          {data && <AccountPositions data={data} onBring={(ticker) => bringToChat({ ticker, id: null })} />}
        </QueryBlock>
      </PageCard>
      <PageCard title="成交" tag={`${trades.length} 条`} actions={<TradeButton />}>
        <QueryBlock query={ledger} emptyMessage="还没有流水记录">
          <DataTable ariaLabel="成交流水" columns={voidable(TRADE_COLUMNS, 'trade', setVoiding)} rows={trades} rowKey={(row) => row.id} muted={(row) => row.voided_by !== null} pageSize={0} />
          {trades.length === 0 && <Note>没有成交流水</Note>}
        </QueryBlock>
      </PageCard>
      <div className="@container">
        <div className="grid gap-4 @[720px]:grid-cols-2">
          <PageCard title="出入金" tag={`${flows.length} 条`} actions={<CashFlowButton />}>
            <QueryBlock query={ledger} emptyMessage="还没有流水记录">
              <DataTable ariaLabel="出入金流水" columns={voidable(FLOW_COLUMNS, 'cash_flow', setVoiding)} rows={flows} rowKey={(row) => row.id} muted={(row) => row.voided_by !== null} pageSize={0} />
              {flows.length === 0 && <Note>没有出入金流水</Note>}
            </QueryBlock>
          </PageCard>
          <PageCard title="对账" tag={`${equity.length} 条`} actions={<ReconcileButton />}>
            <QueryBlock query={ledger} emptyMessage="还没有流水记录">
              <DataTable ariaLabel="对账流水" columns={EQUITY_COLUMNS} rows={equity} rowKey={(row) => row.id} pageSize={0} />
              {equity.length === 0 && <Note>没有对账流水</Note>}
            </QueryBlock>
          </PageCard>
        </div>
      </div>
      {voiding && <VoidDialog target={voiding} onClose={() => setVoiding(null)} />}
      {more && (
        <div>
          <Button size="sm" onClick={() => setLimit(limit + 20)}>
            显示更多
          </Button>
        </div>
      )}
    </div>
  )
}
