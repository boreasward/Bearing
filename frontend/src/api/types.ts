// The shapes of the /api responses (contracts/http holds a sample of each). Field names are the wire names; money,
// prices and quantities arrive as strings (serialized Decimal) and are shown as they come.

// GET /api/today（金额与数量按真实 JSON 是字符串，见下面的 TodayData）
export interface TodayAction {
  plan_id: number
  ticker: string
  kind: string
  text: string
  stop: string | null
  quantity: number
  reason: string | null
  /** v3.5：目标位卖出行的本次卖出股数（字符串）；其余行为 null */
  sell_quantity: string | null
  /** v3.3：止损单数量需要改（文案已在 text 里），仍走「确认已挂单」 */
  stale_quantity: boolean
}

/** v3.3 账户仓位占比（today.account.exposure、GET /api/account）：pct 与 room 没有资金或运行记录时为 null，cap 总有。
 * pct / cap 是比例字符串（"0.5493"、"0.6"），页面自己乘 100 显示。 */
export interface Exposure {
  pct: string | null
  cap: string
  room: string | null
  incomplete: boolean
}

export interface AccountRow {
  cash: string
  equity: string
  unrealized_pnl: string
  realized_pnl: string
  cash_negative: boolean
  notes: string[]
  exposure?: Exposure
}

/** v3.5：GET /api/today 的 signals——当天的买入信号，一只股票一行。outcome 为 null 表示 agent 还没处理。 */
export interface TodaySignal {
  ticker: string
  kinds: string[]
  kind_texts: string[]
  close: string
  stop: string | null
  outcome: string | null
  outcome_text: string | null
  reason: string | null
  plan_id: number | null
}

export interface Today {
  session: string | null
  cutoff_at: string
  actions: TodayAction[]
  signals: TodaySignal[]
  account: AccountRow
}

// GET /api/briefs, /api/briefs/latest, /api/briefs/{session}
export interface BriefListItem {
  session: string
  status: string
  pushed: boolean
}

export interface BriefSection { key: string; title: string; markdown: string }
export type BriefMarket = Omit<MarketData, 'watch'>

export interface Brief {
  session: string
  status: string
  markdown: string | null
  sections?: BriefSection[]
  lead?: string | null
  footer?: string | null
  market?: BriefMarket | null
  error: string | null
  runtime: string | null
  provider: string | null
  model: string | null
  usage: Record<string, unknown>
  elapsed_seconds: number | null
  unfinished: boolean
}

// GET /api/plans, /api/plans/{id}
export interface PlanLevels {
  entry_low: string | null
  entry_high: string | null
  stop: string | null
  target1: string | null
  /** v3.5：第二、第三目标位；旧计划可能还没有 */
  target2?: string | null
  target3?: string | null
}

export interface PlanPosition {
  quantity: number
  avg_cost: string
  last_close: string | null
  unrealized_pnl: string | null
  unrealized_pct: string | null
}

export type NextActionKind = 'stop_hit_unresolved' | 'sell_next_open' | 'target_sell' | 'unchecked' | 'stop_order' | 'hold'

export interface NextAction {
  kind: NextActionKind
  text: string
  stop: string | null
  reason: string | null
  /** target_sell 才有：本次开盘卖出的股数（字符串） */
  sell_quantity?: string | null
}

export interface CloseOutcome {
  realized_pnl?: string | null
  realized_pct?: string | null
  r_multiple?: string | null
  r_text?: string | null
  exit_reason?: string | null
  stop_delay_sessions?: number | null
  entry_in_zone?: boolean | null
}

