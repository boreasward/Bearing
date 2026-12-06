// @vitest-environment node
import { describe, expect, it } from 'vitest'
import config from '../vite.config'

describe('dev server', () => {
  it('sends /api and /healthz to the gateway', () => {
    expect(config.server?.proxy).toEqual({ '/api': 'http://127.0.0.1:8790', '/healthz': 'http://127.0.0.1:8790' })
  })
})
