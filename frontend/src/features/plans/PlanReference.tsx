// How the signal of this plan did in the backtest, always with the group level, the cutoff and the sample size.
import { loadErrorText } from '@/api/errors'
import { useBacktestReference } from '@/api/queries'
import { DataBlock } from '@/components/domain/DataBlock'
import { TonePill } from '@/components/domain/TonePill'
import { DASH, edgeText, plain, ratioPct } from '@/lib/backtest-text'

export function PlanReference({ planId }: { planId: number }) {
  const reference = useBacktestReference({ planId })
  const data = reference.data
  // a plan that did not come from a buy signal (an adopted position) has no reference at all
  if (reference.isSuccess && (data === null || data === undefined || data.kind === null)) return null
  const stats = data?.status === 'ok' ? data.stats : null
  const control = data?.control ?? null
  const edges = control
    ? [
        edgeText('', control.edge_r, ' R', (value) => Number(value).toFixed(2)),
        edgeText('20 日涨幅', control.edge_ret20, '', (value) => ratioPct(value)),
      ].filter((line): line is string => line !== null)
    : []
  const state = reference.isError ? 'error' : reference.isPending ? 'loading' : !stats && !data?.note ? 'empty' : 'ready'
  return (
    <div className="grid gap-1" role="region" aria-label="历史参照">
      <DataBlock
        state={state}
        message={reference.isError ? loadErrorText(reference.error) : '这份计划没有历史参照'}
        onRetry={() => void reference.refetch()}
        skeleton="row"
      >
        {data && stats ? (
          <div className="grid gap-1.5 rounded-md border border-border p-2 text-sm">
            <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
              <span className="font-medium text-foreground">历史参照</span>
              <span>{`${data.level_text ?? ''}${data.run ? ` · 回测截至 ${data.run.through}` : ''}`}</span>
              {data.optimistic && <TonePill tone="warn" text="偏乐观" />}
              {data.run?.stale && <span className="text-warn">回测已超过 90 天，建议重跑</span>}
            </p>
            <p>{`出现 ${stats.signals} 次 · 成交率 ${ratioPct(stats.fill_rate)} · 已结束 ${stats.filled} 笔 · 涉及 ${stats.tickers} 只股票 · 跨 ${stats.months} 个月`}</p>
            <ul className="flex flex-wrap gap-x-4 gap-y-0.5 tabular-nums">
              <li>胜率 {ratioPct(stats.win_rate)}</li>
              <li>每笔平均 R {plain(stats.avg_r)}</li>
              <li>盈亏比 {plain(stats.payoff)}</li>
              <li>持有天数中位数 {stats.hold_median === null ? DASH : `${stats.hold_median} 天`}</li>
              <li>{`R 四分位 ${plain(stats.q1_r)} ~ ${plain(stats.q3_r)}`}</li>
              <li>最长连亏 {stats.max_losing_streak === null ? DASH : `${stats.max_losing_streak} 笔`}</li>
            </ul>
            {control && (
              <p className="text-xs text-muted-foreground">
                {`对照：${control.level_text}，已结束 ${control.filled} 笔，每笔平均 R ${plain(control.avg_r)}`}
                {edges.map((line) => (
                  <span key={line}>
                    {' · '}
                    <span className="text-foreground">{line}</span>
                  </span>
                ))}
              </p>
            )}
            {data.others.length > 0 && (
              <>
                <p className="text-xs text-muted-foreground">
                  {`计划里的其他信号（各按自己能用的最细分组${data.run ? `，回测截至 ${data.run.through}` : ''}）`}
                </p>
                <ul className="grid gap-0.5 text-xs" aria-label="计划里的其他信号">
                  {data.others.map((other) => (
                    <li key={other.kind}>
                      {other.level_text && other.avg_r !== null
                        ? `${other.level_text}：出现 ${other.signals} 次，每笔平均 R ${other.avg_r}`
                        : `${other.kind_text}：样本不足`}
                    </li>
                  ))}
                </ul>
              </>
            )}
          </div>
        ) : (
          data?.note && <p className="text-xs text-muted-foreground">{data.note}</p>
        )}
      </DataBlock>
    </div>
  )
}
