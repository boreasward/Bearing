import { createQueryClient } from '@/api/queries'
import { ChatStore } from './store'

afterEach(() => vi.unstubAllGlobals())

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })
const frame = (kind: string, payload: Record<string, unknown> = {}) => `event: ${kind}\ndata: ${JSON.stringify({ kind, ...payload })}\n\n`

function stream() {
  let controller!: ReadableStreamDefaultController<Uint8Array>
  const response = new Response(new ReadableStream<Uint8Array>({ start: (c) => void (controller = c) }))
  return {
    response,
    emit: (kind: string, payload: Record<string, unknown> = {}) => controller.enqueue(new TextEncoder().encode(frame(kind, payload))),
    close: () => controller.close(),
  }
}

const chat = (patch: object = {}) => ({ chat_id: 'c1', title: '问题', read_only: false, ...patch })

function setup(options: { messages?: unknown[]; post?: () => Response | Promise<Response>; call?: unknown } = {}) {
  const sse = stream()
  const requests: { method: string; url: string; body: unknown }[] = []
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    requests.push({ method: init?.method ?? 'GET', url, body: init?.body ? JSON.parse(init.body as string) : undefined })
    if (url.endsWith('/messages')) return options.post ? options.post() : sse.response
    if (url.endsWith('/cancel')) return json({ cancelled: true })
    if (url.includes('/calls?')) return json(options.call ?? { ref: 'call:1', tool: 'record_trade', result: { trade: {} }, error: null })
    if (url === '/api/chats/c1') return json({ chat: chat(), messages: options.messages ?? [] })
    return json({})
  })
  const client = createQueryClient()
  const store = new ChatStore(client)
  const turn = () => {
    const last = store.getState().conversations.c1.items.at(-1)
    if (last?.role !== 'assistant') throw new Error('no answer yet')
    return last.turn
  }
  const started = () => vi.waitFor(() => expect(store.getState().activeChatId).toBe('c1'))
  return { ...sse, store, client, requests, turn, started }
}

