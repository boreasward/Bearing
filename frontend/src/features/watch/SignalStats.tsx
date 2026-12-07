// How often each signal appeared and what followed 5 / 10 / 20 sessions later; under 10 it says so.
import type { SignalStatRow } from '@/api/types'
import { StatusPill } from '@/components/domain/StatusPill'
import { pctText } from '@/lib/watch-tone'

const HORIZONS = ['5', '10', '20']

export function SignalStats({ kinds }: { kinds: SignalStatRow[] }) {
  if (kinds.length === 0) return <p className="text-sm text-muted-foreground">还没有信号记录</p>
  return (
    <div className="grid gap-3">
      {kinds.map((row) => (
        <section key={row.kind} className="grid gap-1" aria-label={row.text}>
          <h4 className="flex flex-wrap items-center gap-2 text-sm font-medium">
            {row.text}
            <span className="text-xs font-normal text-muted-foreground">出现 {row.count} 次</span>
            {!row.sufficient && <StatusPill domain="block" value="insufficient" />}
          </h4>
          <ul className="grid gap-0.5 text-xs text-muted-foreground">
            {HORIZONS.filter((key) => row.horizons[key]).map((key) => {
              const horizon = row.horizons[key]
              return (
                <li key={key}>
                  {`${key} 个交易日后：${
                    horizon.n === 0 ? '还没有计分' : `已计分 ${horizon.n} 次，上涨 ${horizon.wins} 次，平均 ${pctText(horizon.mean, true)}`
                  }`}
                </li>
              )
            })}
          </ul>
        </section>
      ))}
    </div>
  )
}
