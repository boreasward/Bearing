<script lang="ts">
  import PageCard from '$lib/views/PageCard.svelte'
  import { Button } from '$lib/ui/button/index'
  import ConfirmDialog from '$lib/ui/confirm-dialog/ConfirmDialog.svelte'
  import { post } from '$lib/api'
  import { stopTerm } from '$lib/markets.svelte'
  import { tickerLabel } from '$lib/names.svelte'
  import { notify } from '$lib/ui/toast'
  import type { TomorrowData, TomorrowRow } from '$lib/stores/types'
  import TradeForm from './TradeForm.svelte'
  import { errorText, type WritePreview } from './types'

  // 「明天开盘前」（v3.4，A 股）：宿主算好的清单，取代今日操作。买入 / 卖出行有「记成交」（打开预填的 TradeForm），
  // 条件单行（新设 / 上调 / 改数量）有「确认已设」，两步确认后写入，写法与 TodayActions 的「确认已挂单」相同。
  // 宿主的契约（facts/tomorrow.py）：`lines` 先是各行 `rows[i].text`（同序），其后至多一句「没有变化的条件单：N 张」；
  // 没有行也没有条件单时 `lines` 只有一句（空日说明，或没有运行记录 / 日历覆盖不到的说明）。所以按位置取：
  // `lines.slice(rows.length)` 就是要另外显示的说明，不按文字去重。
  let { tomorrow, onChanged }: { tomorrow: TomorrowData; onChanged?: () => void } = $props()

  const EMPTY_LINE = '没有需要在开盘前处理的事项。'
  const rows = $derived(tomorrow.rows ?? [])
  const rest = $derived((tomorrow.lines ?? []).slice(rows.length))
  const notes = $derived(rows.length === 0 && rest.length === 0 ? [EMPTY_LINE] : rest)
  const isStop = (row: TomorrowRow) => row.kind === 'stop_set' || row.kind === 'stop_raise' || row.kind === 'stop_qty'
  const isTrade = (row: TomorrowRow) => row.kind === 'buy' || row.kind === 'sell'
  const shown = (row: TomorrowRow) => row.text.replaceAll(row.ticker, tickerLabel(row.ticker))

  let busy = $state(false)
  let confirmOpen = $state(false)
  let pending = $state<{ preview: string; write: () => Promise<unknown> } | null>(null)
  let writing = $state(false)

  async function confirmPlaced(row: TomorrowRow) {
    if (busy || row.plan_id == null || row.stop == null) return
    busy = true
    try {
      const requestId = crypto.randomUUID()
      const send = (confirmed: boolean) =>
        post<WritePreview>(`/api/plans/${row.plan_id}/stop-order`, { price: Number(row.stop), request_id: requestId, confirmed })
      const first = await send(false)
      pending = { preview: first.preview ?? '', write: () => send(true) }
      confirmOpen = true
    } catch (cause) {
      notify.error(errorText(cause))
    } finally {
      busy = false
    }
  }

  async function writePending() {
    if (!pending) return
    writing = true
    try {
      await pending.write()
      notify.success(`已确认${stopTerm()}`)
      confirmOpen = false
      pending = null
      onChanged?.()
    } catch (cause) {
      notify.error(errorText(cause))
      confirmOpen = false
      pending = null
    } finally {
      writing = false
    }
  }

  let tradeOpen = $state(false)
  let tradeRow = $state<TomorrowRow | null>(null)
  const tradeSide = $derived(tradeRow?.kind === 'sell' ? 'sell' : 'buy')
</script>

<PageCard title="明天开盘前">
  {#if rows.length}
    <ul class="grid gap-2">
      {#each rows as row, index (index)}
        <li class="grid gap-1.5 rounded-md border border-border bg-card p-3">
          <p class="text-sm">{shown(row)}</p>
          {#if isStop(row) && row.plan_id != null && row.stop != null}
            <div class="flex flex-wrap gap-2">
              <Button size="sm" disabled={busy} onclick={() => confirmPlaced(row)}>确认已设</Button>
            </div>
          {:else if isTrade(row)}
            <div class="flex flex-wrap gap-2">
              <Button size="sm" variant="outline" onclick={() => { tradeRow = row; tradeOpen = true }}>记成交</Button>
            </div>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
  {#each notes as note (note)}
    <p class="text-sm text-muted-foreground">{note}</p>
  {/each}
</PageCard>

<ConfirmDialog
  bind:open={confirmOpen}
  title="确认已设"
  consequence={pending?.preview ?? ''}
  actionLabel="确认已设"
  busy={writing}
  onConfirm={writePending}
  onCancel={() => (pending = null)}
/>

<TradeForm
  bind:open={tradeOpen}
  ticker={tradeRow?.ticker ?? ''}
  planId={tradeRow?.plan_id ?? null}
  shares={tradeRow ? (tradeRow.kind === 'sell' ? (tradeRow.quantity ?? null) : (tradeRow.shares ?? null)) : null}
  price={tradeRow?.kind === 'buy' ? (tradeRow.limit ?? null) : null}
  side={tradeSide}
  onDone={onChanged}
/>
