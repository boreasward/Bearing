<script lang="ts">
  import { moneyText } from '$lib/format'
  import type { PlanLevels } from './types'

  // 三个目标位各带来源文字；已到的目标位标「已到」。旧计划只有第一个目标位，来源为空。
  let { levels, sources = null, stage = 0 }: { levels: PlanLevels; sources?: string[] | null; stage?: number } = $props()

  const NAMES = ['第一目标位', '第二目标位', '第三目标位']
  const rows = $derived(
    [levels.target1, levels.target2, levels.target3]
      .map((price, index) => ({ name: NAMES[index], price, source: sources?.[index] ?? null, reached: stage > index }))
      .filter(row => row.price !== null && row.price !== undefined && row.price !== ''),
  )
</script>

<ul class="grid gap-0.5 text-sm" aria-label="目标位">
  {#each rows as row (row.name)}
    <li class="flex flex-wrap items-baseline gap-x-2">
      <span>{row.name}</span>{' '}<span class="tabular-nums">{moneyText(row.price)}</span>
      {#if row.source}{' '}<span class="text-xs text-muted-foreground">{row.source}</span>{/if}
      {#if row.reached}{' '}<span class="text-xs text-success">已到</span>{/if}
    </li>
  {/each}
</ul>
