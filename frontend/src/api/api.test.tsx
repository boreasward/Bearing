import { act, renderHook, waitFor } from '@testing-library/react'
import { fixture, mockApi } from '@/test/fixtures'
import { withClient } from '@/test/render'
import { errorText, loadErrorText } from './errors'
import { useTwoStepWrite } from './mutations'
import * as q from './queries'

afterEach(() => vi.unstubAllGlobals())

describe('queries', () => {
  const cases: [string, () => { isSuccess: boolean; data: unknown }, string][] = [
    ['today', () => q.useToday(), '/api/today'],
    ['plans', () => q.usePlans('holdings'), '/api/plans?group=holdings'],
    ['plan', () => q.usePlan(1), '/api/plans/1'],
    ['watchlist', () => q.useWatchlist(), '/api/watchlist'],
    ['watch', () => q.useWatch('MSFT'), '/api/watchlist/MSFT'],
    ['signal stats', () => q.useSignalStats(), '/api/signals/stats'],
    ['market', () => q.useMarket(), '/api/market'],
    ['account', () => q.useAccount(), '/api/account'],
    ['ledger', () => q.useLedger(), '/api/ledger'],
    ['retrospect', () => q.useRetrospect(null, 20), '/api/retrospect?limit=20'],
    ['backtest', () => q.useBacktest(), '/api/backtest'],
    ['backtest reference', () => q.useBacktestReference({ planId: 1 }), '/api/backtest/reference?plan_id=1'],
    ['backtest history', () => q.useBacktestHistory('T0'), '/api/backtest/history?ticker=T0'],
    ['runs', () => q.useRuns(), '/api/runs'],
    ['chats', () => q.useChats(), '/api/chats'],
    ['chat', () => q.useChat('00000000-0000-4000-8000-000000000001'), '/api/chats/00000000-0000-4000-8000-000000000001'],
    [
      'chat call',
      () => q.useToolCall('00000000-0000-4000-8000-000000000001', 'chat-00000000-0000-4000-8000-000000000001-1', 'call:1'),
      '/api/chats/00000000-0000-4000-8000-000000000001/calls?agent_session=chat-00000000-0000-4000-8000-000000000001-1&ref=call%3A1',
    ],
    ['briefs', () => q.useBriefs(), '/api/briefs?limit=30'],
    ['brief', () => q.useBrief(null), '/api/briefs/latest'],
    ['settings', () => q.useSettings(), '/api/settings'],
    ['settings options', () => q.useSettingsOptions(), '/api/settings/options'],
  ]

  it.each(cases)('%s reads its endpoint', async (_name, hook, url) => {
    const api = mockApi({
      'GET /api/briefs?limit=30': { status: 200, body: fixture('GET_briefs') },
      'GET /api/retrospect?limit=20': { status: 200, body: fixture('GET_retrospect') },
    })
    const { wrapper } = withClient()
    const { result } = renderHook(hook, { wrapper })
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(api.calls.map((c) => c.url)).toEqual([url])
    expect(result.current.data).toBeTruthy()
  })

  it('turns the error envelope into the Chinese reason of the web pages', async () => {
    mockApi({ 'GET /api/market': { status: 404, body: { error: 'no_run' } } })
    const { wrapper } = withClient()
    const { result } = renderHook(() => q.useMarket(), { wrapper })
    await waitFor(() => expect(result.current.isError).toBe(true))
    expect(loadErrorText(result.current.error)).toBe('还没有运行记录')
  })

  it('maps load and write errors', () => {
    expect(loadErrorText(new Error('invalid_argument: 周的格式不对'))).toBe('周的格式不对')
    expect(loadErrorText(new Error('unknown_ticker'))).toBe('这只股票不在关注名单，也没有持仓')
    expect(loadErrorText(new Error('HTTP 502'))).toBe('服务暂时不可用，请稍后重试')
    expect(loadErrorText(new TypeError('Failed to fetch'))).toBe('网络连接失败，请稍后重试')
    expect(errorText(new Error('oversell: 卖出超过持仓'))).toBe('卖出超过持仓')
    expect(errorText(new Error('unknown_plan'))).toBe('unknown_plan')
  })
})

