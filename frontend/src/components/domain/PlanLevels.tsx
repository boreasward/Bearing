import { StatusPill } from './StatusPill'

type Level = number | null | undefined

type Props = {
  low: Level
  high: Level
  stop: Level
  target1: Level
  shares?: number | string | null
  /** The word before the entry range. */
  lead?: string
  /** The word before the shares; empty prints just `120 股`. */
  sharesLabel?: string
}

const price = (n: Level) => (n === null || n === undefined || !Number.isFinite(n) ? null : `$${n.toFixed(2)}`)

function Price({ value }: { value: Level }) {
  const text = price(value)
  return text === null ? <span className="text-warn">没算</span> : <span className="tabular-nums">{text}</span>
}

/** `入场 $95.10–$97.30 · 止损 $91.40 · T1 $104.70`, plus ` · 建议 120 股` when shares are known. */
export function PlanLevels({ low, high, stop, target1, shares = null, lead = '入场', sharesLabel = '建议' }: Props) {
  if ([low, high, stop, target1].every((v) => price(v) === null)) {
    return <StatusPill domain="block" value="not_computed" />
  }
  return (
    <span className="inline">
      {lead}{' '}
      {price(low) === null && price(high) === null ? (
        <Price value={null} />
      ) : (
        <>
          <Price value={low} />–<Price value={high} />
        </>
      )}
      {' · 止损 '}
      <Price value={stop} />
      {' · T1 '}
      <Price value={target1} />
      {shares !== null && (
        <>
          {' · '}
          {sharesLabel && `${sharesLabel} `}
          <span className="tabular-nums">{shares}</span> 股
        </>
      )}
    </span>
  )
}
