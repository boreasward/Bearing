import type { AccountData, Exposure } from '@/api/types'
import { MetricValue } from '@/components/domain/MetricValue'
import { num } from '@/lib/data'

/** The overview figures and the share of equity in open positions. */
export function AccountMetrics({ data }: { data: AccountData & { exposure?: Exposure } }) {
  const { ledger, exposure } = data
  const unrealized = ledger.positions.every((p) => num(p.unrealized_pnl) !== null)
    ? ledger.positions.reduce((sum, p) => sum + num(p.unrealized_pnl)!, 0)
    : null
  const pct = exposure ? num(exposure.pct) : null
  const cap = exposure ? num(exposure.cap) : null
  const capText = cap === null ? '' : `${Number((cap * 100).toFixed(1))}%`
  return (
    <>
      <dl className="grid grid-cols-2 gap-2 text-sm">
        <dt>现金</dt>
        <dd>
          <MetricValue value={num(ledger.cash)} currency />
        </dd>
        <dt>总资产</dt>
        <dd>
          <MetricValue value={num(ledger.equity)} currency />
        </dd>
        <dt>浮动盈亏</dt>
        <dd>
          <MetricValue value={unrealized} currency tone="updown" />
        </dd>
        <dt>已实现盈亏</dt>
        <dd>
          <MetricValue value={num(ledger.realized_pnl)} currency tone="updown" />
        </dd>
        <dt>对账差额</dt>
        <dd>
          <MetricValue value={num(data.reconciliation?.difference)} currency />
        </dd>
      </dl>
      {exposure && (
        <>
          <p className="text-sm">
            {pct === null ? (
              '仓位占比 —（未提供账户资金）'
            ) : (
              <>
                仓位占比 <MetricValue value={pct} percent digits={1} />
                {capText && `（上限 ${capText}）`}，剩余额度 <MetricValue raw={exposure.room} currency />
              </>
            )}
          </p>
          {exposure.incomplete && <p className="text-sm text-warn">有持仓缺日线，占比偏低</p>}
        </>
      )}
    </>
  )
}
