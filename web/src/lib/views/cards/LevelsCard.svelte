<script lang="ts">
  import PlanLevels from '$lib/ui/domain/PlanLevels.svelte'
  import MetricValue from '$lib/ui/domain/MetricValue.svelte'
  import CardFrame from './CardFrame.svelte'
  import { record, records, num, text } from '../data'
  import type { CallMeta } from '../registry'
  let { data, meta }: { data: unknown; meta: CallMeta } = $props()
  const row = $derived(record(data))
  const levels = $derived(record(row.levels))
  const sources = $derived(Array.isArray(row.target_sources) ? row.target_sources.map(String) : [])
  const targets = $derived([['第一目标位', levels.target1], ['第二目标位', levels.target2], ['第三目标位', levels.target3]].filter(([, price]) => num(price) !== null))
  const signals = $derived(records(row.signals).map(signal => text(signal.text)).join('、'))
</script>
<CardFrame title="计划价位" {data} {meta}>
  <PlanLevels low={num(levels.entry_low)} high={num(levels.entry_high)} stop={num(levels.stop)} target1={num(levels.target1)} shares={num(record(row.sizing).shares)} />
  {#if targets.length}
    <ul class="grid gap-0.5 text-sm" aria-label="目标位">
      {#each targets as [name, price], index (name)}<li>{name} <MetricValue value={num(price)} currency />{#if sources[index]}{' '}<span class="text-xs text-muted-foreground">{sources[index]}</span>{/if}</li>{/each}
    </ul>
  {/if}
  {#if row.short}<p class="text-sm text-warn">钱不够，差 <MetricValue value={num(row.short_amount)} currency /></p>{/if}
  {#if signals}<p class="text-xs text-muted-foreground">信号：{signals}</p>{/if}
  <p class="text-sm">ATR <MetricValue value={num(row.atr)} /> · 口径 {text(row.levels_source ?? 'host')} · 参考价 <MetricValue value={num(row.ref_price)} currency /></p>
  <p class="text-xs text-muted-foreground">{text(row.session)} · 有效至 {text(row.valid_until)}</p>
</CardFrame>
