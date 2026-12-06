import { describe, expect, it } from 'vitest'
import { cn } from './utils'

describe('cn', () => {
  it('lets a later utility win over an earlier one of the same kind', () => {
    expect(cn('px-2 text-sm', false, 'px-4')).toBe('text-sm px-4')
  })

  it('knows that text-chat is a size, not a colour', () => {
    expect(cn('text-chat', 'text-foreground')).toBe('text-chat text-foreground')
    expect(cn('text-sm', 'text-chat')).toBe('text-chat')
  })
})
