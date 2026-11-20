<script lang="ts">
  import DataBlock from '$lib/ui/domain/DataBlock.svelte'
  import TonePill from '$lib/ui/domain/TonePill.svelte'
  import { createResource } from '$lib/stores/resource.svelte'
  import { DASH, edgeText, plain, ratioPct } from './backtest-text'
  import type { BacktestReference } from './types'

  // 计划卡上的历史参照（v3.6 spec §5.8）：这份计划的信号在回测里的表现，旁边总带着分组层级、回测截止日和样本数。
  // 不是 ok 时只写后端给的 note、不给数字；取数失败只占这一块（数据块的出错态），不影响计划卡其余部分。
  // 不是由买入信号生成的计划（补录的持仓）没有参照，整块不出现。
  let { planId }: { planId: number } = $props()

  const reference = createResource<BacktestReference>(() => `/api/backtest/reference?plan_id=${planId}`)
  const data = $derived(reference.data)
  const hidden = $derived(reference.state === 'ready' && (data === null || data.kind == null))
  const stats = $derived(data?.status === 'ok' ? data.stats : null)
  const control = $derived(data?.control ?? null)
  const edges = $derived(control ? [
    edgeText('', control.edge_r, ' R', value => Number(value).toFixed(2)),
    edgeText('20 日涨幅', control.edge_ret20, '', value => ratioPct(value)),
  ].filter((line): line is string => line !== null) : [])
</script>

{#if !hidden}
  <div class="grid gap-1" role="region" aria-label="历史参照">
    <DataBlock state={reference.state === 'ready' && !stats && !data?.note ? 'empty' : reference.state} message={reference.error || '这份计划没有历史参照'} onRetry={() => void reference.load()} skeleton="row">
      {#if data && stats}
        <div class="grid gap-1.5 rounded-md border border-border p-2 text-sm">
          <p class="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
            <span class="font-medium text-foreground">历史参照</span>
            <span>{data.level_text}{#if data.run}{' · '}回测截至 {data.run.through}{/if}</span>
            {#if data.optimistic}<TonePill tone="warn" text="偏乐观" />{/if}
            {#if data.run?.stale}<span class="text-warn">回测已超过 90 天，建议重跑</span>{/if}
          </p>
          <p>出现 {stats.signals} 次 · 成交率 {ratioPct(stats.fill_rate)} · 已结束 {stats.filled} 笔 · 涉及 {stats.tickers} 只股票 · 跨 {stats.months} 个月</p>
          <ul class="flex flex-wrap gap-x-4 gap-y-0.5 tabular-nums">
            <li>胜率 {ratioPct(stats.win_rate)}</li>
            <li>每笔平均 R {plain(stats.avg_r)}</li>
            <li>盈亏比 {plain(stats.payoff)}</li>
            <li>持有天数中位数 {stats.hold_median === null ? DASH : `${stats.hold_median} 天`}</li>
            <li>R 四分位 {plain(stats.q1_r)} ~ {plain(stats.q3_r)}</li>
            <li>最长连亏 {stats.max_losing_streak === null ? DASH : `${stats.max_losing_streak} 笔`}</li>
          </ul>
          {#if control}
            <p class="text-xs text-muted-foreground">
              对照：{control.level_text}，已结束 {control.filled} 笔，每笔平均 R {plain(control.avg_r)}
              {#each edges as line (line)}{' · '}<span class="text-foreground">{line}</span>{/each}
            </p>
          {/if}
          {#if data.others.length}
            <p class="text-xs text-muted-foreground">计划里的其他信号（各按自己能用的最细分组{#if data.run}{'，'}回测截至 {data.run.through}{/if}）</p>
            <ul class="grid gap-0.5 text-xs" aria-label="计划里的其他信号">
              {#each data.others as other (other.kind)}
                <li>
                  {#if other.level_text && other.avg_r !== null}{other.level_text}：出现 {other.signals} 次，每笔平均 R {other.avg_r}{:else}{other.kind_text}：样本不足{/if}
                </li>
              {/each}
            </ul>
          {/if}
        </div>
      {:else if data?.note}
        <p class="text-xs text-muted-foreground">{data.note}</p>
      {/if}
    </DataBlock>
  </div>
{/if}
