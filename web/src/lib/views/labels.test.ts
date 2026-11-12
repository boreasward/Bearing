import { afterEach, describe, expect, it } from 'vitest'
import { fieldLabel } from './labels'
import { setMarket } from '$lib/markets.svelte'

afterEach(() => setMarket('us'))

describe('fieldLabel', () => {
  it('美股：SPY 与止损单原样', () => {
    expect(fieldLabel('spy_ret20', 'SPY')).toBe('SPY二十日')
    expect(fieldLabel('stop_order_status', 'SPY')).toBe('止损单状态')
    expect(fieldLabel('stop_order', 'SPY')).toBe('止损单')
    expect(fieldLabel('unknown_key', 'SPY')).toBe('unknown_key')
  })
  it('A 股：基准名跟着市场，「止损单」一律是「条件单」，「止损」不动', () => {
    setMarket('cn')
    expect(fieldLabel('spy_ret20', '沪深 300')).toBe('沪深 300二十日')
    expect(fieldLabel('benchmark_ret20', '沪深 300')).toBe('沪深 300二十日')
    expect(fieldLabel('stop_order_status', '沪深 300')).toBe('条件单状态')
    expect(fieldLabel('stop_order_quantity', '沪深 300')).toBe('条件单股数')
    expect(fieldLabel('stop_quantity_stale', '沪深 300')).toBe('条件单数量待改')
    expect(fieldLabel('stop', '沪深 300')).toBe('止损')
  })
})