describe('chat store', () => {
  it('appends the text frame by frame and keeps one block for it', async () => {
    const s = setup()
    const sending = s.store.send('c1', '问题')
    await s.started()
    s.emit('start', { agent_session: 'chat-c1-1' })
    s.emit('text', { text: '第一段' })
    await vi.waitFor(() => expect(s.turn().text).toBe('第一段'))
    expect(s.turn()).toMatchObject({ finished: 'running', agentSession: 'chat-c1-1' })
    s.emit('text', { text: '第二段' })
    s.emit('done')
    s.close()
    await sending
    expect(s.turn()).toMatchObject({ text: '第一段第二段', finished: 'done', blocks: [{ kind: 'text', text: '第一段第二段' }] })
    expect(s.store.getState()).toMatchObject({ activeChatId: null, sending: false, input: '' })
  })

  it('sends the context chips in front of the question', async () => {
    const s = setup()
    s.store.addChips([{ ticker: 'RKLB', id: 12 }, { ticker: 'AAA', id: null }])
    s.store.setInput(' 继续问 ')
    const sending = s.store.send('c1')
    await s.started()
    expect(s.store.getState()).toMatchObject({ input: '', chips: [] })
    s.close()
    await sending
    expect(s.requests.find((r) => r.url.endsWith('/messages'))?.body).toEqual({ text: '[RKLB · 计划 #12] [AAA] 继续问' })
  })

  it.each([
    [409, 'brief_running', '正在生成简报，请稍后再问'],
    [409, 'chat_running', '上一轮回答还在生成，请稍后再问'],
    [409, 'chat_read_only', '该对话已只读'],
    [404, 'no_run', '还没有运行记录，稍后再问'],
  ])('keeps the draft and the chips on %i %s', async (status, code, notice) => {
    const s = setup({ post: () => json({ error: code }, status) })
    s.store.addChips([{ ticker: 'AAA', id: null }])
    s.store.setInput('稍后问')
    await s.store.send('c1')
    expect(s.store.getState()).toMatchObject({ input: '稍后问', chips: [{ ticker: 'AAA', id: null }], activeChatId: null })
    expect(s.store.getState().conversations.c1).toMatchObject({ notice, items: [], after: null })
  })

  it('marks an unfinished call as not confirmed when the turn is cancelled', async () => {
    const s = setup()
    const sending = s.store.send('c1', '记一笔')
    await s.started()
    s.emit('tool_start', { tool: 'record_trade' })
    await vi.waitFor(() => expect(s.turn().blocks).toHaveLength(1))
    await s.store.cancel()
    await sending
    expect(s.turn()).toMatchObject({ finished: 'cancelled', blocks: [{ state: 'error', error: '已停止等待，调用结果未确认' }] })
    expect(s.store.getState().conversations.c1.notice).toBe('已取消')
    expect(s.requests.some((r) => r.method === 'POST' && r.url === '/api/chats/c1/cancel')).toBe(true)
  })

  it('says the connection ended when the stream stops without an end', async () => {
    const s = setup()
    const sending = s.store.send('c1', '问题')
    await s.started()
    s.emit('tool_start', { tool: 'get_market' })
    s.close()
    await sending
    expect(s.turn()).toMatchObject({ finished: 'error', blocks: [{ state: 'error', error: '调用未完成' }] })
    expect(s.store.getState().conversations.c1.error).toBe('回答连接已结束，请重试')
  })

  it('makes the pages a write changed stale', async () => {
    const s = setup()
    const keys = [['account'], ['today'], ['plans'], ['ledger'], ['settings']]
    for (const key of keys) s.client.setQueryData(key, {})
    const sending = s.store.send('c1', '买了 MU')
    await s.started()
    s.emit('start', { agent_session: 'chat-c1-1' })
    s.emit('tool_start', { tool: 'record_trade' })
    s.emit('tool_end', { tool: 'record_trade', ref: 'call:1' })
    s.emit('done')
    s.close()
    await sending
    await vi.waitFor(() => expect(s.client.getQueryState(['account'])?.isInvalidated).toBe(true))
    for (const key of [['today'], ['plans'], ['ledger']]) expect(s.client.getQueryState(key)?.isInvalidated).toBe(true)
    expect(s.client.getQueryState(['settings'])?.isInvalidated).toBe(false)
  })

  it('leaves the pages alone when the write was only previewed', async () => {
    const s = setup({ call: { ref: 'call:1', tool: 'record_trade', result: { write: false, preview: '确认？' }, error: null } })
    s.client.setQueryData(['account'], {})
    const sending = s.store.send('c1', '买了 MU')
    await s.started()
    s.emit('start', { agent_session: 'chat-c1-1' })
    s.emit('tool_start', { tool: 'record_trade' })
    s.emit('tool_end', { tool: 'record_trade', ref: 'call:1' })
    s.emit('done')
    s.close()
    await sending
    await vi.waitFor(() => expect(s.requests.some((r) => r.url.includes('/calls?'))).toBe(true))
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(s.client.getQueryState(['account'])?.isInvalidated).toBe(false)
  })

  it('remembers where the stored history ended, so a reread does not repeat the live turn', async () => {
    const s = setup({ messages: [{ seq: 1, role: 'user', content: '旧' }, { seq: 2, role: 'assistant', content: '旧答' }] })
    const sending = s.store.send('c1', '新问题')
    await s.started()
    s.close()
    await sending
    expect(s.store.getState().conversations.c1.after).toBe(2)
  })

  it('starts a chat for a first question, once', async () => {
    const s = setup()
    const before = globalThis.fetch
    vi.stubGlobal('fetch', (url: string, init?: RequestInit) => {
      if (url === '/api/chats' && init?.method === 'POST') {
        s.requests.push({ method: 'POST', url, body: {} })
        return Promise.resolve(json({ chat_id: 'c1' }))
      }
      return before(url, init)
    })
    const first = s.store.send(null, '第一句')
    const second = s.store.send(null, '第一句')
    await s.started()
    s.close()
    await Promise.all([first, second])
    expect(s.requests.filter((r) => r.method === 'POST' && r.url === '/api/chats')).toHaveLength(1)
    expect(s.requests.filter((r) => r.url.endsWith('/messages'))).toHaveLength(1)
    expect(window.location.hash).toBe('#chat/c1')
    window.location.hash = ''
  })

  it('aborts the request when a frame cannot be handled, so the server sees the client leave (R4-F3)', async () => {
    let signal: AbortSignal | undefined
    const html = new ReadableStream<Uint8Array>({
      start: (controller) => controller.enqueue(new TextEncoder().encode('<!DOCTYPE html>\n\n<html>')), // and stays open
    })
    vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
      if (url.endsWith('/messages')) {
        signal = init?.signal ?? undefined
        return new Response(html, { status: 200 })
      }
      return url === '/api/chats/c1' ? json({ chat: chat(), messages: [] }) : json({})
    })
    const store = new ChatStore(createQueryClient())
    await store.send('c1', '问题')
    expect(store.getState().conversations.c1.error).not.toBe('')
    expect(signal?.aborted).toBe(true)
  })
})