interface PlanCardBase {
  plan_id: number
  ticker: string
  status: string
  kind: string
  levels: PlanLevels
  initial_stop: string | null
  trailing: boolean
  shares: number | null
  valid_from: string | null
  valid_until: string | null
  start_session: string | null
  next_action: NextAction | null
  position: PlanPosition | null
  held_sessions: number | null
  stop_order_status: string
  confirmed_stop_order: string | null
  outcome: CloseOutcome
  thesis: string | null
  created_at: string
  ended_session: string | null
  end_reason: string | null
  /** pending plans whose latest close is above the entry zone (spec §6.3 第 4 条) */
  close_above_entry: boolean
  /** pending plans whose session bar is missing — renders 「缺日线，未复查」 (spec §6.3 末段) */
  missing_bar: boolean
  /** v3.5：三个目标位各自的来源文字（长度 3；旧计划为 null） */
  target_sources: string[] | null
  /** v3.5：已到第几个目标位（0–3） */
  stage: number
  /** v3.5：每一档卖出的股数（第一次到目标位那天实际持有股数的三分之一；之前为 null） */
  tranche_shares: number | null
  /** v3.5：这份计划出自哪些买入信号（键与中文，一一对应；旧计划为空） */
  signal_kinds: string[]
  signal_kind_texts: string[]
  /** v3.5：按风险预算的股数买不起时为真，short_amount 是差额（字符串） */
  short: boolean
  short_amount: string | null
  /** v3.5：持仓上还没执行的卖出指令（target / trend_broken / thesis_broken …）与本次卖出股数 */
  sell_instruction: string | null
  sell_quantity: string | null
  /** v3.3：止损单数量需要改 */
  stop_quantity_stale: boolean
  /** 计划的警示码或文字，如 `no_room`、`钱不够，差 1234.50 美元` */
  warnings: string[]
}

export interface PlanEvent {
  session: string | null
  event: string
  reason: string | null
  before: Record<string, unknown>
  after: Record<string, unknown>
  source: string
  created_at: string
}

export interface PlanDetail extends PlanCardData {
  events: PlanEvent[]
}

// GET /api/chats, /api/chats/{id}
export interface ChatRow {
  chat_id: string
  title: string
  runtime: string
  provider: string
  model: string
  read_only: boolean
  created_at: string
}

export interface ChatMessage {
  seq: number
  role: string
  content: string
  status: string | null
  session: string | null
  tool_refs: string[] | null
  usage: Record<string, unknown> | null
  created_at: string
}

// GET/PUT /api/settings, GET /api/settings/options
export interface Settings {
  runtime: string | null
  provider: string | null
  model: string | null
}

export interface SettingsOptions {
  runtimes: string[]
  providers: string[]
  models: Record<string, string[]>
}

// The write endpoints answer `{write: false, preview}` before confirmation (A18).
export interface WritePreview {
  write: boolean
  preview?: string
}

// SSE payload of POST /api/chats/{id}/messages — one RuntimeEvent per frame.
export interface RuntimeEventPayload {
  kind: 'text' | 'tool_start' | 'tool_end' | 'usage' | 'done' | 'error' | 'cancelled'
  text?: string
  tool?: string
  ref?: string
  usage?: { input?: number; output?: number; total?: number }
}

// GET /api/retrospect?limit=20&week=…（facts.retrospect.retrospect_view 的输出；日期 ISO 字符串、
// Decimal 全部序列化成字符串，统计值不做浮点运算）。
export interface RetroTagRow {
  code: string
  text: string
  sessions: number | null
}

export interface Hypothetical {
  status: string | null
  reason: string | null
  fill_session: string | null
  fill_price: string | null
  exit_session: string | null
  exit_price: string | null
  exit_reason: string | null
  sessions_held: number | null
  r_multiple: string | null
}

export interface RetroRecord {
  plan_id: number
  ticker: string
  status: string
  kind: string
  origin_kind: string
  session: string
  ended_session: string | null
  end_reason: string | null
  planned: {
    entry_low: string | null
    entry_high: string | null
    initial_stop: string | null
    target1: string | null
    target2?: string | null
    target3?: string | null
    valid_from: string | null
    valid_until: string | null
    shares: number | null
  }
  actual: {
    // quantity 是 NUMERIC 字符串，后端已去尾零（core.texts.quantity_value，M2）
    first_buy: { price: string; session: string; quantity: string } | null
    last_sell: { price: string; session: string } | null
    quantity: string
  }
  outcome: CloseOutcome
  r_multiple: string | null
  r_text: string | null
  tags: RetroTagRow[]
  followed: boolean
  hypothetical: Hypothetical | null
  groups: { signal_kinds: string[]; industry: string | null }
}

