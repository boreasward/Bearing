import { afterEach, beforeEach, expect, it, vi, type Mock } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte'
import { tick } from 'svelte'
import { layout } from '$lib/shell/layout.svelte'
import { BUILTIN_PROFILES, activeMarket, loadMarkets, setMarket } from '$lib/markets.svelte'
import Home from './Home.svelte'
import * as stores from '$lib/stores'
import { bringToChat, actionCompleted } from '$lib/views/context'
import { fixture } from '$lib/views/test-fixtures'
import { todayData, marketData, runsData } from '$lib/views/workbench-fixtures'
const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })
const chat = { chat_id: 'c1', title: '最近问题', read_only: false, created_at: '2026-11-09T00:00:00Z', last_message_at: '2026-11-09T00:00:00Z', model: 'test-model' }
let fetcher: Mock<(input: RequestInfo | URL, init?: RequestInit) => Promise<Response>>
function setup(empty = false) {
  fetcher = vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input)
    if (path === '/api/chats') return json({ chats: [chat] })
    if (path === '/api/chats/c1') return json({ chat, messages: [{ seq: 1, role: 'user', content: '最近一段对话', tool_refs: [] }] })
    if (path === '/api/today') return json(empty ? { ...todayData, session: null, actions: [], counts: { actions: 0, holdings: 0, pending: 0, watching: 0 } } : todayData)
    if (path === '/api/market') return empty ? json({ error: 'no_run' },404) : json(marketData)
    if (path === '/api/runs') return json(empty ? { ...runsData, runs: [] } : runsData)
    if (path === '/api/account') return json(fixture('get_account'))
    if (path.startsWith('/api/ledger')) return json({ trades: [], cash_flows: [], equity: [], voids: [] })
    if (path.startsWith('/api/plans?')) return json({ plans: [] })
    if (path.startsWith('/api/research?')) return json({ research: [] })
    if (path.startsWith('/api/briefs/')) return json({ error: 'no_run' },404)
    if (path.startsWith('/api/briefs?')) return json({ briefs: [] })
    if (path.startsWith('/api/retrospect')) return json({ empty: true, weekly: { week_start:'2026-11-09' } })
    return json({})
  })
  vi.stubGlobal('fetch', fetcher)
}
beforeEach(() => { Object.assign(layout, { narrow:false, drawer:'dash', navSegment:'quick', navCollapsed:false }); location.hash = ''; localStorage.clear(); setup(); stores.invalidateAll() })
afterEach(async () => {
  cleanup(); await tick(); vi.restoreAllMocks(); vi.unstubAllGlobals(); setMarket('us')
  // 档案是模块级状态：把某个用例改过的就绪状态还原
  vi.stubGlobal('fetch', vi.fn(async () => json({ markets: [BUILTIN_PROFILES.us, BUILTIN_PROFILES.cn] }))); await loadMarkets(); vi.unstubAllGlobals()
})
it('default_route_opens_latest_chat', async () => {
  render(Home)
  expect(await screen.findByText('最近一段对话')).toBeVisible()
  expect(fetcher.mock.calls.some(([url]) => url === '/api/chats/c1')).toBe(true)
})
it.each([['today','今日'],['account','账户'],['market','行情'],['plans','计划与持仓'],['research','研究'],['retrospect','复盘'],['jobs','定时任务']])('view_routes_render_the_view %s', async (hash,title) => {
  location.hash = `#${hash}`; render(Home)
  await waitFor(() => expect(document.querySelector('[data-slot="page-header"]')).toHaveTextContent(title))
})
it('unknown_hash_falls_back_to_chat', async () => {
  location.hash = '#unknown'; render(Home)
  expect(await screen.findByText('最近一段对话')).toBeVisible()
})
it('bring_into_chat_switches_to_chat_with_chip', async () => {
  location.hash = '#plans'; render(Home)
  await screen.findAllByRole('heading', { name:'计划与持仓', level:1 })
  bringToChat({ kind:'plan', ticker:'RKLB', id:12 })
  expect(await screen.findByRole('button', { name:'移除 RKLB · 计划 #12' })).toBeVisible()
  expect(location.hash).toBe('#chat/c1')
})
it('no_run_state_renders_empty_panes', async () => {
  setup(true); stores.invalidateAll(); render(Home)
  expect((await screen.findAllByText('还没有运行记录')).some(node => node.closest('header'))).toBe(true)
  await fireEvent.click(screen.getByRole('button', { name:'行情' }))
  expect(await screen.findByText('还没有运行记录', { selector:'p.text-sm' })).toBeVisible()
  await fireEvent.click(screen.getByRole('button', { name:'定时任务' }))
  expect(await screen.findByText('还没有运行记录', { selector:'p.text-sm' })).toBeVisible()
  await fireEvent.click(screen.getByRole('button', { name:'仪表' }))
  expect(await screen.findByText('今日无操作')).toBeVisible()
})
it('cmd_k_focuses_the_input', async () => {
  location.hash = '#account'; render(Home)
  await screen.findAllByRole('heading', { name:'账户', level:1 })
  await fireEvent.keyDown(window, { key:'k', metaKey:true })
  await waitFor(() => expect(document.activeElement).toBe(screen.getByLabelText('提问')))
  expect(location.hash).toBe('#chat/c1')
})
it('switching views keeps the same chat stream alive', async () => {
  let controller!: ReadableStreamDefaultController<Uint8Array>
  const response = new Response(new ReadableStream<Uint8Array>({ start(value) { controller = value } }))
  const original = fetcher.getMockImplementation()!
  fetcher.mockImplementation(async (url: RequestInfo | URL, init?: RequestInit) => String(url).endsWith('/messages') ? response : original(url,init))
  render(Home)
  await screen.findByText('最近一段对话')
  await fireEvent.input(screen.getByLabelText('提问'), { target:{ value:'继续问' } })
  await fireEvent.click(screen.getByRole('button', { name:'发送' }))
  const emit = (kind: string, text = '') => controller.enqueue(new TextEncoder().encode(`event: ${kind}\ndata: ${JSON.stringify({ kind, text })}\n\n`))
  emit('text','保持连接')
  expect(await screen.findByText('保持连接')).toBeVisible()
  location.hash = '#market'; window.dispatchEvent(new Event('hashchange'))
  await waitFor(() => expect(screen.getByText('保持连接')).not.toBeVisible())
  emit('text','，完成回答'); emit('done'); controller.close()
  await fireEvent.keyDown(window, { key:'k', ctrlKey:true })
  expect(await screen.findByText('保持连接，完成回答')).toBeVisible()
  expect(fetcher.mock.calls.filter(([url]) => String(url).endsWith('/messages'))).toHaveLength(1)
  expect(fetcher.mock.calls.some(([url]) => String(url).endsWith('/cancel'))).toBe(false)
})

