import type { PlanLevels } from '@/api/types'
import { moneyText } from '@/lib/format'

const NAMES = ['第一目标位', '第二目标位', '第三目标位']

/** The target prices with where each came from; reached ones are marked. */
export function PlanTargets({ levels, sources = null, stage = 0 }: { levels: PlanLevels; sources?: string[] | null; stage?: number }) {
  const rows = [levels.target1, levels.target2, levels.target3]
    .map((price, index) => ({ name: NAMES[index], price, source: sources?.[index] ?? null, reached: stage > index }))
    .filter((row) => row.price !== null && row.price !== undefined && row.price !== '')
  return (
    <ul className="grid gap-0.5 text-sm" aria-label="目标位">
      {rows.map((row) => (
        <li key={row.name} className="flex flex-wrap items-baseline gap-x-2">
          <span>{row.name}</span> <span className="tabular-nums">{moneyText(row.price)}</span>
          {row.source && (
            <>
              {' '}
              <span className="text-xs text-muted-foreground">{row.source}</span>
            </>
          )}
          {row.reached && (
            <>
              {' '}
              <span className="text-xs text-success">已到</span>
            </>
          )}
        </li>
      ))}
    </ul>
  )
}
