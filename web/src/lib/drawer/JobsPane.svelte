<script lang="ts">
  import { runs } from '$lib/stores'
  import Section from '$lib/ui/domain/Section.svelte'
  import DataBlock from '$lib/ui/domain/DataBlock.svelte'
  import ResourceBlock from '$lib/views/ResourceBlock.svelte'
  import RunStatus from '$lib/views/RunStatus.svelte'
  import { fmtBeijing } from '$lib/format'
  const recent = $derived(runs.data?.runs.slice(0, 4) ?? [])
  const week = $derived.by(() => {
    void runs.data
    const parts = new Intl.DateTimeFormat('en-CA', { timeZone:'America/New_York', year:'numeric', month:'2-digit', day:'2-digit' }).formatToParts(new Date())
    const get = (key: string) => parts.find(part => part.type === key)?.value ?? ''
    const start = new Date(`${get('year')}-${get('month')}-${get('day')}T00:00:00Z`)
    start.setUTCDate(start.getUTCDate() - (start.getUTCDay() + 6) % 7)
    const end = new Date(start); end.setUTCDate(end.getUTCDate() + 4)
    return { start:start.toISOString().slice(0, 10), end:end.toISOString().slice(0, 10) }
  })
  const weekly = $derived(runs.data?.runs.find(row => row.session >= week.start && row.session <= week.end && row.brief?.weekly.present))
</script>
<div class="grid gap-5 text-sm">
  <Section title="每日简报">
    {#snippet actions()}<a href="#jobs" aria-label="打开定时任务">›</a>{/snippet}
    <ResourceBlock resource={runs} emptyMessage="还没有运行记录">
      <p>下次 {fmtBeijing(runs.data?.schedule.next_at)}</p>
      <DataBlock state={recent.length ? 'ready' : 'empty'} message="还没有运行记录"><ul class="grid gap-2">{#each recent as row}<li class="flex flex-wrap items-center gap-1">{row.session} <RunStatus brief={row.brief} /></li>{/each}</ul></DataBlock>
    </ResourceBlock>
  </Section>
  <Section title="周报">
    {#snippet actions()}<a href="#jobs" aria-label="打开周报任务">›</a>{/snippet}
    <ResourceBlock resource={runs} emptyMessage="还没有运行记录">
      <p>本周窗口：{week.start} 至 {week.end}</p><p>{weekly ? `已生成 · ${weekly.brief?.weekly.pushed_at ? '已推送' : '未推送'}` : '本周还没有周报'}</p>
    </ResourceBlock>
  </Section>
</div>
