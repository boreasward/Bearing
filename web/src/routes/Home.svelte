<script lang="ts">
  import { onMount, tick } from 'svelte'
  import { parseHash, hrefOf, marketOfHash, type ViewName } from '$lib/router'
  import { activeMarket, initialMarket, loadMarkets, setMarket, type MarketCode } from '$lib/markets.svelte'
  import { today, chats, invalidateAll, resetAll } from '$lib/stores'
  import { loadNames, resetNames } from '$lib/names.svelte'
  import { BRING_EVENT, ACTION_EVENT, type BringEvent, type ActionEvent, type ContextChip } from '$lib/views/context'
  import Shell from '$lib/shell/Shell.svelte'
  import ChatPanel from '$lib/chat/ChatPanel.svelte'
  import DashboardPane from '$lib/drawer/DashboardPane.svelte'
  import MarketPane from '$lib/drawer/MarketPane.svelte'
  import JobsPane from '$lib/drawer/JobsPane.svelte'
  import ToolsPane from '$lib/drawer/ToolsPane.svelte'
  import TodayView from '$lib/views/TodayView.svelte'
  import AccountView from '$lib/views/AccountView.svelte'
  import MarketView from '$lib/views/MarketView.svelte'
  import PlansView from '$lib/views/PlansView.svelte'
  import ResearchView from '$lib/views/ResearchView.svelte'
  import RetrospectView from '$lib/views/RetrospectView.svelte'
  import JobsView from '$lib/views/JobsView.svelte'
  import SettingsSheet from '$lib/home/SettingsSheet.svelte'
  // Align the market with the link before anything is fetched, so the first requests already carry the right one.
  const startMarket = initialMarket(location.hash)
  if (startMarket !== activeMarket.code) setMarket(startMarket)
  let hash = $state(location.hash)
  const route = $derived(parseHash(hash))
  let recentChatId = $state<string | null>(null)
  // Until the chat list of the new market has arrived, the old market's chats must not be picked as the current chat.
  let switching = $state(false)
  $effect(() => { if (switching && chats.state !== 'loading') switching = false })
  const chatRows = $derived(switching ? [] : chats.data?.chats ?? [])
  // Same for the today numbers (top bar 「数据截至」, left-rail badges): after a market change they stay hidden until the
  // new market's answer is ready, and for good if it fails, rather than showing the other market's data.
  let todaySettled = $state(true)
  $effect(() => { if (!todaySettled && today.state !== 'loading') todaySettled = today.state === 'ready' })
  const chatId = $derived(route.kind === 'chat' ? route.chatId ?? chatRows[0]?.chat_id ?? null : recentChatId ?? chatRows[0]?.chat_id ?? null)
  const session = $derived(new URLSearchParams(hash.split('?')[1] ?? '').get('session'))
  const titles: Record<ViewName, string> = { today:'今日', account:'账户', market:'行情', plans:'计划与持仓', research:'研究', retrospect:'复盘', jobs:'定时任务' }
  const title = $derived(route.kind === 'view' ? titles[route.view] : chatRows.find(row => row.chat_id === chatId)?.title || '新对话')
  let settingsOpen = $state(false)
  let shell: Shell | undefined = $state()
  let panel: ChatPanel | undefined = $state()
  let prefillChips = $state<ContextChip[] | undefined>()
  let prefillText = $state<{ text: string; seq: number } | undefined>()
  let prefillSeq = 0
  $effect(() => { if (route.kind === 'chat' && chatId) recentChatId = chatId })
  function navigate(hashValue: string) { hash = hashValue; location.hash = hashValue }
  async function openChat() {
    await shell?.dismissForChat()
    navigate(hrefOf({ kind: 'chat', chatId }, activeMarket.code))
    await tick(); await panel?.focusInput()
  }
  function bring(chip: ContextChip) { prefillChips = [chip]; void openChat() }
  function startResearch(text: string) { prefillText = { text, seq: ++prefillSeq }; void openChat() }
  async function newChat() {
    const id = await panel?.createChat()
    if (id) { recentChatId = id; navigate(hrefOf({ kind: 'chat', chatId: id }, activeMarket.code)) }
  }
  // Everything cached belongs to the market that was left: clear it first (so nothing of it shows, mounted or not),
  // then refetch what is mounted; the short names are per market too.
  function refetchForMarket() {
    resetAll(); invalidateAll(); resetNames(); void loadNames()
  }
  // Leave the current page for its counterpart in the active market: a view keeps its name but loses its id and
  // `?session`; a conversation goes to that market's most recent one (or a new one). The old market's data is
  // cleared and refetched; the chat panel is rebuilt under `{#key}`, whose teardown aborts a stream that is still running.
  function enterMarket() {
    refetchForMarket(); recentChatId = null; switching = true; todaySettled = false
    if (route.kind === 'gallery') return
    navigate(hrefOf(route.kind === 'view' ? { kind: 'view', view: route.view, id: null } : { kind: 'chat', chatId: null }, activeMarket.code))
  }
  function changeMarket(code: MarketCode) {
    if (code === activeMarket.code) return
    setMarket(code); enterMarket()
  }
  // A link without a prefix is an old (US) link, except the bare `#` and the dev gallery `#_ui`, which name no market.
  const linkedMarket = (value: string): MarketCode | null => marketOfHash(value) ?? (value === '' || value === '#' || parseHash(value).kind === 'gallery' ? null : 'us')
  onMount(() => {
    const hashChanged = () => {
      hash = location.hash
      const linked = linkedMarket(hash)
      if (linked && linked !== activeMarket.code) { setMarket(linked); refetchForMarket(); recentChatId = null; switching = true; todaySettled = false }
    }
    const brought = (event: Event) => bring((event as BringEvent).detail)
    const action = (event: Event) => panel?.appendFeedback((event as ActionEvent).detail.text)
    const key = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') { event.preventDefault(); void openChat() }
    }
    window.addEventListener('hashchange', hashChanged)
    const opened = activeMarket.code
    void loadNames()
    void loadMarkets().then(() => { if (activeMarket.code !== opened) enterMarket() })
    window.addEventListener(BRING_EVENT, brought)
    window.addEventListener(ACTION_EVENT, action)
    window.addEventListener('keydown', key)
    return () => {
      window.removeEventListener('hashchange', hashChanged)
      window.removeEventListener(BRING_EVENT, brought)
      window.removeEventListener(ACTION_EVENT, action)
      window.removeEventListener('keydown', key)
    }
  })
