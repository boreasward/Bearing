import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte'
import TomorrowCard from './TomorrowCard.svelte'
import { setMarket } from '$lib/markets.svelte'
import { loadNames, resetNames } from '$lib/names.svelte'
import type { TomorrowData } from '$lib/stores/types'

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })

const BUY = { kind: 'buy', ticker: '600089.SH', text: '买入 600089.SH 限价 28.50 300 股（计划第 2/5 天）', plan_id: 7, limit: '28.50', shares: '300' } as const
const SELL = { kind: 'sell', ticker: '000001.SZ', text: '卖出 000001.SZ 开盘卖出 400 股（原因：止损触及后未卖出）', plan_id: 3, quantity: '400' } as const
const STOP_SET = { kind: 'stop_set', ticker: '600036.SH', text: '条件单 600036.SH 新设 止损 31.20 200 股', plan_id: 9, stop: '31.20', quantity: '200' } as const
const STOP_RAISE = { kind: 'stop_raise', ticker: '601318.SH', text: '条件单 601318.SH 上调 止损 40.00 → 42.50', plan_id: 11, stop: '42.50', quantity: '100' } as const
const FULL: TomorrowData = {
  rows: [BUY, SELL, STOP_SET, STOP_RAISE],
  lines: [BUY.text, SELL.text, STOP_SET.text, STOP_RAISE.text, '没有变化的条件单：2 张'],
  unchanged_stops: 2,
}
const EMPTY: TomorrowData = { rows: [], lines: ['没有需要在开盘前处理的事项。'], unchanged_stops: 0 }

beforeEach(async () => {
  setMarket('cn')
  vi.stubGlobal('fetch', vi.fn(async () => json({ names: { '600089.SH': '特变电工', '000001.SZ': '平安银行' } })))
  await loadNames(); vi.unstubAllGlobals()
})
afterEach(() => { cleanup(); document.body.innerHTML = ''; vi.unstubAllGlobals(); resetNames(); setMarket('us') })

