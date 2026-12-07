// The sentences of the review page.
import type { Hypothetical, RetroRecord, WeeklySummary } from '@/api/types'
import { moneyText } from '@/lib/format'

export const EXIT_TEXT: Record<string, string> = {
  trailing_stop: '移动止损',
  initial_stop: '初始止损',
  max_hold: '持有到期',
  thesis_broken: '论点失效',
  trend_broken: '趋势破坏',
  manual: '手动',
}
const NOT_FILLED_TEXT: Record<string, string> = { close_below_stop: '收盘跌破止损', never_in_zone: '价格未进入场区间' }

export function actualText(record: RetroRecord): string {
  const buy = record.actual.first_buy
  const sell = record.actual.last_sell
  if (!buy && !sell) return '未买入'
  const parts: string[] = []
  if (buy) parts.push(`买 ${moneyText(buy.price)} × ${buy.quantity}（${buy.session}）`)
  if (sell) parts.push(`卖 ${moneyText(sell.price)}（${sell.session}）`)
  return parts.join(' → ')
}

export function hypotheticalText(h: Hypothetical | null): string {
  if (!h) return ''
  if (h.status === 'not_filled') return `照做未成交：${NOT_FILLED_TEXT[h.reason ?? ''] ?? '价格未进入场区间'}`
  if (h.status === 'unfinished') return `照做进行中，浮动 R ${h.r_multiple ?? ''}`
  const exitKind = EXIT_TEXT[h.exit_reason ?? ''] ?? '离场'
  return `照做会在 ${h.fill_session} 成交于 ${moneyText(h.fill_price)}，${h.exit_session} 以${exitKind} ${moneyText(h.exit_price)} 离场，R ${h.r_multiple ?? ''}`
}

/** How often each signal appeared this week and how many of them got a plan. */
export function signalsText(signals: WeeklySummary['signals']): string {
  return signals.kinds.map((kind) => `${kind.text} ${kind.count} 次（出计划 ${kind.planned} 次）`).join(' · ')
}
