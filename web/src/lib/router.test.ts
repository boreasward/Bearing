import { describe, it, expect } from 'vitest'
import { parseHash, hrefOf, marketOfHash, type Route } from './router'

const cases: [string, Route][] = [
  ['#', { kind: 'chat', chatId: null }],
  ['#chat/chat-123', { kind: 'chat', chatId: 'chat-123' }],
  ...(['today', 'account', 'market', 'plans', 'research', 'retrospect', 'jobs'] as const)
    .map(view => [`#${view}`, { kind: 'view', view, id: null }] as [string, Route]),
  ['#plans/12', { kind: 'view', view: 'plans', id: 12 }],
  ['#research/34', { kind: 'view', view: 'research', id: 34 }],
  ['#_ui', { kind: 'gallery' }],
]

describe('workbench routes', () => {
  it.each(cases)('parses %s and round trips', (hash, route) => {
    expect(parseHash(hash)).toEqual(route)
    expect(hrefOf(route)).toBe(hash)
    expect(parseHash(hrefOf(route))).toEqual(route)
  })
  it.each(['', '#unknown', '#account/1', '#plans/no', '#plans/-1', '#plans/0', '#plans/1/extra', '#chat/', '#chat/a/b', '#chat/%ZZ'])('falls back for %s', hash => {
    expect(parseHash(hash)).toEqual({ kind: 'chat', chatId: null })
  })
  it('preserves query compatibility and encodes chat identifiers', () => {
    expect(parseHash('#_ui?x=1')).toEqual({ kind: 'gallery' })
    const route: Route = { kind: 'chat', chatId: '对话 #1' }
    expect(parseHash(hrefOf(route))).toEqual(route)
  })
})

describe('market prefixed routes', () => {
  it.each([['#cn', { kind: 'chat', chatId: null }], ['#cn/plans/12', { kind: 'view', view: 'plans', id: 12 }], ['#cn/chat/c1', { kind: 'chat', chatId: 'c1' }]] as [string, Route][])('cn 前缀 %s 往返', (hash, route) => {
    expect(parseHash(hash)).toEqual(route); expect(marketOfHash(hash)).toBe('cn'); expect(hrefOf(route, 'cn')).toBe(hash)
  })
  it('美股与旧链接不带前缀', () => {
    expect(hrefOf({ kind: 'view', view: 'today', id: null })).toBe('#today')
    expect(hrefOf({ kind: 'view', view: 'today', id: null }, 'us')).toBe('#today')
    expect(marketOfHash('#today')).toBeNull(); expect(marketOfHash('#us/today')).toBe('us')
    expect(parseHash('#us/today')).toEqual({ kind: 'view', view: 'today', id: null })
    expect(marketOfHash('')).toBeNull(); expect(marketOfHash('#')).toBeNull(); expect(marketOfHash('#chat/cn')).toBeNull()
  })
  it('带市场的 session 参数仍能解析', () => {
    expect(parseHash('#cn/today?session=2026-11-12')).toEqual({ kind: 'view', view: 'today', id: null })
    expect(marketOfHash('#cn/today?session=2026-11-12')).toBe('cn')
    expect(marketOfHash('#cn?x=1')).toBe('cn')
  })
  it('画廊不加前缀，其余路由均可往返', () => {
    expect(hrefOf({ kind: 'gallery' }, 'cn')).toBe('#_ui')
    expect(hrefOf({ kind: 'chat', chatId: null }, 'cn')).toBe('#cn')
    expect(hrefOf({ kind: 'view', view: 'retrospect', id: null }, 'cn')).toBe('#cn/retrospect')
    expect(parseHash('#cn/chat/a/b')).toEqual({ kind: 'chat', chatId: null })
    expect(parseHash('#cn/cn/today')).toEqual({ kind: 'chat', chatId: null })
  })
})