</script>
<Shell bind:this={shell} {title} session={todaySettled ? today.data?.session ?? null : null} counts={todaySettled ? today.data?.counts ?? null : null} chats={chatRows} currentChatId={chatId}
  onNewChat={() => { void newChat() }} onOpenSettings={() => { settingsOpen = true }} onMarketChange={changeMarket}>
  {#snippet center()}
    {#key activeMarket.code}
    <div class="h-full" hidden={route.kind !== 'chat'}><ChatPanel bind:this={panel} {chatId} {prefillChips} {prefillText} onWrote={() => { recentChatId = chatId }} /></div>
    {#if route.kind === 'view'}
      {#if route.view === 'today'}<TodayView {session} />
      {:else if route.view === 'account'}<div class="p-4"><AccountView /></div>
      {:else if route.view === 'market'}<div class="p-4"><MarketView /></div>
      {:else if route.view === 'plans'}<PlansView id={route.id} />
      {:else if route.view === 'research'}<ResearchView id={route.id} onStartResearch={startResearch} />
      {:else if route.view === 'retrospect'}<RetrospectView />
      {:else if route.view === 'jobs'}<div class="p-4"><JobsView /></div>{/if}
    {/if}
    {/key}
  {/snippet}
  {#snippet drawerPane(pane)}
    {#key activeMarket.code}
    {#if pane === 'dash'}<DashboardPane onBring={bring} />
    {:else if pane === 'market'}<MarketPane onBring={bring} />
    {:else if pane === 'jobs'}<JobsPane onBring={bring} />
    {:else}<ToolsPane />{/if}
    {/key}
  {/snippet}
</Shell>
<SettingsSheet bind:open={settingsOpen} onSaved={invalidateAll} />
