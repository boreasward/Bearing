import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })
function stubMarkets(markets: unknown[]) { vi.stubGlobal('fetch', vi.fn(async () => json({ markets }))) }

beforeEach(() => { localStorage.clear(); vi.resetModules(); location.hash = '' })
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals() })

describe('market state', () => {
  it('链接前缀优先，空 hash 用存的值，旧链接是美股', async () => {
    localStorage.setItem('ws.market', 'cn'); const m = await import('./markets.svelte')
    expect(m.initialMarket('#cn/plans/3')).toBe('cn'); expect(m.initialMarket('')).toBe('cn')
    expect(m.initialMarket('#')).toBe('cn')
    expect(m.initialMarket('#plans/3')).toBe('us'); expect(m.initialMarket('#us/today')).toBe('us')
  })
  it('存的值不是已知市场时用美股', async () => {
    localStorage.setItem('ws.market', 'hk'); const m = await import('./markets.svelte')
    expect(m.initialMarket('')).toBe('us')
  })
  it('模块加载时按当前链接定初值', async () => {
    location.hash = '#cn/today'
    const m = await import('./markets.svelte')
    expect(m.activeMarket.code).toBe('cn'); expect(m.marketHeaders()).toEqual({ 'X-Market': 'cn' })
    expect(document.documentElement.dataset.up).toBe('red')
  })
  it('isMarketCode 只认 us / cn', async () => {
    const m = await import('./markets.svelte')
    expect(m.isMarketCode('us')).toBe(true); expect(m.isMarketCode('cn')).toBe(true)
    expect(m.isMarketCode('hk')).toBe(false); expect(m.isMarketCode(null)).toBe(false)
  })
  it('setMarket 记到 ws.market，并切换根元素的 data-up', async () => {
    const m = await import('./markets.svelte'); m.setMarket('cn')
    expect(localStorage.getItem('ws.market')).toBe('cn'); expect(document.documentElement.dataset.up).toBe('red')
    expect(m.marketHeaders()).toEqual({ 'X-Market': 'cn' })
    expect(m.activeMarket.profile.symbol).toBe('¥')
    m.setMarket('us'); expect(document.documentElement.dataset.up).toBe('green')
  })
  it('存储不可用时仍能切换', async () => {
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('denied') })
    const m = await import('./markets.svelte'); m.setMarket('cn'); expect(m.activeMarket.code).toBe('cn')
  })
  it('loadMarkets 替换档案；取数失败保留内置；当前市场未就绪时退回美股', async () => {
    const m = await import('./markets.svelte'); m.setMarket('cn')
    stubMarkets([{ ...m.BUILTIN_PROFILES.us }, { ...m.BUILTIN_PROFILES.cn, ready: false, reason: 'A 股的表还没建' }])
    await m.loadMarkets()
    expect(m.activeMarket.code).toBe('us'); expect(m.activeMarket.profiles[1].reason).toBe('A 股的表还没建')
    vi.stubGlobal('fetch', vi.fn(async () => { throw new Error('offline') })); await m.loadMarkets()
    expect(m.activeMarket.profiles).toHaveLength(2)
  })
  it('形状不对的响应被忽略，就绪的当前市场保持不变', async () => {
    const m = await import('./markets.svelte'); m.setMarket('cn')
    stubMarkets([{ code: 'cn' }]); await m.loadMarkets()
    expect(m.activeMarket.profiles).toHaveLength(2); expect(m.activeMarket.profile.label).toBe('A 股'); expect(m.activeMarket.code).toBe('cn')
    vi.stubGlobal('fetch', vi.fn(async () => json({ nope: true }))); await m.loadMarkets()
    expect(m.activeMarket.code).toBe('cn')
    stubMarkets([{ ...m.BUILTIN_PROFILES.us }, { ...m.BUILTIN_PROFILES.cn, benchmark_label: '沪深三百' }]); await m.loadMarkets()
    expect(m.activeMarket.code).toBe('cn'); expect(m.activeMarket.profile.benchmark_label).toBe('沪深三百')
  })
  it('stopTerm 跟着市场', async () => {
    const m = await import('./markets.svelte')
    m.setMarket('cn'); expect(m.stopTerm()).toBe('条件单'); m.setMarket('us'); expect(m.stopTerm()).toBe('止损单')
  })
})

describe('withStopTerm', () => {
  it('A 股下把「止损单」换成「条件单」，美股与没有该词的文字不变', async () => {
    const m = await import('./markets.svelte')
    m.setMarket('cn')
    expect(m.withStopTerm('未确认止损单，止损单需上调')).toBe('未确认条件单，条件单需上调')
    expect(m.withStopTerm('止损已触及')).toBe('止损已触及')
    m.setMarket('us')
    expect(m.withStopTerm('未确认止损单')).toBe('未确认止损单')
  })
})