describe('two-step write', () => {
  const preview = { status: 200, body: { write: false, preview: '将记录入金 100' } }
  const written = { status: 200, body: { write: true } }
  const answer = (call: { body: unknown }) => ((call.body as { confirmed?: boolean }).confirmed ? written : preview)

  it('previews with confirmed false (the server requires the key), then writes with the same request_id and refreshes', async () => {
    const api = mockApi({ 'POST /api/cash-flows': answer })
    const { client, wrapper } = withClient()
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    const { result } = renderHook(() => useTwoStepWrite('cash'), { wrapper })

    await act(() => result.current.submit('/api/cash-flows', { kind: 'deposit', amount: 100 }))
    expect(result.current.preview).toBe('将记录入金 100')
    expect(invalidate).not.toHaveBeenCalled()
    await act(() => result.current.confirm())

    const [first, second] = api.calls.map((c) => c.body as Record<string, unknown>)
    expect(first).toEqual({ kind: 'deposit', amount: 100, request_id: first.request_id, confirmed: false })
    expect(first.request_id).toMatch(/^[0-9a-f-]{36}$/)
    expect(second).toEqual({ ...first, confirmed: true })
    expect(result.current.preview).toBeNull()
    expect(invalidate.mock.calls.map(([f]) => f?.queryKey?.[0])).toEqual(expect.arrayContaining(['account', 'ledger']))
  })

  it('sends once on a double submit and on a double confirm', async () => {
    const api = mockApi({ 'POST /api/cash-flows': answer })
    const { wrapper } = withClient()
    const { result } = renderHook(() => useTwoStepWrite('cash'), { wrapper })
    await act(async () => {
      await Promise.all([result.current.submit('/api/cash-flows', { amount: 1 }), result.current.submit('/api/cash-flows', { amount: 1 })])
    })
    expect(api.calls).toHaveLength(1)
    await act(async () => {
      await Promise.all([result.current.confirm(), result.current.confirm()])
    })
    expect(api.calls).toHaveLength(2)
  })

  it('F6 没有 crypto.randomUUID 时照常发出写操作，request_id 是 UUID v4', async () => {
    const real = globalThis.crypto
    const api = mockApi({ 'POST /api/cash-flows': { status: 200, body: { write: false, preview: 'p' } } })
    vi.stubGlobal('crypto', { getRandomValues: real.getRandomValues.bind(real) })
    const { wrapper } = withClient()
    const { result } = renderHook(() => useTwoStepWrite('cash'), { wrapper })
    await act(() => result.current.submit('/api/cash-flows', { amount: 1 }))
    await act(() => result.current.submit('/api/cash-flows', { amount: 2 }))
    expect(result.current.error).toBe('')
    const ids = api.calls.map((c) => (c.body as { request_id: string }).request_id)
    expect(ids).toHaveLength(2)
    for (const id of ids) expect(id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/)
    expect(ids[0]).not.toBe(ids[1])
  })

  it('keeps the request_id of a failed write for the same input, and takes a new one for changed input', async () => {
    let fail = true
    const api = mockApi({
      'POST /api/cash-flows': (call) => {
        if (!(call.body as { confirmed?: boolean }).confirmed) return preview
        if (fail) return { status: 502, body: { error: 'upstream_unavailable' } }
        return written
      },
    })
    const { wrapper } = withClient()
    const { result } = renderHook(() => useTwoStepWrite('cash'), { wrapper })
    const id = (i: number) => (api.calls[i].body as { request_id: string }).request_id

    await act(() => result.current.submit('/api/cash-flows', { amount: 1 }))
    let ok = true
    await act(async () => {
      ok = await result.current.confirm()
    })
    expect(ok).toBe(false)
    expect(result.current.preview).toBeNull()
    expect(result.current.error).toBe('服务暂时不可用，请稍后重试')

    await act(() => result.current.submit('/api/cash-flows', { amount: 1 }))
    expect(id(2)).toBe(id(0))
    await act(() => result.current.submit('/api/cash-flows', { amount: 2 }))
    expect(id(3)).not.toBe(id(0))

    fail = false
    await act(() => result.current.confirm())
    await act(() => result.current.submit('/api/cash-flows', { amount: 2 }))
    expect(id(5)).not.toBe(id(3))
  })

  it('lists what each kind of write refreshes', () => {
    const roots = (kind: keyof typeof q.INVALIDATES) => q.INVALIDATES[kind].map((k) => k[0])
    for (const kind of ['trade', 'void'] as const) expect(roots(kind)).toEqual(expect.arrayContaining(['today', 'plans', 'account', 'ledger']))
    for (const kind of ['cash', 'reconcile'] as const) expect(roots(kind)).toEqual(expect.arrayContaining(['account', 'ledger']))
    expect(roots('planAction')).toEqual(expect.arrayContaining(['plans', 'today']))
    // the market page and panel list the holdings and pending plans
    for (const kind of ['trade', 'void', 'planAction'] as const) expect(roots(kind)).toContain('market')
    expect(roots('settings')).toContain('settings')
  })
})

describe('what a write refreshes', () => {
  const stale = (client: ReturnType<typeof withClient>['client'], keys: unknown[][]) =>
    keys.filter((queryKey) => client.getQueryState(queryKey)?.isInvalidated)

  it('F1 取消计划后复盘数据失效', () => {
    const { client } = withClient()
    client.setQueryData(['retrospect', null, 20], {})
    q.invalidateAfter(client, 'planAction')
    expect(stale(client, [['retrospect', null, 20]])).toHaveLength(1)
  })

  it('F8 保存设置只失效对话列表与当前对话', () => {
    const { client } = withClient()
    const keys = [['chats'], ['chats', 'a'], ['chats', 'b'], ['chats', 'a', 'calls', 's', 'call:1'], ['chats', 'b', 'calls', 's', 'call:1'], ['settings'], ['settings', 'options']]
    for (const queryKey of keys) client.setQueryData(queryKey, {})
    q.invalidateAfter(client, 'settings', 'a')
    expect(stale(client, keys)).toEqual([['chats'], ['chats', 'a'], ['settings'], ['settings', 'options']])
  })
})

describe('service addresses', () => {
  it('has no hardcoded research or portfolio port', () => {
    const sources = import.meta.glob('../**/*.{ts,tsx}', { query: '?raw', import: 'default', eager: true }) as Record<string, string>
    const own = Object.entries(sources).filter(([path]) => !path.includes('.test.'))
    expect(own.length).toBeGreaterThan(20)
    expect(own.filter(([, text]) => /879[23]/.test(text)).map(([path]) => path)).toEqual([])
  })
})
