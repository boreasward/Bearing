import type { BacktestRunInfo } from '@/api/types'
import { PageCard } from '@/components/domain/PageCard'
import { DASH } from '@/lib/backtest-text'
import { fmtBeijing } from '@/lib/format'

// slippage is a ratio string ("0.0005"), shown as the percentage per side
function slipText(value: unknown): string {
  const n = Number(value)
  return value === '' || !Number.isFinite(n) ? DASH : `${Number((n * 100).toFixed(3))}%`
}

function paramLines(params: Record<string, unknown>): string[] {
  const known = (key: string) => params[key] !== undefined && params[key] !== null
  return [
    known('slippage') ? `滑点（每边）${slipText(params.slippage)}` : null,
    known('hold_cap') ? `持有上限（交易日）${params.hold_cap}` : null,
    known('valid_sessions') ? `有效期（交易日）${params.valid_sessions}` : null,
    known('control_stop_atr') ? `对照止损（ATR）${params.control_stop_atr}` : null,
  ].filter((line): line is string => line !== null)
}

export function RunInfo({ run, notes }: { run: BacktestRunInfo; notes: string[] }) {
  const problems = (
    [
      ['取不到数据', run.failed],
      ['重放出错', run.errors],
      ['纳指 100 里没有日线', run.market_missing],
      ['日线不是最新', run.behind],
    ] as [string, string[] | undefined][]
  ).filter((group): group is [string, string[]] => (group[1]?.length ?? 0) > 0)
  const params = paramLines((run.params ?? {}) as Record<string, unknown>)
  return (
    <PageCard title="运行信息">
      <p className="text-sm">{`回测截至 ${run.through} · 起算 ${run.start}`}</p>
      {run.stale && <p className="text-sm text-warn">回测已超过 90 天，建议重跑</p>}
      <ul className="grid gap-0.5 text-sm text-muted-foreground">
        <li>{`股票池 ${run.pool_size} 只（成分股截至 ${run.pool_as_of}）`}</li>
        {problems.map(([label, tickers]) => (
          <li key={label}>{`${label} ${tickers.length} 只：${tickers.join('、')}`}</li>
        ))}
        <li>{`信号 ${run.counts.signals} 次 · 对照 ${run.counts.controls} 次 · 未结束 ${run.counts.unfinished} 笔`}</li>
        {params.length > 0 && <li>参数与成本假设：{params.join(' · ')}</li>}
        <li>完成于 {fmtBeijing(run.finished_at)}</li>
      </ul>
      {notes.length > 0 && (
        <ul className="grid gap-0.5 text-sm" aria-label="固定说明">
          {notes.map((note) => (
            <li key={note}>{note}</li>
          ))}
        </ul>
      )}
    </PageCard>
  )
}