export interface WeeklySummary {
  week_start: string
  week_end: string
  ended: number
  followed: number
  deviated: number
  tag_counts: Record<string, number>
  // 每行带 plan_id：同一周同一股票可以有两份已结束的计划（取消后重建），行键不能用 ticker（F3）
  closed: { plan_id: number; ticker: string; r_multiple: string | null; exit_reason: string | null; tags: string[] }[]
  total_r: string
  not_bought: { plan_id: number; ticker: string; end_reason: string | null; hypothetical: Hypothetical | null }[]
  equity_start: string | null
  equity_end: string | null
  realized_pnl: string
  /** v3.5：本周的买入与持仓信号：每种出现几次、其中出了计划几次 */
  signals: { total: number; kinds: { kind: string; text: string; count: number; planned: number }[] }
}

// 样本不足的组胜率 / 平均 R / R 合计为 null，insufficient 为真（spec §5.5）。
export interface RuleStatRow {
  group: string
  sample: number
  win_rate: string | null
  avg_r: string | null
  total_r: string | null
  insufficient: boolean
}

export type RuleKey = 'signal_kinds' | 'industry'

export interface Retrospect {
  records: RetroRecord[]
  weekly: WeeklySummary
  rules: { realized: Record<RuleKey, RuleStatRow[]>; hypothetical: Record<RuleKey, RuleStatRow[]> }
  empty: boolean
  min_sample: number
  note: string
}

// GET /api/watchlist、/api/watchlist/{ticker}、/api/signals/stats（v3.5 接口契约）。价位与比例是字符串；
// 趋势、信号、价位类型的中文一律取接口的 *_text 字段，前端不另存一份映射。
export type WatchTodayKind = 'signal' | 'instruction' | 'warning' | 'none'
export type CheckupStatus = 'ok' | 'no_bar' | 'insufficient'

export interface WatchNearestLevel {
  price: string
  text: string
  /** 相对收盘的带符号比例（四位小数，下方为负） */
  pct: string | null
}

export interface WatchItem {
  ticker: string
  industry: string | null
  chain_note: string | null
  thesis: string | null
  role: 'watch' | 'holding'
  status: CheckupStatus
  trend: string
  trend_text: string
  today: { kind: WatchTodayKind; text: string | null }
  nearest: { above: WatchNearestLevel | null; below: WatchNearestLevel | null }
  plan_id: number | null
}

export interface WatchlistData {
  session: string
  cap: number
  items: WatchItem[]
}

export interface CheckupLevel {
  price: string
  kind: string
  text: string
  date: string | null
}

export interface CheckupSignal {
  kind: string
  text: string
  stop: string | null
  facts: Record<string, unknown>
}

export interface CheckupBackground {
  pe: { status: 'ok' | 'loss' | 'no_data'; pe: string | null; low: string | null; high: string | null; position: string | null }
  earnings: {
    next_date: string | null
    sessions_to: number | null
    growth: { period: string; revenue_yoy: string | null; net_income_yoy: string | null }[]
    last_gap: { date: string; direction: 'up' | 'down'; pct: string } | null
  }
  industry: { group: string | null; tier: string; rs20: string | null; rs60: string | null }
}

export interface Checkup {
  ticker: string
  role: 'watch' | 'holding'
  session: string
  status: CheckupStatus
  close: string | null
  atr: string | null
  trend: string
  trend_text: string
  reasons: string[]
  levels: { above: CheckupLevel[]; below: CheckupLevel[] }
  signals: CheckupSignal[]
  background: CheckupBackground
}

export interface SignalHorizon {
  n: number
  wins: number
  /** 平均涨跌（比例字符串）；还没有计分时为 null */
  mean: string | null
}

export interface SignalStatRow {
  kind: string
  text: string
  count: number
  sufficient: boolean
  horizons: Record<string, SignalHorizon>
}

