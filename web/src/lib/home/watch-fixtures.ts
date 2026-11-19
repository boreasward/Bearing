import type { Checkup, PlanCardData, SignalStatRow, WatchDetail, WatchItem } from './types'

// Shapes follow tests/test_api_watchlist.py and the 接口契约 of the v3.5 plan; the numbers are made up.
const none = { above: null, below: null }

export const ITEMS: WatchItem[] = [
  {
    ticker: 'AAAA', industry: '半导体设备', chain_note: '设备龙头', thesis: '设备订单回暖', role: 'watch', status: 'ok',
    trend: 'up', trend_text: '上升', today: { kind: 'signal', text: '回调结束' },
    nearest: { above: { price: '118.60', text: '波段高点', pct: '0.0313' }, below: { price: '110.20', text: '波段低点', pct: '-0.0417' } },
    plan_id: null,
  },
  {
    ticker: 'DDDD', industry: '存储', chain_note: null, thesis: '', role: 'holding', status: 'ok',
    trend: 'up', trend_text: '上升', today: { kind: 'instruction', text: '下次开盘卖出 4 股（第 1 目标位）' },
    nearest: { above: { price: '131.40', text: '52 周高点', pct: '0.0600' }, below: null },
    plan_id: 7,
  },
  {
    ticker: 'EEEE', industry: '金融', chain_note: null, thesis: '', role: 'holding', status: 'ok',
    trend: 'flat', trend_text: '横盘', today: { kind: 'warning', text: '形态走弱' },
    nearest: { above: null, below: { price: '88.10', text: '20 日线', pct: '-0.0190' } },
    plan_id: 8,
  },
  {
    ticker: 'BBBB', industry: '航天', chain_note: null, thesis: '', role: 'watch', status: 'ok',
    trend: 'flat', trend_text: '横盘', today: { kind: 'none', text: null },
    nearest: { above: { price: '52.30', text: '缺口上沿', pct: '0.0180' }, below: null },
    plan_id: null,
  },
  {
    ticker: 'CCCC', industry: null, chain_note: null, thesis: '', role: 'watch', status: 'insufficient',
    trend: 'insufficient', trend_text: '数据不足', today: { kind: 'none', text: null },
    nearest: none, plan_id: null,
  },
]

export const CHECKUP: Checkup = {
  ticker: 'AAAA', role: 'watch', session: '2026-11-19', status: 'ok', close: '115.00', atr: '2.40',
  trend: 'up', trend_text: '上升',
  reasons: ['收盘在 50 日线上方，50 日线向上', '回调 6 天，成交量是之前上涨段的 0.6 倍'],
  levels: {
    above: [
      { price: '118.60', kind: 'swing_high', text: '波段高点', date: '2026-11-05' },
      { price: '124.90', kind: 'gap_top', text: '缺口上沿', date: '2026-10-28' },
      { price: '131.40', kind: 'high_252', text: '52 周高点', date: null },
    ],
    below: [
      { price: '112.30', kind: 'ma20', text: '20 日线', date: null },
      { price: '110.20', kind: 'swing_low', text: '波段低点', date: '2026-11-12' },
    ],
  },
  signals: [{ kind: 'pullback_end', text: '回调结束', stop: '109.60', facts: {} }],
  background: {
    pe: { status: 'ok', pe: '31.0', low: '24.1', high: '38.9', position: '0.62' },
    earnings: {
      next_date: '2026-12-08', sessions_to: 12,
      growth: [{ period: '2026Q3', revenue_yoy: '0.18', net_income_yoy: '0.24' }],
      last_gap: { date: '2026-08-20', direction: 'up', pct: '0.052' },
    },
    industry: { group: '半导体', tier: 'favorable', rs20: '0.031', rs60: '0.082' },
  },
}

export const PLAN: PlanCardData = {
  plan_id: 41, ticker: 'AAAA', status: 'pending', kind: 'planned',
  levels: { entry_low: '114.20', entry_high: '116.40', stop: '109.60', target1: '118.60', target2: '124.90', target3: '131.40' },
  target_sources: ['波段高点', '缺口上沿', '52 周高点'], stage: 0, tranche_shares: null,
  signal_kinds: ['pullback_end'], signal_kind_texts: ['回调结束'], short: false, short_amount: null,
  sell_instruction: null, sell_quantity: null,
  initial_stop: '109.60', trailing: false, shares: 12, valid_from: '2026-11-19', valid_until: '2026-11-26',
  start_session: null, next_action: null, position: null, held_sessions: null, stop_order_status: 'none',
  confirmed_stop_order: null, outcome: {}, thesis: '回调到位', created_at: '2026-11-19T22:00:00+00:00',
  ended_session: null, end_reason: null, close_above_entry: false, missing_bar: false,
  stop_quantity_stale: false, warnings: [],
}

export const STATS: SignalStatRow[] = [
  {
    kind: 'pullback_end', text: '回调结束', count: 7, sufficient: false,
    horizons: {
      '5': { n: 7, wins: 5, mean: '0.019' },
      '10': { n: 3, wins: 2, mean: '0.031' },
      '20': { n: 0, wins: 0, mean: null },
    },
  },
]

export const DETAIL: WatchDetail = { item: ITEMS[0], checkup: CHECKUP, plan: PLAN, stats: STATS }
