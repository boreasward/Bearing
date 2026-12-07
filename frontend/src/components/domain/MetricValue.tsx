import { moneyText } from '@/lib/format'
import { cn } from '@/lib/utils'
import { StatusPill } from './StatusPill'

type Props = {
  value?: number | null
  /** Server Decimal strings and preformatted statistics: never rounded or parsed for display. */
  raw?: string | null
  unit?: string
  digits?: number
  signed?: boolean
  /** `value` is a fraction: 0.032 is 3.2%. */
  percent?: boolean
  currency?: boolean
  tone?: 'updown' | 'none'
}

/** A number with its unit in tabular digits. null / undefined / NaN is 没算, never blank or a dash. */
export function MetricValue({ value, raw, unit, digits = 2, signed = false, percent = false, currency = false, tone = 'none' }: Props) {
  const hasRaw = raw !== null && raw !== undefined && raw !== ''
  if (!hasRaw && (value === null || value === undefined || !Number.isFinite(value))) {
    return <StatusPill domain="block" value="not_computed" />
  }
  const shown = percent ? (value as number) * 100 : (value as number)
  let body: string
  if (currency) body = moneyText(hasRaw ? raw : shown)
  else if (hasRaw) body = raw
  else {
    const fixed = shown.toFixed(digits)
    if (Number(fixed) === 0) body = fixed.replace('-', '') // never "-0.00"
    else body = `${signed && shown > 0 ? '+' : ''}${fixed}`
  }
  const suffix = currency ? '' : !hasRaw && percent ? '%' : unit ? ` ${unit}` : ''
  const sign = hasRaw ? Math.sign(Number(raw)) : Math.sign(Number(shown.toFixed(digits)))
  return (
    <span className={cn('break-all tabular-nums', tone === 'updown' && sign > 0 && 'text-up', tone === 'updown' && sign < 0 && 'text-down')}>
      {body + suffix}
    </span>
  )
}
