import type { TodayData } from '@/api/types'
import { PageCard } from '@/components/domain/PageCard'
import { StatusPill } from '@/components/domain/StatusPill'
import { BringButton } from '@/features/chat/BringButton'
import { ConfirmStopOrder } from '@/features/writes/PlanActions'
import { TradeButton } from '@/features/writes/WriteButtons'
import { needsTrade, sortActions } from '@/lib/action-order'

export type Action = TodayData['actions'][number]

/** What needs doing, the most urgent first. */
export function TodayActions({ actions }: { actions: Action[] }) {
  const sorted = sortActions(actions)
  if (sorted.length === 0) {
    return (
      <PageCard title="今日操作">
        <p className="text-sm text-muted-foreground">今天没有需要操作的事项</p>
      </PageCard>
    )
  }
  return (
    <PageCard title="今日操作" tag={`${sorted.length} 条`}>
      <ul className="grid gap-2">
        {sorted.map((action) => {
          const quantity = Number(action.quantity)
          const facts = [action.stop ? `止损 ${action.stop}` : '', quantity ? `持仓 ${quantity} 股` : ''].filter(Boolean)
          return (
            <li key={action.plan_id} className="grid gap-1.5 rounded-md border border-border bg-card p-3">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-sm font-medium">{action.ticker}</span>
                <StatusPill domain="plan_action" value={action.kind} text={action.text} />
              </div>
              {facts.length > 0 && <p className="text-xs text-muted-foreground">{facts.join(' · ')}</p>}
              {action.reason && <p className="text-xs text-muted-foreground">{action.reason}</p>}
              <div className="flex flex-wrap gap-2">
                <BringButton ticker={action.ticker} planId={action.plan_id} />
                {action.kind === 'stop_order' && action.stop !== null && <ConfirmStopOrder planId={action.plan_id} stop={action.stop} />}
                {needsTrade(action.kind) && (
                  <TradeButton
                    ticker={action.ticker}
                    planId={action.plan_id}
                    shares={action.kind === 'target_sell' ? (action.sell_quantity ?? action.quantity) : action.quantity}
                    side={action.kind === 'target_sell' ? 'sell' : 'buy'}
                  />
                )}
              </div>
            </li>
          )
        })}
      </ul>
    </PageCard>
  )
}
