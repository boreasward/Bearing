import { afterEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/svelte'
import MarketSwitch from './MarketSwitch.svelte'
import { BUILTIN_PROFILES, activeMarket, loadMarkets, setMarket } from '$lib/markets.svelte'

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200 })
async function serve(markets: unknown[]) {
  vi.stubGlobal('fetch', vi.fn(async () => json({ markets })))
  await loadMarkets()
}
afterEach(async () => {
  cleanup()
  await serve([BUILTIN_PROFILES.us, BUILTIN_PROFILES.cn])
  setMarket('us'); vi.unstubAllGlobals()
})

describe('MarketSwitch', () => {
  it('两个选项，当前的 aria-pressed；未就绪的不可点并显示原因', async () => {
    const onChange = vi.fn()
    render(MarketSwitch, { onChange })
    expect(screen.getAllByRole('button').map(button => button.textContent?.trim())).toEqual(['美股', 'A 股'])
    expect(screen.getByRole('button', { name: '美股' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: 'A 股' })).toHaveAttribute('aria-pressed', 'false')
    await fireEvent.click(screen.getByRole('button', { name: 'A 股' }))
    expect(onChange).toHaveBeenCalledWith('cn')
    await fireEvent.click(screen.getByRole('button', { name: '美股' }))
    expect(onChange).toHaveBeenCalledOnce()    // 点当前市场不触发切换
  })
  it('未就绪的选项 disabled，页面里能找到原因', async () => {
    await serve([BUILTIN_PROFILES.us, { ...BUILTIN_PROFILES.cn, ready: false, reason: 'A 股的表还没建' }])
    const onChange = vi.fn()
    render(MarketSwitch, { onChange })
    const cn = screen.getByRole('button', { name: 'A 股' })
    expect(cn).toBeDisabled()
    expect(screen.getByText('A 股的表还没建')).toBeInTheDocument()
    expect(screen.getByText('A 股的表还没建').className).toContain('sr-only')
    expect(cn.closest('span[title]')).toHaveAttribute('title', 'A 股的表还没建')
    await fireEvent.click(cn)
    expect(onChange).not.toHaveBeenCalled()
  })
  it('选中项跟着当前市场走', async () => {
    render(MarketSwitch, { onChange: vi.fn() })
    setMarket('cn')
    expect(await screen.findByRole('button', { name: 'A 股' })).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: 'A 股' }).className).toContain('bg-muted')
    expect(screen.getByRole('button', { name: '美股' })).toHaveAttribute('aria-pressed', 'false')
    expect(activeMarket.code).toBe('cn')
  })
})
