// The cases of web/src/lib/chat/{ChatPanel,ToolCard}.test.ts, for the React panel.
import { QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { createQueryClient } from '@/api/queries'
import { ChatPage } from './ChatPage'
import { ChatStoreProvider, useChatStore } from './useChatTurn'

// how often the cards of the conversation are rendered
const cards = vi.hoisted(() => ({ renders: 0 }))
vi.mock('./ToolCard', async (original) => {
  const real = await original<typeof import('./ToolCard')>()
  return {
    ...real,
    ToolCard: (props: Parameters<typeof real.ToolCard>[0]) => {
      cards.renders += 1
      return <real.ToolCard {...props} />
    },
  }
})

afterEach(() => {
  vi.unstubAllGlobals()
  window.location.hash = ''
})

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })
const frame = (kind: string, payload: Record<string, unknown> = {}) => `event: ${kind}\ndata: ${JSON.stringify({ kind, ...payload })}\n\n`

function stream() {
  let controller!: ReadableStreamDefaultController<Uint8Array>
  const response = new Response(new ReadableStream<Uint8Array>({ start: (c) => void (controller = c) }))
  const raw = (text: string) => act(async () => controller.enqueue(new TextEncoder().encode(text)))
  return {
    response,
    raw,
    emit: (kind: string, payload: Record<string, unknown> = {}) => raw(frame(kind, payload)),
    close: () => act(async () => controller.close()),
  }
}

const detail = (patch: { chat_id?: string; read_only?: boolean; messages?: unknown[] } = {}) => ({
  chat: { chat_id: patch.chat_id ?? 'c1', title: '问题', read_only: patch.read_only ?? false },
  messages: patch.messages ?? [],
})
const answered = (content: string) => [{ seq: 1, role: 'assistant', content, tool_refs: ['call:1'], agent_session: 'chat-c1-1' }]
const market = () => ({
  session: '2026-11-04',
  label: 'neutral',
  calc_version: 'regime-v3',
  breadth: { pct_50: 0.5, pct_200: 0.5, tickers: 100 },
  etf_table: [],
  macro: {},
  spy_ret20: 0.01,
})
const call = (tool: string, result: unknown, extra: object = {}) => ({
  ref: 'call:1',
  tool,
  args: {},
  result,
  result_available: true,
  error: null,
  truncated: false,
  called_at: '2026-11-06T00:00:00Z',
  ...extra,
})

type Fetcher = (url: string, init?: RequestInit) => Response | Promise<Response> | undefined

function setup(options: { chatId?: string | null; history?: ReturnType<typeof detail>; answer?: Fetcher } = {}) {
  const s = stream()
  const requests: { method: string; url: string; body: unknown }[] = []
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    requests.push({ method: init?.method ?? 'GET', url, body: init?.body ? JSON.parse(init.body as string) : undefined })
    const own = await options.answer?.(url, init)
    if (own) return own
    if (url.endsWith('/messages')) return s.response
    if (url.includes('/calls?')) {
      const ref = new URL(url, 'http://test').searchParams.get('ref')!
      return json(call('get_market', market(), { ref }))
    }
    if (url === '/api/chats/c1') return json(options.history ?? detail())
    if (url === '/api/chats/c2') return json(detail({ chat_id: 'c2' }))
    if (url === '/api/chats') return json({ chats: [] })
    return json({})
  })
  const client = createQueryClient()
  const chatId = options.chatId === undefined ? 'c1' : options.chatId
  const page = (id: string | null) => (
    <QueryClientProvider client={client}>
      <ChatStoreProvider>
        <ChatPage chatId={id} />
      </ChatStoreProvider>
    </QueryClientProvider>
  )
  const view = render(page(chatId))
  const posted = () => requests.filter((r) => r.url.endsWith('/messages'))
  return { ...s, client, requests, posted, view, show: (id: string | null) => view.rerender(page(id)) }
}

const box = () => screen.getByRole('textbox', { name: '提问' })
const button = (name: string) => screen.getByRole('button', { name })
async function ask(text = '问题') {
  await waitFor(() => expect(box()).toBeEnabled())
  fireEvent.change(box(), { target: { value: text } })
  await act(async () => void fireEvent.click(button('发送')))
}

