import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, render, screen, within } from '@testing-library/svelte'
import { tick } from 'svelte'
import WatchView from './WatchView.svelte'
import { invalidateAll } from '$lib/stores'
import { DETAIL, ITEMS, STATS } from '$lib/home/watch-fixtures'

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })

function install(options: { detail?: Response } = {}) {
  const route = vi.fn(async (input: RequestInfo | URL) => {
    const path = String(input)
    if (path === '/api/watchlist') return json({ session: '2026-11-19', cap: 30, items: ITEMS })
    if (path === '/api/signals/stats') return json({ kinds: STATS })
    if (path === '/api/watchlist/AAAA') return options.detail ?? json(DETAIL)
    if (path === '/api/watchlist/NOPE') return json({ error: 'unknown_ticker' }, 404)
    return json({})
  })
  vi.stubGlobal('fetch', route)
  return route
}

beforeEach(() => invalidateAll())
afterEach(async () => { cleanup(); await tick(); vi.unstubAllGlobals() })

describe('WatchView', () => {
  it('lists the watchlist and the signal scoring, and asks to pick a stock', async () => {
    install()
    render(WatchView)
    expect(await screen.findByRole('heading', { name: /5 \/ 30/ })).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 1, name: '关注' })).toBeInTheDocument()
    expect(await screen.findByText('出现 7 次')).toBeInTheDocument()
    expect(screen.getByText('从左边选一只股票，看它的体检。')).toBeInTheDocument()
  })

  it('opens the check-up of the stock in the route', async () => {
    const route = install()
    render(WatchView, { ticker: 'AAAA' })
    const region = await screen.findByRole('region', { name: '关键价位' })
    expect(within(region).getByText('今天收盘')).toBeInTheDocument()
    expect(route).toHaveBeenCalledWith('/api/watchlist/AAAA', expect.anything())
    expect(screen.getByRole('link', { name: 'AAAA' }).closest('tr')).toHaveAttribute('aria-current', 'true')
  })

  it('says why a stock outside the list and the holdings has no check-up', async () => {
    install()
    render(WatchView, { ticker: 'NOPE' })
    expect(await screen.findByText('这只股票不在关注名单，也没有持仓')).toBeInTheDocument()
  })
})
