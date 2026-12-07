import { StatusPill } from './StatusPill'

/** `n = 12`; under the threshold it says 样本不足. null = not computed. */
export function SampleSize({ n, min = 5 }: { n: number | null | undefined; min?: number }) {
  if (n === null || n === undefined) return <StatusPill domain="block" value="not_computed" />
  return (
    <span className="inline-flex items-center gap-1.5">
      <span className="tabular-nums">n = {n}</span>
      {n < min && <StatusPill domain="block" value="insufficient" />}
    </span>
  )
}