it('page action feedback stays local and follows the most recent conversation', async () => {
  location.hash = '#account'; render(Home)
  await waitFor(() => expect(fetcher.mock.calls.some(([url]) => url === '/api/chats/c1')).toBe(true))
  actionCompleted('已记录出入金')
  await fireEvent.keyDown(window, { key:'k', metaKey:true })
  expect(await screen.findByText('已记录出入金')).toBeVisible()
  expect(fetcher.mock.calls.some(([url]) => String(url).endsWith('/messages'))).toBe(false)
})
it('serializes repeated new-chat actions from the left rail', async () => {
  let settle!: (response: Response) => void
  const created = new Promise<Response>(resolve => { settle = resolve })
  const original = fetcher.getMockImplementation()!
  fetcher.mockImplementation(async (url, init) => {
    if (url === '/api/chats' && init?.method === 'POST') return created
    if (url === '/api/chats/new') return json({ chat:{ ...chat, chat_id:'new' }, messages:[] })
    return original(url, init)
  })
  layout.navSegment = 'chats'; render(Home)
  await screen.findByText('最近一段对话')
  const button = screen.getByRole('button', { name:'新开对话' })
  await fireEvent.click(button); await fireEvent.click(button)
  expect(fetcher.mock.calls.filter(([url, init]) => url === '/api/chats' && init?.method === 'POST')).toHaveLength(1)
  settle(json({ chat_id:'new' }))
  await waitFor(() => expect(location.hash).toBe('#chat/new'))
})
it.each(['navigation', 'drawer'])('narrow Cmd/Ctrl+K closes the %s Sheet before focusing chat', async (sheet) => {
  vi.stubGlobal('matchMedia', vi.fn(() => ({ matches:true, addEventListener:vi.fn(), removeEventListener:vi.fn() })))
  location.hash = '#account'; layout.drawer = 'closed'; render(Home)
  await screen.findByText('最近一段对话')
  const opener = await screen.findByRole('button', { name: sheet === 'navigation' ? '打开左栏' : '仪表' })
  await fireEvent.click(opener)
  const dialog = await screen.findByRole('dialog', { name:sheet === 'navigation' ? '导航' : '仪表侧览' })
  await fireEvent.keyDown(dialog, { key:'k', ctrlKey:true })
  await fireEvent.keyDown(window, { key:'k', metaKey:true })
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  await waitFor(() => expect(screen.getByLabelText('提问')).toHaveFocus())
  expect(location.hash).toBe('#chat/c1')
  if (sheet === 'drawer') {
    expect(layout.drawer).toBe('dash')
    expect(localStorage.getItem('ws.drawer')).toBe('dash')
  }
})
it('narrow bring-to-chat dismisses the drawer and focuses the visible chip input', async () => {
  vi.stubGlobal('matchMedia', vi.fn(() => ({ matches:true, addEventListener:vi.fn(), removeEventListener:vi.fn() })))
  layout.drawer = 'closed'; render(Home)
  await screen.findByText('最近一段对话')
  await fireEvent.click(screen.getByRole('button', { name:'行情' }))
  const dialog = await screen.findByRole('dialog', { name:'行情侧览' })
  const objectLink = await within(dialog).findByRole('link', { name:'研究 #1' })
  await fireEvent.click(within(objectLink.closest('tr')!).getByRole('button', { name:'带进对话' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  expect(await screen.findByRole('button', { name:'移除 MU · 研究 #1' })).toBeVisible()
  await waitFor(() => expect(screen.getByLabelText('提问')).toHaveFocus())
  expect(layout.drawer).toBe('market')
  expect(localStorage.getItem('ws.drawer')).toBe('market')
})

const marketOf = (init?: RequestInit) => (init?.headers as Record<string, string> | undefined)?.['X-Market']
const callsTo = (path: string) => fetcher.mock.calls.filter(([url]) => String(url) === path)
const topButton = (name: string) => within(screen.getByRole('group', { name: '市场' })).getByRole('button', { name })
it('从 #cn/today 打开时开关落在 A 股且请求带 cn；旧链接 #today 落在美股', async () => {
  location.hash = '#cn/today'; render(Home)
  await waitFor(() => expect(topButton('A 股')).toHaveAttribute('aria-pressed', 'true'))
  await waitFor(() => expect(callsTo('/api/today').length).toBeGreaterThan(0))
  expect(callsTo('/api/today').every(([, init]) => marketOf(init) === 'cn')).toBe(true)
  cleanup(); await tick(); stores.invalidateAll(); setup()
  location.hash = '#today'; render(Home)
  await waitFor(() => expect(topButton('美股')).toHaveAttribute('aria-pressed', 'true'))
  expect(activeMarket.code).toBe('us')
  await waitFor(() => expect(callsTo('/api/today').length).toBeGreaterThan(0))
  expect(callsTo('/api/today').every(([, init]) => marketOf(init) === 'us')).toBe(true)
})
it('切到 A 股：重取当前视图的数据并带 cn，hash 变成 #cn/account，抽屉不变', async () => {
  location.hash = '#account'; render(Home)
  await waitFor(() => expect(callsTo('/api/account').some(([, init]) => marketOf(init) === 'us')).toBe(true))
  await fireEvent.click(topButton('A 股'))
  await waitFor(() => expect(callsTo('/api/account').some(([, init]) => marketOf(init) === 'cn')).toBe(true))
  expect(location.hash).toBe('#cn/account')
  expect(layout.drawer).toBe('dash')
  expect(topButton('A 股')).toHaveAttribute('aria-pressed', 'true')
  expect(localStorage.getItem('ws.market')).toBe('cn')
  expect(within(screen.getByRole('navigation', { name: '快捷入口' })).getByRole('link', { name: /账户/ })).toHaveAttribute('href', '#cn/account')
})
it('切换时对话离开当前对话，正在进行的流被中止', async () => {
  const response = new Response(new ReadableStream<Uint8Array>({ start() { /* never ends */ } }))
  const original = fetcher.getMockImplementation()!
  fetcher.mockImplementation(async (url: RequestInfo | URL, init?: RequestInit) => String(url).endsWith('/messages') ? response : original(url, init))
  location.hash = '#chat/c1'; render(Home)
  await screen.findByText('最近一段对话')
  await fireEvent.input(screen.getByLabelText('提问'), { target:{ value:'继续问' } })
  await fireEvent.click(screen.getByRole('button', { name:'发送' }))
  const sent = await waitFor(() => { const call = fetcher.mock.calls.find(([url]) => String(url).endsWith('/messages')); expect(call).toBeTruthy(); return call! })
  const signal = sent[1]!.signal!
  expect(marketOf(sent[1])).toBe('us'); expect(signal.aborted).toBe(false)
  await fireEvent.click(topButton('A 股'))
  expect(signal.aborted).toBe(true)
  expect(location.hash).toBe('#cn')
})
it('带 id 的视图切换后去掉 id，也去掉 session 参数', async () => {
  location.hash = '#plans/12'; render(Home)
  await screen.findAllByRole('heading', { name:'计划与持仓', level:1 })
  await fireEvent.click(topButton('A 股'))
  expect(location.hash).toBe('#cn/plans')
  await fireEvent.click(topButton('美股'))
  expect(location.hash).toBe('#plans')
  location.hash = '#today?session=2026-11-09'; window.dispatchEvent(new Event('hashchange'))
  await fireEvent.click(topButton('A 股'))
  expect(location.hash).toBe('#cn/today')
})
it('切到 A 股后新对话链接带前缀；对话回该市场最近的一个对话', async () => {
  render(Home)
  await screen.findByText('最近一段对话')
  await fireEvent.click(topButton('A 股'))
  expect(location.hash).toBe('#cn')
  await waitFor(() => expect(callsTo('/api/chats').some(([, init]) => marketOf(init) === 'cn')).toBe(true))
  await waitFor(() => expect(callsTo('/api/chats/c1').some(([, init]) => marketOf(init) === 'cn')).toBe(true))
  await fireEvent.keyDown(window, { key:'k', metaKey:true })
  await waitFor(() => expect(location.hash).toBe('#cn/chat/c1'))
})
it('地址栏改成另一个市场的链接时跟着切换并重取数据', async () => {
  location.hash = '#account'; render(Home)
  await waitFor(() => expect(callsTo('/api/account').length).toBeGreaterThan(0))
  location.hash = '#cn/market'; window.dispatchEvent(new Event('hashchange'))
  await waitFor(() => expect(topButton('A 股')).toHaveAttribute('aria-pressed', 'true'))
  await waitFor(() => expect(callsTo('/api/market').some(([, init]) => marketOf(init) === 'cn')).toBe(true))
  expect(activeMarket.code).toBe('cn')
})
it('A 股未就绪时开关不可点；从 A 股链接打开则退回美股并回到对应链接', async () => {
  const original = fetcher.getMockImplementation()!
  fetcher.mockImplementation(async (url: RequestInfo | URL, init?: RequestInit) => String(url) === '/api/markets'
    ? json({ markets: [BUILTIN_PROFILES.us, { ...BUILTIN_PROFILES.cn, ready: false, reason: 'A 股的表还没建' }] })
    : original(url, init))
  location.hash = '#cn/plans/3'; render(Home)
  await waitFor(() => expect(topButton('美股')).toHaveAttribute('aria-pressed', 'true'))
  expect(topButton('A 股')).toBeDisabled()
  expect(location.hash).toBe('#plans')
  expect(screen.getByText('A 股的表还没建')).toBeInTheDocument()
})
it('A 股下抽屉里的链接带 cn 前缀', async () => {
  location.hash = '#cn/account'; render(Home)
  const link = await screen.findByRole('link', { name: '打开今日' })
  expect(link).toHaveAttribute('href', '#cn/today')
})
it('切换后不会拿旧市场的对话去请求新市场', async () => {
  const original = fetcher.getMockImplementation()!
  fetcher.mockImplementation(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url)
    if (path === '/api/chats' && marketOf(init) === 'cn') return json({ chats: [{ ...chat, chat_id: 'c9', title: 'A 股对话' }] })
    if (path === '/api/chats/c9') return json({ chat: { ...chat, chat_id: 'c9' }, messages: [{ seq: 1, role: 'user', content: 'A 股那边的对话', tool_refs: [] }] })
    return original(url, init)
  })
  render(Home)
  await screen.findByText('最近一段对话')
  await fireEvent.click(topButton('A 股'))
  expect(await screen.findByText('A 股那边的对话')).toBeVisible()
  expect(callsTo('/api/chats/c1').some(([, init]) => marketOf(init) === 'cn')).toBe(false)
  expect(screen.queryByText('最近一段对话')).not.toBeInTheDocument()
})

it('切到 A 股后 today 还没回来（或出错）时，顶栏与左栏不显示美股的数据', async () => {
  const original = fetcher.getMockImplementation()!
  let settle!: (response: Response) => void
  const cnToday = new Promise<Response>(resolve => { settle = resolve })
  fetcher.mockImplementation(async (url: RequestInfo | URL, init?: RequestInit) =>
    String(url) === '/api/today' && marketOf(init) === 'cn' ? cnToday.then(response => response.clone()) : original(url, init))
  location.hash = '#account'; render(Home)
  expect(await screen.findByText('数据截至 2026-11-06')).toBeVisible()
  expect(screen.getByLabelText('今日 1 项')).toBeInTheDocument()
  await fireEvent.click(topButton('A 股'))
  await waitFor(() => expect(callsTo('/api/today').some(([, init]) => marketOf(init) === 'cn')).toBe(true))
  expect(screen.queryByText('数据截至 2026-11-06')).toBeNull()
  expect(screen.queryByLabelText('今日 1 项')).toBeNull()
  expect(screen.getAllByText('还没有运行记录').some(node => node.closest('header'))).toBe(true)
  settle(json({ ...todayData, session: '2026-11-05', counts: { ...todayData.counts, actions: 3 } }))
  expect(await screen.findByText('数据截至 2026-11-05')).toBeVisible()
  expect(screen.getByLabelText('今日 3 项')).toBeInTheDocument()
})
it('A 股的 today 接口出错时一直不显示美股的数据截至', async () => {
  const original = fetcher.getMockImplementation()!
  fetcher.mockImplementation(async (url: RequestInfo | URL, init?: RequestInit) =>
    String(url) === '/api/today' && marketOf(init) === 'cn' ? json({ error: 'market_not_ready' }, 503) : original(url, init))
  location.hash = '#account'; render(Home)
  expect(await screen.findByText('数据截至 2026-11-06')).toBeVisible()
  await fireEvent.click(topButton('A 股'))
  await waitFor(() => expect(callsTo('/api/today').some(([, init]) => marketOf(init) === 'cn')).toBe(true))
  await new Promise(resolve => setTimeout(resolve, 50))
  expect(screen.queryByText('数据截至 2026-11-06')).toBeNull()
  expect(screen.queryByLabelText('今日 1 项')).toBeNull()
})
it('美股下 today 重取时顶栏照常显示（只有跨市场才先隐藏）', async () => {
  location.hash = '#account'; render(Home)
  expect(await screen.findByText('数据截至 2026-11-06')).toBeVisible()
  stores.invalidateAll()
  expect(screen.getByText('数据截至 2026-11-06')).toBeVisible()
})
it('开发画廊 #_ui 不会把 A 股切回美股', async () => {
  location.hash = '#cn/account'; render(Home)
  await waitFor(() => expect(topButton('A 股')).toHaveAttribute('aria-pressed', 'true'))
  location.hash = '#_ui'; window.dispatchEvent(new Event('hashchange'))
  await tick()
  expect(activeMarket.code).toBe('cn'); expect(topButton('A 股')).toHaveAttribute('aria-pressed', 'true')
})
it('切到 A 股的瞬间旧市场的数字不再显示（cn 的请求还没返回）', async () => {
  const original = fetcher.getMockImplementation()!
  const never = new Promise<Response>(() => {})
  const stalled = (path: string) => path === '/api/today' || path === '/api/market' || path === '/api/account' || path.startsWith('/api/plans?') || path.startsWith('/api/research?')
  fetcher.mockImplementation(async (url: RequestInfo | URL, init?: RequestInit) =>
    stalled(String(url)) && marketOf(init) === 'cn' ? never : original(url, init))
  location.hash = '#today'; render(Home)
  expect((await screen.findAllByText('AAPL')).length).toBeGreaterThan(0)
  await fireEvent.click(screen.getByRole('button', { name: '行情' }))
  expect((await screen.findAllByText(/MU/)).length).toBeGreaterThan(0)
  await fireEvent.click(topButton('A 股'))
  await waitFor(() => expect(callsTo('/api/today').some(([, init]) => marketOf(init) === 'cn')).toBe(true))
  expect(screen.queryAllByText(/AAPL/)).toHaveLength(0)
  expect(screen.queryAllByText(/MU/)).toHaveLength(0)
  expect(screen.queryByText('数据截至 2026-11-06')).toBeNull()
})
it('切到 A 股时清掉旧简称并按新市场取 /api/names；切回美股不再显示简称', async () => {
  const original = fetcher.getMockImplementation()!
  fetcher.mockImplementation(async (url: RequestInfo | URL, init?: RequestInit) =>
    String(url) === '/api/names' ? json({ names: { AAPL: '苹果简称' } }) : original(url, init))
  location.hash = '#today'; render(Home)
  await screen.findAllByText('AAPL')
  expect(callsTo('/api/names')).toHaveLength(0)
  await fireEvent.click(topButton('A 股'))
  await waitFor(() => expect(callsTo('/api/names').some(([, init]) => marketOf(init) === 'cn')).toBe(true))
  await fireEvent.click(topButton('美股'))
  await waitFor(() => expect(topButton('美股')).toHaveAttribute('aria-pressed', 'true'))
  expect(screen.queryAllByText(/苹果简称/)).toHaveLength(0)
})
it('从 A 股链接打开时也取简称', async () => {
  const original = fetcher.getMockImplementation()!
  fetcher.mockImplementation(async (url: RequestInfo | URL, init?: RequestInit) =>
    String(url) === '/api/names' ? json({ names: { '600089.SH': '特变电工' } }) : original(url, init))
  location.hash = '#cn/today'; render(Home)
  await waitFor(() => expect(callsTo('/api/names').length).toBeGreaterThan(0))
  expect(callsTo('/api/names').every(([, init]) => marketOf(init) === 'cn')).toBe(true)
})
it('切到 A 股时没挂载着的资源也清掉旧市场的数据（之后打开才不会先闪出美股的数字）', async () => {
  const original = fetcher.getMockImplementation()!
  const never = new Promise<Response>(() => {})
  fetcher.mockImplementation(async (url: RequestInfo | URL, init?: RequestInit) =>
    String(url) === '/api/market' && marketOf(init) === 'cn' ? never : original(url, init))
  location.hash = '#account'; render(Home)
  await screen.findByText('数据截至 2026-11-06')
  await stores.market.load(); expect(stores.market.data).not.toBeNull()
  await fireEvent.click(topButton('A 股'))
  expect(stores.market.data).toBeNull()
  await fireEvent.click(screen.getByRole('button', { name: '行情' }))
  await waitFor(() => expect(callsTo('/api/market').some(([, init]) => marketOf(init) === 'cn')).toBe(true))
  expect(screen.queryAllByText(/MU/)).toHaveLength(0)
})