describe('TomorrowCard', () => {
  it('TomorrowCard 逐行显示并带简称', () => {
    render(TomorrowCard, { tomorrow: FULL })
    expect(screen.getByRole('region', { name: '明天开盘前' })).toBeInTheDocument()
    const items = screen.getAllByRole('listitem')
    expect(items).toHaveLength(4)
    expect(items[0]).toHaveTextContent('买入 600089.SH 特变电工 限价 28.50 300 股（计划第 2/5 天）')
    expect(items[1]).toHaveTextContent('卖出 000001.SZ 平安银行 开盘卖出 400 股（原因：止损触及后未卖出）')
    expect(items[2]).toHaveTextContent('条件单 600036.SH 新设 止损 31.20 200 股')
    expect(items[3]).toHaveTextContent('条件单 601318.SH 上调 止损 40.00 → 42.50')
  })
  it('没有变化的条件单那一行单独显示一次，不重复', () => {
    render(TomorrowCard, { tomorrow: FULL })
    expect(screen.getAllByText('没有变化的条件单：2 张')).toHaveLength(1)
  })
  it('没有事项时只显示一句', () => {
    render(TomorrowCard, { tomorrow: EMPTY })
    expect(screen.getByText('没有需要在开盘前处理的事项。')).toBeInTheDocument()
    expect(screen.queryAllByRole('listitem')).toHaveLength(0)
    expect(screen.queryAllByRole('button')).toHaveLength(0)
  })
  it('只有「没有变化的条件单」时也不出按钮', () => {
    render(TomorrowCard, { tomorrow: { rows: [], lines: ['没有变化的条件单：3 张'], unchanged_stops: 3 } })
    expect(screen.getByText('没有变化的条件单：3 张')).toBeInTheDocument()
    expect(screen.queryAllByRole('button')).toHaveLength(0)
  })
  it('说明按位置取：lines 里 rows 之后的才是说明，与文字是否相同无关', () => {
    // 两行文字相同：按文字去重会少显示一行说明，按位置不会
    const twin = { ...STOP_SET, plan_id: 10 }
    render(TomorrowCard, { tomorrow: { rows: [STOP_SET, twin], lines: [STOP_SET.text, twin.text, '没有变化的条件单：1 张'], unchanged_stops: 1 } })
    expect(screen.getAllByRole('listitem')).toHaveLength(2)
    expect(screen.getAllByText('没有变化的条件单：1 张')).toHaveLength(1)
    cleanup()
    // 前缀（与 rows 同序）无论写成什么都不再当说明显示；其后的每一句都显示
    render(TomorrowCard, { tomorrow: { rows: [BUY], lines: ['（前缀不按文字比较）', '没有变化的条件单：2 张', '第二句说明'], unchanged_stops: 2 } })
    expect(screen.queryByText('（前缀不按文字比较）')).toBeNull()
    expect(screen.getByText('没有变化的条件单：2 张')).toBeInTheDocument(); expect(screen.getByText('第二句说明')).toBeInTheDocument()
  })
  it('没有行时 lines 里的那一句（没有运行记录 / 日历覆盖不到）原样显示，不换成空日说明', () => {
    render(TomorrowCard, { tomorrow: { rows: [], lines: ['还没有运行记录，没有开盘前清单。'], unchanged_stops: 0 } })
    expect(screen.getByText('还没有运行记录，没有开盘前清单。')).toBeInTheDocument()
    expect(screen.queryByText('没有需要在开盘前处理的事项。')).toBeNull()
    expect(screen.queryAllByRole('button')).toHaveLength(0)
  })
  it('没有行也没有 lines 时回到空日说明', () => {
    render(TomorrowCard, { tomorrow: { rows: [], lines: [], unchanged_stops: 0 } })
    expect(screen.getByText('没有需要在开盘前处理的事项。')).toBeInTheDocument()
  })
  it('取预览期间「确认已设」按钮禁用，避免重复请求', async () => {
    let release: (value: Response) => void = () => {}
    const fetchMock = vi.fn(() => new Promise<Response>(resolve => { release = resolve }))
    vi.stubGlobal('fetch', fetchMock)
    render(TomorrowCard, { tomorrow: FULL })
    const button = within(screen.getAllByRole('listitem')[2]).getByRole('button', { name: '确认已设' })
    await fireEvent.click(button)
    await waitFor(() => expect(button).toBeDisabled())
    await fireEvent.click(button)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    release(json({ write: false, preview: '预览' }))
    await screen.findByRole('dialog')
    await waitFor(() => expect(button).not.toBeDisabled())
  })
  it('每行按种类给按钮：条件单行「确认已设」，买卖行「记成交」', () => {
    render(TomorrowCard, { tomorrow: FULL })
    const items = screen.getAllByRole('listitem')
    expect(within(items[0]).getByRole('button', { name: '记成交' })).toBeInTheDocument(); expect(within(items[0]).queryByRole('button', { name: '确认已设' })).toBeNull()
    expect(within(items[1]).getByRole('button', { name: '记成交' })).toBeInTheDocument()
    expect(within(items[2]).getByRole('button', { name: '确认已设' })).toBeInTheDocument(); expect(within(items[2]).queryByRole('button', { name: '记成交' })).toBeNull()
    expect(within(items[3]).getByRole('button', { name: '确认已设' })).toBeInTheDocument()
  })
  it('条件单行的「确认已设」先取预览再确认，请求体带 plan_id 对应路径与 price', async () => {
    const calls: { url: string; body: Record<string, unknown> }[] = []
    const onChanged = vi.fn()
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const body = JSON.parse(String(init?.body ?? '{}'))
      calls.push({ url: String(input), body })
      return body.confirmed ? json({ plan: { id: 9 }, event: { id: 5 } }) : json({ write: false, preview: '将确认 600036.SH 的条件单价位 31.20，持仓 200 股。确认后写入。' })
    }))
    render(TomorrowCard, { tomorrow: FULL, onChanged })
    await fireEvent.click(within(screen.getAllByRole('listitem')[2]).getByRole('button', { name: '确认已设' }))
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent('将确认 600036.SH 的条件单价位 31.20，持仓 200 股。确认后写入。')
    expect(calls).toHaveLength(1)
    expect(calls[0].url).toBe('/api/plans/9/stop-order'); expect(calls[0].body.confirmed).toBe(false); expect(calls[0].body.price).toBe(31.2)
    await fireEvent.click(within(dialog).getByRole('button', { name: '确认已设' }))
    await waitFor(() => expect(calls).toHaveLength(2))
    expect(calls[1].url).toBe('/api/plans/9/stop-order'); expect(calls[1].body.confirmed).toBe(true)
    expect(calls[1].body.price).toBe(31.2); expect(calls[1].body.request_id).toBe(calls[0].body.request_id)
    await waitFor(() => expect(onChanged).toHaveBeenCalledOnce())
  })
  it('上调行用 stop 的价位；取预览失败时不开对话框', async () => {
    const calls: Record<string, unknown>[] = []
    vi.stubGlobal('fetch', vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(JSON.parse(String(init?.body ?? '{}')))
      return json({ error: 'plan_not_open: 计划不在持仓中' }, 400)
    }))
    render(TomorrowCard, { tomorrow: FULL })
    await fireEvent.click(within(screen.getAllByRole('listitem')[3]).getByRole('button', { name: '确认已设' }))
    await waitFor(() => expect(calls).toHaveLength(1))
    expect(calls[0].price).toBe(42.5)
    expect(screen.queryByRole('dialog')).toBeNull()
  })
  it('买入行的「记成交」预填限价与股数', async () => {
    render(TomorrowCard, { tomorrow: FULL })
    await fireEvent.click(within(screen.getAllByRole('listitem')[0]).getByRole('button', { name: '记成交' }))
    await screen.findByRole('dialog')
    expect((screen.getByLabelText('股票') as HTMLInputElement).value).toBe('600089.SH')
    expect(screen.getByLabelText('方向')).toHaveTextContent('买入')
    expect((screen.getByLabelText('股数') as HTMLInputElement).value).toBe('300')
    expect((screen.getByLabelText('价格') as HTMLInputElement).value).toBe('28.50')
  })
  it('卖出行的「记成交」预填卖出与股数，价格留空', async () => {
    render(TomorrowCard, { tomorrow: FULL })
    await fireEvent.click(within(screen.getAllByRole('listitem')[1]).getByRole('button', { name: '记成交' }))
    await screen.findByRole('dialog')
    expect((screen.getByLabelText('股票') as HTMLInputElement).value).toBe('000001.SZ')
    expect(screen.getByLabelText('方向')).toHaveTextContent('卖出')
    expect((screen.getByLabelText('股数') as HTMLInputElement).value).toBe('400')
    expect((screen.getByLabelText('价格') as HTMLInputElement).value).toBe('')
  })
  it('记成交写入后触发 onChanged', async () => {
    const onChanged = vi.fn()
    vi.stubGlobal('fetch', vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) =>
      JSON.parse(String(init?.body ?? '{}')).confirmed ? json({ trade: { id: 1 } }) : json({ write: false, preview: '将记录成交。确认后写入。' })))
    render(TomorrowCard, { tomorrow: FULL, onChanged })
    await fireEvent.click(within(screen.getAllByRole('listitem')[0]).getByRole('button', { name: '记成交' }))
    await screen.findByRole('dialog')
    await fireEvent.click(screen.getByRole('button', { name: '提交' }))
    await fireEvent.click(await screen.findByRole('button', { name: '写入' }))
    await waitFor(() => expect(onChanged).toHaveBeenCalledOnce())
  })
})
