import { afterEach, describe, expect, it, vi } from 'vitest'
import { del, get, patch, post, put } from './client'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })

function answer(body: unknown, status = 200) {
  const fetchMock = vi.fn(async (_path: string, _init?: RequestInit) => json(body, status))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const failure = async (pending: Promise<unknown>) => ((await pending.catch((error: unknown) => error)) as Error).message

describe('reads', () => {
  it('get parses json and never reads from the cache', async () => {
    const fetchMock = answer({ ok: true })
    expect(await get<{ ok: boolean }>('/api/status')).toEqual({ ok: true })
    expect(fetchMock).toHaveBeenCalledWith('/api/status', { headers: { Accept: 'application/json' }, cache: 'no-store' })
  })

  it('get throws only the HTTP status by default', async () => {
    answer({ error: 'boom' }, 500)
    expect(await failure(get('/api/x'))).toBe('HTTP 500')
  })

  it.each([
    [{ error: 'boom', message: 'second', detail: 'third' }, 'boom'],
    [{ error: '  ', message: 'second', detail: 'third' }, 'second'],
    [{ error: { code: 1 }, detail: 'third' }, 'third'],
    [{ other: 'x' }, 'HTTP 500'],
  ])('with errorDetails, %j gives %s', async (body, message) => {
    answer(body, 500)
    expect(await failure(get('/api/x', { errorDetails: true }))).toBe(message)
  })

  it('with errorDetails, a body that is not JSON leaves the status', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('<html>', { status: 502 })))
    expect(await failure(get('/api/x', { errorDetails: true }))).toBe('HTTP 502')
  })
})

describe('writes', () => {
  it('send the method and a json body', async () => {
    const fetchMock = answer({ ok: true })
    await post('/api/x', { a: 1 })
    await patch('/api/x', { a: 2 })
    await put('/api/x', { a: 3 })
    await del('/api/x')
    const calls = fetchMock.mock.calls
    expect(calls.map(([, init]) => init?.method)).toEqual(['POST', 'PATCH', 'PUT', 'DELETE'])
    expect(calls.map(([, init]) => init?.body)).toEqual(['{"a":1}', '{"a":2}', '{"a":3}', undefined])
    for (const [, init] of calls.slice(0, 3)) {
      expect(init?.headers).toMatchObject({ 'Content-Type': 'application/json' })
    }
  })

  const writes = [
    ['post', () => post('/api/x', {})],
    ['patch', () => patch('/api/x', {})],
    ['put', () => put('/api/x', {})],
    ['del', () => del('/api/x')],
  ] as const

  it.each(writes)('%s throws "code: detail" when the detail is text', async (_name, write) => {
    answer({ error: 'bad', detail: '原因' }, 400)
    expect(await failure(write())).toBe('bad: 原因')
  })

  it.each(writes)('%s throws only the code when the detail is an object', async (_name, write) => {
    answer({ error: 'bad', detail: { id: 3 } }, 400)
    expect(await failure(write())).toBe('bad')
  })

  it('a failed write without an error code reports the status', async () => {
    answer({}, 503)
    expect(await failure(post('/api/x', {}))).toBe('HTTP 503')
  })
})