describe('chat panel', () => {
  it('offers a new chat when there is none, and sends a first question into one', async () => {
    const s = setup({
      chatId: null,
      answer: (url, init) =>
        url === '/api/chats' && init?.method === 'POST' ? json({ chat_id: 'c1' }) : undefined,
    })
    expect(await screen.findByRole('heading', { name: '新开对话' })).toBeInTheDocument()
    expect(button('新开对话')).toBeEnabled()
    await ask('第一句')
    await waitFor(() => expect(s.posted()).toHaveLength(1))
    expect(s.posted()[0]).toMatchObject({ url: '/api/chats/c1/messages', body: { text: '第一句' } })
    expect(window.location.hash).toBe('#chat/c1')
    await s.close()
  })

  it('starts a chat from the empty page', async () => {
    setup({ chatId: null, answer: (url, init) => (url === '/api/chats' && init?.method === 'POST' ? json({ chat_id: 'c1' }) : undefined) })
    const start = await screen.findByRole('button', { name: '新开对话' })
    await act(async () => void fireEvent.click(start))
    await waitFor(() => expect(window.location.hash).toBe('#chat/c1'))
  })

  it('keeps the question when no runtime is selected, and lets it be sent again', async () => {
    let attempts = 0
    const s = setup({
      chatId: null,
      answer: (url, init) => {
        if (url !== '/api/chats' || init?.method !== 'POST') return undefined
        return ++attempts === 1 ? json({ error: 'no_runtime_selected' }, 400) : json({ chat_id: 'c1' })
      },
    })
    await ask('失败后重试')
    await waitFor(() => expect(button('发送')).toBeEnabled())
    expect(box()).toHaveValue('失败后重试')
    await act(async () => void fireEvent.click(button('发送')))
    await waitFor(() => expect(s.posted()).toHaveLength(1))
    await s.close()
  })

  it.each([
    ['昨天市场热度', '昨天的市场热度怎么样？'],
    ['今日操作', '今天我要做什么？'],
    ['持仓怎么样', '持仓现在什么情况？'],
    ['待入场名单', '待入场的计划有哪些？'],
    ['关注名单今天', '关注名单里今天有什么信号？'],
  ])('sends the quick question %s at once', async (label, text) => {
    const s = setup()
    await waitFor(() => expect(button(label)).toBeEnabled())
    await act(async () => void fireEvent.click(button(label)))
    await waitFor(() => expect(s.posted()[0]?.body).toEqual({ text }))
    await s.close()
  })

  it('shows the call running and then its result card', async () => {
    const s = setup()
    await ask()
    await s.emit('start', { agent_session: 'chat-c1-1' })
    await s.emit('tool_start', { tool: 'get_market' })
    expect(await screen.findByRole('region', { name: '市场环境 · 调用中' })).toBeInTheDocument()
    await s.emit('tool_end', { tool: 'get_market', ref: 'call:1' })
    await s.emit('text', { text: '市场已查询。' })
    await s.emit('done')
    await s.close()
    expect(await screen.findByText(/get_market · call:1/)).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: '市场环境 · 调用中' })).toBeNull()
    expect(s.requests.some((r) => r.url === '/api/chats/c1/calls?agent_session=chat-c1-1&ref=call%3A1')).toBe(true)
  })

  it('keeps two calls of one tool apart', async () => {
    const s = setup()
    await ask()
    await s.emit('start', { agent_session: 'chat-c1-1' })
    await s.emit('tool_start', { tool: 'get_market' })
    await s.emit('tool_start', { tool: 'get_market' })
    await s.emit('tool_end', { tool: 'get_market', ref: 'call:1' })
    await s.emit('tool_end', { tool: 'get_market', ref: 'call:2' })
    await s.close()
    await screen.findByText(/get_market · call:2/)
    expect([...document.querySelectorAll('[data-call-ref]')].map((n) => n.getAttribute('data-call-ref'))).toEqual(['call:1', 'call:2'])
  })

  it('says a call without a ref cannot be traced', async () => {
    const s = setup()
    await ask()
    await s.emit('tool_start', { tool: 'get_market' })
    await s.emit('tool_end', { tool: 'get_market' })
    await s.emit('done')
    await s.close()
    expect(await screen.findByText('调用已完成，结果不可追溯')).toBeInTheDocument()
  })

  it('scrolls to and highlights the card a reference in the answer names', async () => {
    const s = setup()
    await ask()
    await s.emit('start', { agent_session: 'chat-c1-1' })
    await s.emit('tool_start', { tool: 'get_market' })
    await s.emit('tool_end', { tool: 'get_market', ref: 'call:1' })
    await s.emit('text', { text: '看 call:1 的结果' })
    await s.emit('done')
    await s.close()
    const card = document.querySelector<HTMLElement>('[data-call-ref="call:1"]')!
    const scroll = vi.fn()
    card.scrollIntoView = scroll
    fireEvent.click(await screen.findByRole('button', { name: 'call:1' }))
    expect(scroll).toHaveBeenCalledWith({ behavior: 'smooth', block: 'center' })
    expect(card).toHaveClass('ring-2')
  })

  it('asks for the results of old calls only once they are in view', async () => {
    let intersect: IntersectionObserverCallback = () => {}
    const observe = vi.fn()
    const disconnect = vi.fn()
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        constructor(callback: IntersectionObserverCallback) {
          intersect = callback
        }
        observe = observe
        disconnect = disconnect
      },
    )
    const s = setup({ history: detail({ messages: answered('先显示历史文字') }) })
    expect(await screen.findByText('先显示历史文字')).toBeInTheDocument()
    expect(observe).toHaveBeenCalledTimes(1)
    expect(s.requests.some((r) => r.url.includes('/calls?'))).toBe(false)
    await act(async () => intersect([{ isIntersecting: true } as IntersectionObserverEntry], {} as IntersectionObserver))
    expect(await screen.findByText(/get_market · call:1/)).toBeInTheDocument()
    expect(disconnect).toHaveBeenCalled()
  })

  it.each([
    [409, 'brief_running', '正在生成简报，请稍后再问'],
    [409, 'chat_running', '上一轮回答还在生成，请稍后再问'],
    [404, 'no_run', '还没有运行记录，稍后再问'],
  ])('keeps the question usable after %i %s', async (status, code, notice) => {
    setup({ answer: (url) => (url.endsWith('/messages') ? json({ error: code }, status) : undefined) })
    await ask('稍后问')
    expect(await screen.findByText(notice)).toBeInTheDocument()
    expect(box()).toBeEnabled()
    expect(box()).toHaveValue('稍后问')
    expect(screen.queryByRole('article', { name: '助手回合' })).toBeNull()
  })

  it('does not let a read-only chat be written to', async () => {
    setup({ history: detail({ read_only: true }) })
    expect(await screen.findByText('该对话在切换运行时后变为只读，可看不可写。')).toBeInTheDocument()
    expect(box()).toBeDisabled()
    expect(button('发送')).toBeDisabled()
    expect(button('今日操作')).toBeDisabled()
  })

  it('keeps the answer arriving while another chat is on screen, then cancels it', async () => {
    const s = setup()
    await ask()
    await s.emit('start', { agent_session: 'chat-c1-1' })
    await s.emit('text', { text: '第一段' })
    expect(await screen.findByText('第一段')).toBeInTheDocument()
    s.show('c2')
    await waitFor(() => expect(screen.queryByText('第一段')).toBeNull())
    await s.emit('text', { text: '第二段' })
    s.show('c1')
    expect(await screen.findByText('第一段第二段')).toBeInTheDocument()
    await act(async () => void fireEvent.click(button('取消')))
    expect(await screen.findByText('已取消')).toBeInTheDocument()
    expect(s.requests.some((r) => r.url === '/api/chats/c1/cancel')).toBe(true)
    await waitFor(() => expect(screen.queryByRole('button', { name: '取消' })).toBeNull())
    expect(s.requests.filter((r) => r.url === '/api/chats/c1')).toHaveLength(1)
  })

  it('marks the unfinished call and waits for the cancel before another send', async () => {
    let settle!: (response: Response) => void
    const cancelled = new Promise<Response>((resolve) => void (settle = resolve))
    const s = setup({ answer: (url) => (url.endsWith('/cancel') ? cancelled : undefined) })
    await ask()
    await s.emit('tool_start', { tool: 'record_trade' })
    await screen.findByRole('region', { name: '记录成交 · 调用中' })
    await act(async () => void fireEvent.click(button('取消')))
    expect(await screen.findByText('已停止等待，调用结果未确认')).toBeInTheDocument()
    fireEvent.change(box(), { target: { value: '下一轮' } })
    expect(button('发送')).toBeDisabled()
    expect(screen.queryByRole('button', { name: '重试' })).toBeNull()
    await act(async () => settle(json({ cancelled: true })))
    await waitFor(() => expect(button('发送')).toBeEnabled())
    expect(s.posted()).toHaveLength(1)
  })

  it('shows an error frame in words', async () => {
    const s = setup()
    await ask()
    await s.emit('error', { text: 'chat_read_only' })
    await s.close()
    expect(await screen.findByText('该对话已只读')).toBeInTheDocument()
    await waitFor(() => expect(screen.queryByRole('button', { name: '取消' })).toBeNull())
  })

  it('shows the chips of the question it sent', async () => {
    const s = setup({ history: detail({ messages: [{ seq: 1, role: 'user', content: '[RKLB · 计划 #12] 继续问' }] }) })
    expect(await screen.findByText('RKLB · 计划 #12')).toBeInTheDocument()
    expect(screen.getByText('继续问')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /移除/ })).toBeNull()
    await s.close()
  })
})