export interface SignalStatsData {
  kinds: SignalStatRow[]
}

export interface WatchDetail {
  item: WatchItem
  checkup: Checkup
  plan: PlanCardData | null
  stats: SignalStatRow[]
}

// GET /api/backtest、/api/backtest/reference、/api/backtest/history（v3.6 plan「接口契约」）。比例、价位、R 是字符串，
// 次数与天数是整数，没有值是 null；中文一律取接口给的 *_text / note，前端只写「回测已超过 90 天，建议重跑」这一句。
export type BacktestStatus = 'ok' | 'no_run' | 'stale_params' | 'insufficient'

export interface BacktestRunRef {
  id: number
  /** 回测截止日（最后一个有信号的交易日） */
  through: string
  /** 回测截止日距今超过 90 个自然日 */
  stale: boolean
}

/** 一组的汇总；win_rate 等在没有可算的交易时是 null，页面写「—」。 */
export interface BacktestStats {
  signals: number
  /** 已结束的成交笔数：样本门槛比的是它 */
  filled: number
  fill_rate: string | null
  tickers: number
  months: number
  win_rate: string | null
  avg_r: string | null
  median_r: string | null
  q1_r: string | null
  q3_r: string | null
  payoff: string | null
  max_losing_streak: number | null
  hold_median: number | null
  hold_q1: number | null
  hold_q3: number | null
  exits: Record<string, string | null>
  targets: Record<string, string | null>
  ret: Record<string, string | null>
}

export interface BacktestControl {
  level_text: string
  filled: number
  avg_r: string | null
  ret20: string | null
  edge_r: string | null
  edge_ret20: string | null
}

export interface BacktestReference {
  status: BacktestStatus
  note: string | null
  run: BacktestRunRef | null
  kind: string | null
  kind_text: string | null
  level: string | null
  level_text: string | null
  optimistic: boolean
  stats: BacktestStats | null
  control: BacktestControl | null
  others: { kind: string; kind_text: string; level: string | null; level_text: string | null; signals: number; avg_r: string | null }[]
}

export interface BacktestHistoryRow {
  session: string
  kinds_text: string[]
  status: string
  status_text: string
  r_net: string | null
  sessions_held: number | null
  exit_reason_text: string | null
}

export interface BacktestHistory {
  status: BacktestStatus
  note: string | null
  run: BacktestRunRef | null
  total: number
  rows: BacktestHistoryRow[]
}

export interface BacktestRunInfo extends BacktestRunRef {
  start: string
  pool_as_of: string
  pool_size: number
  failed: string[]
  /** 重放出错的股票（只有代码，原因留在运行报告里） */
  errors: string[]
  /** 纳指 100 成分股里没有日线、没进市场环境与行业强弱的 */
  market_missing: string[]
  /** 日线比大多数股票旧、按手头已有的日线重放的 */
  behind: string[]
  finished_at: string
  counts: { signals: number; controls: number; unfinished: number }
  params: Record<string, unknown>
}

/** 实盘信号计分（get_signal_stats）：n 是各期已计分的次数，sufficient 是按实盘自己的样本规则够不够给数字。 */
export interface BacktestLive {
  count: number
  ret: Record<string, string | null>
  n: Record<string, number>
  sufficient: Record<string, boolean>
}

export interface BacktestKindRow {
  kind: string
  kind_text: string
  optimistic: boolean
  stats: BacktestStats | null
  control: BacktestControl | null
  live: BacktestLive
}

export interface BacktestPage {
  status: BacktestStatus
  note: string | null
  run: BacktestRunInfo | null
  notes: string[]
  by_kind: BacktestKindRow[]
  by_kind_regime: { kind: string; regime: string; level_text: string; stats: BacktestStats | null }[]
  by_kind_industry: { kind: string; industry: string; level_text: string; stats: BacktestStats | null }[]
  by_year: { year: number; kind: string; signals: number; filled: number; avg_r: string | null }[]
}

