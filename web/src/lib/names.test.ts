import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })
function stubFetch(routes: Record<string, unknown | (() => Response)>) {
  const fetcher = vi.fn(async (input: RequestInfo | URL, _init?: RequestInit) => {
    const route = routes[String(input)]
    if (route === undefined) return json({ error: 'not_found' }, 404)
    return typeof route === 'function' ? (route as () => Response)() : json(route)
  })
  vi.stubGlobal('fetch', fetcher)
  return fetcher
}

beforeEach(() => { localStorage.clear(); vi.resetModules(); location.hash = '' })
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals() })

describe('A 股简称', () => {
  it('cn 下有简称的代码带简称，美股与未知代码原样', async () => {
    const n = await import('./names.svelte'); const m = await import('./markets.svelte')
    stubFetch({ '/api/names': { names: { '600089.SH': '特变电工' } } }); m.setMarket('cn'); await n.loadNames()
    expect(n.tickerLabel('600089.SH')).toBe('600089.SH 特变电工'); expect(n.tickerLabel('000001.SZ')).toBe('000001.SZ')
    expect(n.names.map).toEqual({ '600089.SH': '特变电工' })
    m.setMarket('us'); expect(n.tickerLabel('600089.SH')).toBe('600089.SH')
    expect(n.tickerLabel('AAPL')).toBe('AAPL')
  })
  it('取数失败或形状不对时保持空，不抛', async () => {
    const n = await import('./names.svelte'); const m = await import('./markets.svelte'); m.setMarket('cn')
    stubFetch({ '/api/names': () => { throw new TypeError('offline') } }); await expect(n.loadNames()).resolves.toBeUndefined()
    expect(n.names.map).toEqual({})
    for (const body of [{ nope: 1 }, { names: [['600089.SH', '特变电工']] }, { names: null }, [], 'x']) {
      stubFetch({ '/api/names': body }); await n.loadNames(); expect(n.names.map).toEqual({})
    }
    stubFetch({ '/api/names': () => json({ error: 'market_not_ready' }, 503) }); await n.loadNames()
    expect(n.names.map).toEqual({}); expect(n.tickerLabel('600089.SH')).toBe('600089.SH')
  })
  it('只收字符串简称；失败的一次不清掉已取到的', async () => {
    const n = await import('./names.svelte'); const m = await import('./markets.svelte'); m.setMarket('cn')
    stubFetch({ '/api/names': { names: { '600089.SH': '特变电工', '000001.SZ': 5, '600000.SH': '' } } }); await n.loadNames()
    expect(n.names.map).toEqual({ '600089.SH': '特变电工' })
    stubFetch({ '/api/names': () => json({ error: 'boom' }, 500) }); await n.loadNames()
    expect(n.names.map).toEqual({ '600089.SH': '特变电工' })
  })
  it('请求带当前市场；美股不取', async () => {
    const n = await import('./names.svelte'); const m = await import('./markets.svelte')
    const fetcher = stubFetch({ '/api/names': { names: { '600089.SH': '特变电工' } } })
    m.setMarket('us'); await n.loadNames(); expect(fetcher).not.toHaveBeenCalled()
    m.setMarket('cn'); await n.loadNames()
    expect((fetcher.mock.calls[0][1] as RequestInit).headers).toMatchObject({ 'X-Market': 'cn' })
  })
  it('切换市场后 resetNames 清空', async () => {
    const n = await import('./names.svelte'); const m = await import('./markets.svelte'); m.setMarket('cn')
    stubFetch({ '/api/names': { names: { '600089.SH': '特变电工' } } }); await n.loadNames()
    expect(n.tickerLabel('600089.SH')).toBe('600089.SH 特变电工')
    n.resetNames(); expect(n.names.map).toEqual({}); expect(n.tickerLabel('600089.SH')).toBe('600089.SH')
  })
  it('resetNames 让还没回来的旧请求作废', async () => {
    const n = await import('./names.svelte'); const m = await import('./markets.svelte'); m.setMarket('cn')
    let release!: (r: Response) => void
    stubFetch({ '/api/names': () => new Promise<Response>(r => { release = r }) as unknown as Response })
    const loading = n.loadNames(); await Promise.resolve(); n.resetNames()
    release(json({ names: { '600089.SH': '特变电工' } })); await loading
    expect(n.names.map).toEqual({})
  })
  it('回来时市场已切走的结果不收', async () => {
    const n = await import('./names.svelte'); const m = await import('./markets.svelte'); m.setMarket('cn')
    let release!: (r: Response) => void
    stubFetch({ '/api/names': () => new Promise<Response>(r => { release = r }) as unknown as Response })
    const loading = n.loadNames(); await Promise.resolve(); m.setMarket('us')
    release(json({ names: { '600089.SH': '特变电工' } })); await loading
    expect(n.names.map).toEqual({})
  })
})
