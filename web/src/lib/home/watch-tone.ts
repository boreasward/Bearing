import type { Tone } from '$lib/ui/domain/status'
import type { CheckupStatus, WatchNearestLevel, WatchTodayKind } from './types'

// The watchlist page takes its words (trend, signal, level kinds, signal outcomes) from the API's *_text fields;
// this file only picks a tone for them and formats ratios. The two status words below are the page's own: the
// API's `status` is a key (no_bar / insufficient) with no text beside it.
export const STATUS_TEXT: Record<Exclude<CheckupStatus, 'ok'>, string> = { no_bar: '缺日线', insufficient: '数据不足' }

export function trendTone(trend: string): Tone {
  if (trend === 'up') return 'success'
  if (trend === 'down') return 'danger'
  if (trend === 'flat') return 'neutral'
  return 'warn'
}

export function todayTone(kind: WatchTodayKind): Tone {
  if (kind === 'signal') return 'info'
  if (kind === 'instruction' || kind === 'warning') return 'warn'
  return 'neutral'
}

/** planned is the good end; vetoed and active_plan are decisions; the rest still wait for someone. */
export function outcomeTone(outcome: string | null): Tone {
  if (outcome === 'planned') return 'success'
  if (outcome === 'vetoed' || outcome === 'active_plan') return 'neutral'
  return 'warn'
}

/** A ratio string (`0.0313`) as a percentage with one decimal (`3.1%`); `signed` adds the plus sign. */
export function pctText(ratio: string | number | null | undefined, signed = false): string {
  if (ratio === null || ratio === undefined || ratio === '') return '没算'
  const value = Number(ratio) * 100
  if (!Number.isFinite(value)) return '没算'
  const fixed = Math.abs(value).toFixed(1)
  const sign = Number(fixed) === 0 ? '' : value < 0 ? '-' : signed ? '+' : ''
  return `${sign}${fixed}%`
}

/** `上方 3.1% 波段高点` / `下方 4.2% 20 日线`; the side is the word, so the percentage is unsigned. */
export function nearestText(side: 'above' | 'below', level: WatchNearestLevel | null): string {
  if (!level || level.pct === null) return ''
  return `${side === 'above' ? '上方' : '下方'} ${pctText(String(Math.abs(Number(level.pct))))} ${level.text}`
}

/** The plan's warnings that read as a sentence: codes such as `no_room` or `earnings_unknown` have their own
 * lines or none, and the 钱不够 sentence is shown from `short` / `short_amount`. */
export function planNotes(plan: { warnings: string[]; short: boolean }): string[] {
  return (plan.warnings ?? []).filter(text => /[㐀-鿿]/.test(text) && !(plan.short && text.startsWith('钱不够')))
}
