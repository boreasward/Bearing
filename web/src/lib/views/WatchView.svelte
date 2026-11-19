<script lang="ts">
  import PageHeader from '$lib/ui/domain/PageHeader.svelte'
  import Section from '$lib/ui/domain/Section.svelte'
  import CheckupCard from '$lib/home/CheckupCard.svelte'
  import SignalStats from '$lib/home/SignalStats.svelte'
  import WatchList from '$lib/home/WatchList.svelte'
  import { signalStats, watchDetail, watchlist } from '$lib/stores'
  import ResourceBlock from './ResourceBlock.svelte'

  // 关注页（v3.5 spec §5.9）：左边名单一览，右边是点开的那一只的体检；名单底下是各种信号的计分。
  // 页面只读，名单的增删与计划都走对话。
  let { ticker = null }: { ticker?: string | null } = $props()
  const detail = $derived(ticker ? watchDetail(ticker) : null)
</script>

<div class="grid gap-4 p-4">
  <PageHeader level={1} title="关注" />
  <div class="@container">
    <div class="grid gap-4 @[880px]:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] @[880px]:items-start">
      <div class="grid min-w-0 gap-4 @[880px]:order-1">
        <ResourceBlock resource={watchlist} emptyMessage="还没有关注名单">
          {#if watchlist.data}<WatchList items={watchlist.data.items} cap={watchlist.data.cap} selected={ticker} />{/if}
        </ResourceBlock>
        <Section title="信号计分" level={3} description="只算上线后实际出现的信号；不足 10 次不能当结论。">
          <ResourceBlock resource={signalStats} emptyMessage="还没有信号记录">
            {#if signalStats.data}<SignalStats kinds={signalStats.data.kinds} />{/if}
          </ResourceBlock>
        </Section>
      </div>
      <section class="min-w-0 {ticker ? 'order-first' : ''} @[880px]:order-2" aria-label="单只体检">
        {#if detail}
          {#key ticker}
            <ResourceBlock resource={detail} emptyMessage="没有这只股票的体检">
              {#if detail.data}<CheckupCard detail={detail.data} />{/if}
            </ResourceBlock>
          {/key}
        {:else}
          <p class="text-sm text-muted-foreground">从左边选一只股票，看它的体检。</p>
        {/if}
      </section>
    </div>
  </div>
</div>
