<script lang="ts">
  import { Button } from '$lib/ui/button/index'
  import { activeMarket, type MarketCode } from '$lib/markets.svelte'
  let { onChange }: { onChange(code: MarketCode): void } = $props()
</script>
<div class="flex items-center gap-1" role="group" aria-label="市场">
  {#each activeMarket.profiles as profile (profile.code)}
    {@const current = activeMarket.code === profile.code}
    {#if profile.ready}
      <Button variant="ghost" size="sm" aria-pressed={current} class={current ? 'bg-muted' : ''}
        onclick={() => { if (!current) onChange(profile.code) }}>{profile.label}</Button>
    {:else}
      <!-- A disabled button swallows pointer events, so the reason tooltip sits on the wrapper. -->
      <span title={profile.reason ?? undefined}>
        <Button variant="ghost" size="sm" disabled aria-pressed={current}>{profile.label}</Button>
      </span>
      {#if profile.reason}<span class="sr-only">{profile.reason}</span>{/if}
    {/if}
  {/each}
</div>
