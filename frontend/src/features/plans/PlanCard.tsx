// One plan: status, levels, targets, and by status the entry notes, the position or the closing result.
import { ChevronRight } from 'lucide-react'
import { useEffect, useState } from 'react'
import type { PlanCardData } from '@/api/types'
import { MetricValue } from '@/components/domain/MetricValue'
import { PlanLevels } from '@/components/domain/PlanLevels'
import { StatusPill } from '@/components/domain/StatusPill'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { BringButton } from '@/features/chat/BringButton'
import { CancelPlan, RaiseStop } from '@/features/writes/PlanActions'
import { TradeButton } from '@/features/writes/WriteButtons'
import { num } from '@/lib/data'
import { moneyText } from '@/lib/format'
import { cn } from '@/lib/utils'
import { planNotes } from '@/lib/watch-tone'
import { PlanTimeline } from './PlanDetail'
import { PlanReference } from './PlanReference'
import { PlanTargets } from './PlanTargets'

const KIND_TEXT: Record<string, string> = { planned: '计划', adopted: '补录' }
const EXIT_TEXT: Record<string, string> = {
  trailing_stop: '移动止损',
  initial_stop: '初始止损',
  max_hold: '持有到期',
  thesis_broken: '论点失效',
  trend_broken: '趋势破坏',
  manual: '手动',
}
const ENDED = new Set(['closed', 'expired', 'invalidated', 'replaced', 'cancelled'])
const STAGE_NAMES = ['', '第一目标位', '第二目标位', '第三目标位']

/** Which target has been reached and what comes next. */
function stageText(card: PlanCardData): string {
  const targets = [card.levels.target1, card.levels.target2, card.levels.target3]
  const all = targets.filter(Boolean).length === 3
  const reached = `已到${all ? STAGE_NAMES[card.stage] : '目标位'}`
  for (let index = card.stage + 1; index <= 3; index += 1) {
    const price = targets[index - 1]
    if (price) return `${reached}，下一个：第${STAGE_NAMES[index].slice(1)} ${moneyText(price)}`
  }
  if (all && card.stage === 3) return `${reached}，三个目标位都已到，余下等趋势破坏`
  return `${reached}，余下等趋势破坏`
}