describe('tool card', () => {
  const card = (tool: string, result: unknown, extra: object = {}) =>
    setup({
      history: detail({ messages: answered('结果如下') }),
      answer: (url) => (url.includes('/calls?') ? json(call(tool, result, extra)) : undefined),
    })

  it('shows a successful null as an ordinary empty result', async () => {
    card('get_earnings', null)
    expect(await screen.findByText('这次查询没有返回记录')).toBeInTheDocument()
    expect(screen.queryByText('这次调用早于 v3.2.1，没有保留结果')).toBeNull()
  })

  it.each([
    ['replayed', { replay: true }, null, '重放'],
    ['preview', { write: false, preview: '确认后保存', replay: true }, null, '待确认'],
    ['written', { replay: false }, null, '已写入'],
  ])('marks a %s write', async (_, result, error, label) => {
    card('save_plan', result, { error })
    expect(await screen.findByText(label)).toBeInTheDocument()
  })

  it('gives a refused write and a reading tool no write mark', async () => {
    card('save_plan', null, { error: 'invalid_argument' })
    await screen.findByText(/save_plan · call:1/)
    for (const label of ['已写入', '重放', '待确认']) expect(screen.queryByText(label)).toBeNull()
  })

  it('opens and closes a long result', async () => {
    card('get_filings', Array.from({ length: 60 }, (_, i) => `line-${i}`))
    const more = await screen.findByRole('button', { name: '展开' })
    expect(document.body).not.toHaveTextContent('line-59')
    fireEvent.click(more)
    expect(document.body).toHaveTextContent('line-59')
    fireEvent.click(button('收起'))
    expect(document.body).not.toHaveTextContent('line-59')
  })
})

