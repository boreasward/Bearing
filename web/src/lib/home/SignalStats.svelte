<script lang="ts">
  import StatusPill from '$lib/ui/domain/StatusPill.svelte'
  import type { SignalStatRow } from './types'
  import { pctText } from './watch-tone'

  // 信号计分：每种信号出现过几次，5 / 10 / 20 个交易日后各有几次已计分、几次上涨、平均涨跌。
  // 不足 10 次写「样本不足」，不能当结论（v3.5 spec §5.7）。
  let { kinds }: { kinds: SignalStatRow[] } = $props()

  const HORIZONS = ['5', '10', '20']
  const horizonsOf = (row: SignalStatRow) => HORIZONS.filter(key => row.horizons[key]).map(key => ({ key, ...row.horizons[key] }))
</script>

{#if kinds.length === 0}
  <p class="text-sm text-muted-foreground">还没有信号记录</p>
{:else}
  <div class="grid gap-3">
    {#each kinds as row (row.kind)}
      <section class="grid gap-1" aria-label={row.text}>
        <h4 class="flex flex-wrap items-center gap-2 text-sm font-medium">
          {row.text}
          <span class="text-xs font-normal text-muted-foreground">出现 {row.count} 次</span>
          {#if !row.sufficient}<StatusPill domain="block" value="insufficient" />{/if}
        </h4>
        <ul class="grid gap-0.5 text-xs text-muted-foreground">
          {#each horizonsOf(row) as horizon (horizon.key)}
            <li>
              {horizon.key} 个交易日后：{#if horizon.n === 0}还没有计分{:else}已计分 {horizon.n} 次，上涨 {horizon.wins} 次，平均 {pctText(horizon.mean, true)}{/if}
            </li>
          {/each}
        </ul>
      </section>
    {/each}
  </div>
{/if}
