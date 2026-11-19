<script lang="ts">
  import * as Table from '$lib/ui/table/index'
  import TonePill from '$lib/ui/domain/TonePill.svelte'
  import type { WatchItem } from './types'
  import { STATUS_TEXT, nearestText, todayTone, trendTone } from './watch-tone'

  // 关注名单一览（v3.5 spec §5.9）：股票与行业、趋势、今天的信号或指令、离最近上下关键价位的距离。
  // 有信号或指令的在前，持仓其次，其余按离关键价位远近——排序由接口给，这里原样显示。
  let { items, cap, selected = null }: { items: WatchItem[]; cap: number; selected?: string | null } = $props()

  const subline = (item: WatchItem) => [item.industry, item.role === 'holding' ? '持仓' : null].filter(Boolean).join(' · ')
</script>

<section class="grid gap-2" aria-label="关注名单">
  <h2 class="text-base font-serif font-semibold">关注名单 · {items.length} / {cap}</h2>
  {#if items.length === 0}
    <p class="text-sm text-muted-foreground">关注名单是空的：在对话里让助手把股票加进关注名单。</p>
  {:else}
    <Table.Root>
      <Table.Header>
        <Table.Row>
          <Table.Head>股票</Table.Head>
          <Table.Head>趋势</Table.Head>
          <Table.Head>今天</Table.Head>
          <Table.Head>离最近关键价位</Table.Head>
        </Table.Row>
      </Table.Header>
      <Table.Body>
        {#each items as item (item.ticker)}
          <Table.Row aria-current={selected === item.ticker ? 'true' : undefined} class={selected === item.ticker ? 'bg-muted' : ''}>
            <Table.Cell class="align-top">
              <a class="font-medium underline-offset-2 hover:underline" href={`#watch/${encodeURIComponent(item.ticker)}`}>{item.ticker}</a>
              {#if subline(item)}<div class="text-xs text-muted-foreground">{subline(item)}</div>{/if}
            </Table.Cell>
            <Table.Cell class="align-top">
              <TonePill tone={trendTone(item.trend)} text={item.trend_text} />
              {#if item.status === 'no_bar'}<div class="mt-1 text-xs text-muted-foreground">{STATUS_TEXT.no_bar}</div>{/if}
            </Table.Cell>
            <Table.Cell class="align-top whitespace-normal">
              {#if item.today.kind === 'none'}
                <span class="text-xs text-muted-foreground">无信号</span>
              {:else}
                <TonePill tone={todayTone(item.today.kind)} text={item.today.text ?? ''} />
              {/if}
            </Table.Cell>
            <Table.Cell class="align-top text-xs">
              {#if item.status !== 'ok' || (!item.nearest.above && !item.nearest.below)}
                <span class="text-muted-foreground">没算</span>
              {:else}
                {#if item.nearest.above}<div>{nearestText('above', item.nearest.above)}</div>{/if}
                {#if item.nearest.below}<div class="text-muted-foreground">{nearestText('below', item.nearest.below)}</div>{/if}
              {/if}
            </Table.Cell>
          </Table.Row>
        {/each}
      </Table.Body>
    </Table.Root>
  {/if}
</section>