describe('R4-F1: typing and streaming', () => {
  it('does not render the earlier cards again', async () => {
    const messages = Array.from({ length: 15 }, (_, i) => ({
      seq: i + 1,
      role: 'assistant',
      content: `第 ${i + 1} 次`,
      tool_refs: ['call:1'],
      agent_session: `chat-c1-${i + 1}`,
    }))
    const s = setup({ history: detail({ messages }) })
    await waitFor(() => expect(document.querySelectorAll('[data-call-ref]')).toHaveLength(15))
    await waitFor(() => expect(box()).toBeEnabled())
    let before = cards.renders
    for (let i = 1; i <= 20; i += 1) fireEvent.change(box(), { target: { value: '字'.repeat(i) } })
    expect(cards.renders).toBe(before)

    await act(async () => void fireEvent.click(button('发送')))
    await s.emit('start', { agent_session: 'chat-c1-16' })
    before = cards.renders
    for (let i = 0; i < 20; i += 1) await s.emit('text', { text: '答' })
    expect(await screen.findByText('答'.repeat(20))).toBeInTheDocument()
    expect(cards.renders).toBe(before)
    await s.emit('done')
    await s.close()
  })
})

describe('R4-F2: a focus asked for while the box is unavailable', () => {
  /** What 「带进对话」 and Cmd/Ctrl+K do to the store. */
  let askFocus = () => {}
  function Probe() {
    askFocus = useChatStore().requestFocus
    return null
  }
  const writable = detail({ chat_id: 'c2' })
  function open(first: () => Response | Promise<Response>) {
    vi.stubGlobal('fetch', async (url: string) =>
      url === '/api/chats/c1' ? first() : url === '/api/chats/c2' ? json(writable) : json({ chats: [] }),
    )
    const client = createQueryClient()
    const page = (id: string) => (
      <QueryClientProvider client={client}>
        <ChatStoreProvider>
          <Probe />
          <ChatPage chatId={id} />
        </ChatStoreProvider>
      </QueryClientProvider>
    )
    const view = render(page('c1'))
    return (id: string) => view.rerender(page(id))
  }

  it('is forgotten when the conversation is read-only', async () => {
    const show = open(() => json(detail({ read_only: true })))
    expect(await screen.findByText('该对话在切换运行时后变为只读，可看不可写。')).toBeInTheDocument()
    act(() => askFocus())
    show('c2')
    await waitFor(() => expect(box()).toBeEnabled())
    expect(box()).not.toHaveFocus()
  })

  it('is forgotten when another conversation is opened before this one has loaded', async () => {
    const show = open(() => new Promise<Response>(() => {}))
    act(() => askFocus())
    show('c2')
    await waitFor(() => expect(box()).toBeEnabled())
    expect(box()).not.toHaveFocus()
  })

  it('is still honoured when the conversation asked for turns out writable', async () => {
    let answer!: (response: Response) => void
    open(() => new Promise<Response>((resolve) => void (answer = resolve)))
    act(() => askFocus())
    await act(async () => answer(json(detail())))
    await waitFor(() => expect(box()).toHaveFocus())
  })
})
