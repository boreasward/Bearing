// The side panel beside every page: what to do today, the account, the plans, the signals and the market.
import { useMarket, usePlans, useToday } from '@/api/queries'
import { MetricValue } from '@/components/domain/MetricValue'
import { PlanLevels } from '@/components/domain/PlanLevels'
import { QueryBlock } from '@/components/domain/QueryBlock'
import { DataBlock } from '@/components/domain/DataBlock'
import { Section } from '@/components/domain/Section'
import { StatusPill } from '@/components/domain/StatusPill'
import { Button } from '@/components/ui/button'
import type { ContextChip } from '@/features/chat/context'
import { ConfirmStopOrder } from '@/features/writes/PlanActions'
import { TradeButton } from '@/features/writes/WriteButtons'
import { needsTrade, sortActions } from '@/lib/action-order'
import { num } from '@/lib/data'

function Open({ href, label }: { href: string; label: string }) {
  return (
    <a href={href} aria-label={label}>
      ›
    </a>
  )
}

function Bring({ chip, onBring }: { chip: ContextChip; onBring?: (chip: ContextChip) => void }) {
  if (!onBring) return null
  return (
    <Button size="sm" variant="ghost" onClick={() => onBring(chip)}>
      带进对话
    </Button>
  )
}

export function DashboardPane({ onBring }: { onBring?: (chip: ContextChip) => void }) {
  const today = useToday()
  const holdings = usePlans('holdings')
  const pending = usePlans('pending')
  const market = useMarket()
  const actions = sortActions(today.data?.actions ?? [])
  const signals = today.data?.signals ?? []
  const plans = [...(holdings.data?.plans ?? []), ...(pending.data?.plans ?? [])]
  const account = today.data?.account

  return (
    <div className="grid gap-5 text-sm">
      <Section title={`今日操作（${actions.length}）`} actions={<Open href="#today" label="打开今日" />}>
        <QueryBlock query={today} emptyMessage="今日无操作">
          <DataBlock state={actions.length ? 'ready' : 'empty'} message="今日无操作">
            <ul className="grid gap-3">
              {actions.map((action) => (
                <li key={action.plan_id} className="grid gap-1">
                  <span>{`${action.ticker} · ${action.text}`}</span>
                  <div className="flex flex-wrap gap-1">
                    {action.kind === 'stop_order' && action.stop !== null && <ConfirmStopOrder planId={action.plan_id} stop={action.stop} />}
                    {needsTrade(action.kind) && (
                      <TradeButton
                        ticker={action.ticker}
                        planId={action.plan_id}
                        shares={action.kind === 'target_sell' ? (action.sell_quantity ?? action.quantity) : action.quantity}
                        side={action.kind === 'target_sell' ? 'sell' : 'buy'}
                      />
                    )}
                    <Bring chip={{ ticker: action.ticker, id: action.plan_id }} onBring={onBring} />
                  </div>
                </li>
              ))}
            </ul>
          </DataBlock>
        </QueryBlock>
      </Section>

      <Section title="账户" actions={<Open href="#account" label="打开账户" />}>
        <QueryBlock query={today} emptyMessage="还没有账户记录">
          <p className="text-xl">
            <MetricValue value={num(account?.equity)} currency />
          </p>
          <p>
            现金 <MetricValue value={num(account?.cash)} currency />
          </p>
          <p>
            浮动盈亏 <MetricValue value={num(account?.unrealized_pnl)} currency tone="updown" />
          </p>
        </QueryBlock>
      </Section>

      <Section title="持仓与计划" actions={<Open href="#plans" label="打开计划与持仓" />}>
        <QueryBlock query={holdings} emptyMessage="无持仓与计划">
          <QueryBlock query={pending} emptyMessage="无持仓与计划">
            <DataBlock state={plans.length ? 'ready' : 'empty'} message="无持仓与计划">
              <ul className="grid gap-3">
                {plans.map((plan) => (
                  <li key={plan.plan_id} className="grid gap-1">
                    <span>
                      {plan.ticker} <StatusPill domain="plan" value={plan.status} />
                    </span>
                    <PlanLevels
                      low={num(plan.levels.entry_low)}
                      high={num(plan.levels.entry_high)}
                      stop={num(plan.levels.stop)}
                      target1={num(plan.levels.target1)}
                      shares={plan.shares}
                    />
                    {plan.position && (
                      <p>
                        持仓 {plan.position.quantity} 股 · 成本 <MetricValue value={num(plan.position.avg_cost)} currency />
                      </p>
                    )}
                    <div>
                      <Bring chip={{ ticker: plan.ticker, id: plan.plan_id }} onBring={onBring} />
                    </div>
                  </li>
                ))}
              </ul>
            </DataBlock>
          </QueryBlock>
        </QueryBlock>
      </Section>

      <Section title={`今日信号（${signals.length}）`} actions={<Open href="#watch" label="打开关注" />}>
        <QueryBlock query={today} emptyMessage="今天没有买入信号">
          <DataBlock state={signals.length ? 'ready' : 'empty'} message="今天没有买入信号">
            <ul className="grid gap-3">
              {signals.map((signal) => (
                <li key={signal.ticker} className="grid gap-1">
                  <p>
                    <a className="underline" href={`#watch/${encodeURIComponent(signal.ticker)}`}>
                      {signal.ticker}
                    </a>
                    {` · ${signal.kind_texts.join('、')}`}
                  </p>
                  <p className="text-xs text-muted-foreground">{signal.outcome_text ?? '待处理'}</p>
                  <div>
                    <Bring chip={{ ticker: signal.ticker, id: signal.plan_id ?? null }} onBring={onBring} />
                  </div>
                </li>
              ))}
            </ul>
          </DataBlock>
        </QueryBlock>
      </Section>

      <Section title="市场温度" actions={<Open href="#market" label="打开行情" />}>
        <QueryBlock query={market} emptyMessage="还没有运行记录">
          {market.data && (
            <>
              <StatusPill domain="regime" value={market.data.label} />
              <p>
                广度 <MetricValue value={market.data.breadth.pct_50} percent />
              </p>
              <p>
                SPY 20 日 <MetricValue value={market.data.spy_ret20} percent />
              </p>
            </>
          )}
        </QueryBlock>
      </Section>
    </div>
  )
}
