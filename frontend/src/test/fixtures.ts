// The contract snapshots of testdata/http as test fixtures, and a fetch stand-in that answers from them.
declare const process: {
  cwd(): string
  getBuiltinModule(id: 'node:fs'): { readFileSync(path: string, encoding: 'utf-8'): string; readdirSync(path: string): string[] }
}

const fs = process.getBuiltinModule('node:fs')
const DIR = `${process.cwd()}/../backend/testdata/http`

export type Reply = { status: number; body: unknown }
type Snapshot = Reply & { request: { method: string; path: string; query: Record<string, string> } }

const read = (file: string) => JSON.parse(fs.readFileSync(`${DIR}/${file}`, 'utf-8')) as Snapshot

/** The body of one snapshot, e.g. fixture('GET_today'). Typed by the caller; a fresh copy every time. */
export function fixture<T = unknown>(name: string): T {
  return read(`${name}.json`).body as T
}

const keyOf = (method: string, url: string) => {
  const parsed = new URL(url, 'http://test')
  parsed.searchParams.sort()
  return `${method} ${parsed.pathname}${parsed.search}`
}

function snapshots(): Map<string, Reply> {
  const table = new Map<string, Reply>()
  for (const file of fs.readdirSync(DIR)) {
    // Only the reads answer by default: the snapshots of the writes are variants of one request (see backend/testdata/README.md).
    if (!file.startsWith('GET_') || !file.endsWith('.json')) continue
    const { request, status, body } = read(file)
    const query = new URLSearchParams(request.query).toString()
    table.set(keyOf(request.method, `${request.path}${query ? `?${query}` : ''}`), { status, body })
  }
  return table
}

export type Call = { method: string; url: string; body: unknown }
type Handler = Reply | ((call: Call) => Reply | Promise<Reply>)

/**
 * Stubs global fetch. `overrides` is keyed by "METHOD /api/path?query"; everything else is answered from the
 * snapshots, and a request neither knows is recorded in `unknown` and answered 404.
 */
export function mockApi(overrides: Record<string, Handler> = {}) {
  const table = snapshots()
  const own = new Map(Object.entries(overrides).map(([key, value]) => [keyOf(...(key.split(' ') as [string, string])), value]))
  const calls: Call[] = []
  const unknown: string[] = []
  const fetcher = vi.fn(async (input: string, init?: RequestInit) => {
    const call: Call = { method: init?.method ?? 'GET', url: input, body: init?.body ? JSON.parse(init.body as string) : undefined }
    calls.push(call)
    const key = keyOf(call.method, input)
    const found = own.get(key) ?? table.get(key)
    const reply = typeof found === 'function' ? await found(call) : found
    if (!reply) unknown.push(key)
    const { status, body } = reply ?? { status: 404, body: { error: 'not_found' } }
    return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetcher)
  return { calls, unknown, urls: () => calls.map((c) => `${c.method} ${c.url}`) }
}