// Page-level resources
export interface TodayCounts { actions: number; holdings: number; pending: number; signals: number }
export interface TodayData {
  session: string | null
  cutoff_at: string
  actions: (Omit<TodayAction, 'quantity'> & { quantity: string })[]
  signals: TodaySignal[]
  counts: TodayCounts
  account: Omit<AccountRow, 'cash' | 'equity'> & { cash: string | null; equity: string | null }
}
export interface ChatListItem {
  chat_id: string
  title: string
  created_at: string
  last_message_at: string
  read_only: boolean
  model: string
}
export interface WatchRow {
  ticker: string
  last_close: string | null
  prev_close: string | null
  change_pct: string | null
  source: 'holding' | 'pending'
  plan_id: number | null
}
export interface MarketData {
  session: string
  calc_version: string | null
  label: string
  regime_tier: string
  breadth: {
    tickers: number; eligible_50: number; eligible_200: number; eligible_52w: number
    above_50: number; above_200: number; pct_50: number | null; pct_200: number | null
    new_highs: number; new_lows: number
  }
  spy_ret20: number | null
  etf_table: { etf: string; ret20: number | null; rs20: number | null; rs60: number | null; state: string | null }[]
  macro: Record<string, { value: number; obs_date: string; change: number | null; change_from: string | null } | null>
  watch: WatchRow[]
}
export interface RunsData {
  schedule: { weekdays: number[]; hour: number; minute: number; tz: string; next_at: string }
  runs: {
    session: string; trigger: string; status: string; error: string | null
    started_at: string; finished_at: string | null
    brief: {
      status: string; error: string | null; unfinished: boolean
      runtime: string | null; provider: string | null; model: string | null
      usage: Record<string, unknown>; elapsed_seconds: number | null
      pushed_final_at: string | null; pushed_error_at: string | null
      weekly: { present: boolean; pushed_at: string | null }
    } | null
  }[]
}
export interface VoidInfo { voided_by: number | null; void_reason: string | null }
export interface CashFlowRow extends VoidInfo {
  id: number; kind: string; amount: string; effective_at: string; note: string | null
}
export interface EquityRow { id: number; as_of: string; equity: string; note: string | null }
export interface LedgerData {
  trades: (VoidInfo & {
    id: number; ticker: string; side: string; quantity: string; price: string; fee: string
    executed_at: string; plan_id: number | null; note: string | null; request_id: string
  })[]
  cash_flows: CashFlowRow[]
  equity: EquityRow[]
  voids: { id: number; kind: string; target_id: number; reason: string; created_at: string }[]
}
export interface AccountData {
  ledger: {
    opening: (Omit<CashFlowRow, keyof VoidInfo> & { request_id: string; created_at: string; voided_at: string | null }) | null
    cash: string | null; equity: string | null; market_value: string; realized_pnl: string
    cash_negative: boolean; notes: string[]
    positions: { ticker: string; quantity: string; avg_cost: string; last_close: string | null
      market_value: string | null; unrealized_pnl: string | null; unrealized_pct: string | null }[]
  }
  latest_equity: EquityRow | null
  reconciliation: { as_of: string; reported: string; computed: string | null; difference: string | null } | null
  recent_outcomes: { plan_id: number; ticker: string; ended_session: string | null; outcome: Record<string, unknown> }[]
  sizing_snapshot: { id: number | null; as_of: string; equity: string; source: string } | null
}
export type JsonValue = null | boolean | number | string | JsonValue[] | { [key: string]: JsonValue }
export interface CallData {
  ref: string; tool: string; args: Record<string, JsonValue>; result: JsonValue
  error: string | null; called_at: string; truncated: boolean; result_available?: boolean
}
// Quantity is serialized as a string by the API; convert explicitly where a number is needed.
export interface PlanCardData extends Omit<PlanCardBase, 'position'> {
  position: (Omit<PlanPosition, 'quantity'> & { quantity: string }) | null
}
export interface PlansData { plans: PlanCardData[] }
export interface ChatsData { chats: ChatListItem[] }
export type RetrospectData = Retrospect