export function PlanCard({ card, expanded = false }: { card: PlanCardData; expanded?: boolean }) {
  const [timelineOpen, setTimelineOpen] = useState(expanded)
  useEffect(() => setTimelineOpen(expanded), [expanded])
  const ended = ENDED.has(card.status)
  const noRoom = card.status === 'pending' && !card.shares && (card.warnings ?? []).includes('no_room')
  const hasTargets = Boolean(card.levels.target1 || card.levels.target2 || card.levels.target3)
  const position = card.position
  return (
    <Card role="article" aria-label={`${card.ticker} 计划 ${card.plan_id}`} id={`plan-${card.plan_id}`} className={cn(ended && 'opacity-80')}>
      <CardHeader>
        <div className="grid gap-1">
          <CardTitle className="flex flex-wrap items-center gap-2">
            {card.ticker}
            <StatusPill domain="plan" value={card.status} />
            {KIND_TEXT[card.kind] && <span className="text-xs font-normal text-muted-foreground">{KIND_TEXT[card.kind]}</span>}
          </CardTitle>
          <CardDescription>
            {[
              `计划 ${card.plan_id}`,
              card.valid_from ? `建立 ${card.valid_from}` : '',
              card.signal_kind_texts?.length ? `信号：${card.signal_kind_texts.join('、')}` : '',
              card.trailing ? '移动止损' : '',
            ]
              .filter(Boolean)
              .join(' · ')}
          </CardDescription>
        </div>
      </CardHeader>
      <CardContent className="grid gap-2">
        <PlanLevels
          low={num(card.levels.entry_low)}
          high={num(card.levels.entry_high)}
          stop={num(card.levels.stop)}
          target1={num(card.levels.target1)}
          shares={noRoom ? null : num(card.shares)}
        />
        {hasTargets && <PlanTargets levels={card.levels} sources={card.target_sources} stage={card.stage} />}
        {card.stage > 0 && (
          <p className="text-sm">
            {stageText(card)}
            {card.tranche_shares ? <span className="text-xs text-muted-foreground"> · 每档卖出 {card.tranche_shares} 股</span> : null}
          </p>
        )}
        {(card.status === 'pending' || card.status === 'open') && <PlanReference planId={card.plan_id} />}

        {card.status === 'pending' && (
          <>
            {card.valid_until && <p className="text-xs text-muted-foreground">有效至 {card.valid_until}</p>}
            {card.close_above_entry && <p className="text-sm text-warn">最新收盘高于入场区间</p>}
            {card.missing_bar && <p className="text-sm text-warn">缺日线，未复查</p>}
            {noRoom && <p className="text-sm text-warn">仓位已到上限</p>}
            {card.short && <p className="text-sm text-warn">钱不够，差 {moneyText(card.short_amount)}</p>}
            {planNotes(card).map((note, i) => (
              <p key={i} className="text-xs text-muted-foreground">
                {note}
              </p>
            ))}
            {card.thesis && <p className="text-xs text-muted-foreground">{card.thesis}</p>}
          </>
        )}

        {card.status === 'open' && position && (
          <>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
              <span className="flex items-center gap-1">
                浮动盈亏 <MetricValue raw={position.unrealized_pnl} currency tone="updown" />
              </span>
              <span className="flex items-center gap-1">
                持仓 <MetricValue raw={String(position.quantity)} unit="股" />
              </span>
              <span className="flex items-center gap-1">
                成本 <MetricValue raw={position.avg_cost} currency />
              </span>
            </div>
            <p className="text-xs text-muted-foreground">
              {card.held_sessions !== null && `已持有 ${card.held_sessions} 个交易日 · `}
              止损单 <StatusPill domain="stop_order" value={card.stop_order_status} />
            </p>
            {card.next_action && (
              <div className="flex flex-wrap items-center gap-2 text-sm">
                <span className="text-muted-foreground">下一个交易日</span>
                <StatusPill domain="plan_action" value={card.next_action.kind} text={card.next_action.text} />
                {card.next_action.reason && <span className="text-xs text-muted-foreground">{card.next_action.reason}</span>}
              </div>
            )}
          </>
        )}

        {ended && card.outcome && Object.keys(card.outcome).length > 0 && (
          <ul className="grid gap-1 text-sm">
            <li className="flex items-center gap-1">
              已实现盈亏 <MetricValue raw={card.outcome.realized_pnl ?? null} currency tone="updown" />
            </li>
            {card.outcome.r_text ? (
              <li>{card.outcome.r_text}</li>
            ) : (
              card.outcome.r_multiple && <li>相当于计划风险 {card.outcome.r_multiple} 倍</li>
            )}
            {card.outcome.exit_reason && EXIT_TEXT[card.outcome.exit_reason] && <li>离场原因：{EXIT_TEXT[card.outcome.exit_reason]}</li>}
            {(card.outcome.stop_delay_sessions ?? 0) > 0 && <li>止损拖延 {card.outcome.stop_delay_sessions} 个交易日</li>}
          </ul>
        )}
      </CardContent>
      <CardFooter className="grid gap-2">
        <div>
          <BringButton ticker={card.ticker} planId={card.plan_id} />
        </div>
        {(card.status === 'pending' || card.status === 'open') && (
          <div className="flex flex-wrap gap-2">
            <TradeButton ticker={card.ticker} planId={card.plan_id} shares={card.shares} />
            {card.status === 'open' && <RaiseStop planId={card.plan_id} />}
            {card.status === 'pending' && <CancelPlan planId={card.plan_id} />}
          </div>
        )}
        <Collapsible open={timelineOpen} onOpenChange={setTimelineOpen}>
          <CollapsibleTrigger asChild>
            <Button variant="link" size="sm" className="text-xs text-muted-foreground">
              <ChevronRight className={cn(timelineOpen && 'rotate-90')} aria-hidden />
              变化记录
            </Button>
          </CollapsibleTrigger>
          <CollapsibleContent className="pt-1">{timelineOpen && <PlanTimeline planId={card.plan_id} />}</CollapsibleContent>
        </Collapsible>
      </CardFooter>
    </Card>
  )
}
