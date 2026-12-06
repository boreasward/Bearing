// @vitest-environment node
// While web/ and frontend/ run side by side the two must look the same. Delete this file together with web/.
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf-8')
const mapping = (css: string) => css.slice(css.indexOf('@custom-variant dark'))

describe('parity with web/', () => {
  it('tokens.css is byte for byte the same file', () => {
    expect(read('./styles/tokens.css')).toBe(read('../../web/src/styles/tokens.css'))
  })

  it('app.css maps the tokens to the same utilities and base styles', () => {
    const own = mapping(read('./styles/app.css'))
    expect(own).toContain('@theme inline')
    expect(own).toBe(mapping(read('../../web/src/styles/app.css')))
  })
})
