import type { ToolName } from './registry'
import { TOOL_LABELS } from './labels'

export type ToolWrite = 'none' | 'direct' | 'confirm'
export type ToolGroupKey = 'read' | 'plan' | 'ledger' | 'watch'

export const TOOL_GROUPS: readonly { key: ToolGroupKey; label: string }[] = [
  { key: 'read', label: '看数据' },
  { key: 'plan', label: '计划与持仓' },
  { key: 'ledger', label: '账本' },
  { key: 'watch', label: '关注与数据' },
]

export const TOOL_CATALOG: Record<ToolName, { group: ToolGroupKey; write: ToolWrite; summary: string }> = {
  get_market: { group: 'read', write: 'none', summary: '当天的市场环境：区制、广度、SPY 20 日收益、板块 ETF 强弱与宏观指标。' },
  get_watchlist: { group: 'read', write: 'none', summary: '关注名单一览：每只股票（含持仓）的行业、趋势、今天的信号或指令、离最近上下关键价位的距离与计划编号。' },
  get_checkup: { group: 'read', write: 'none', summary: '单只股票当天的体检：趋势与理由、上下关键价位、买入与持仓信号、估值、财报与行业背景。' },
  get_signal_stats: { group: 'read', write: 'none', summary: '信号计分：每种信号出现过几次，5、10、20 个交易日后的上涨次数与平均涨跌；不足 10 次标样本不足。' },
  get_backtest_reference: { group: 'read', write: 'none', summary: '一种买入信号（或某只股票当天的信号）在历史回测里的表现：样本数、胜率、每笔平均 R、盈亏比，与对照比高多少，并写明分组层级与回测截止日。' },
  get_coverage: { group: 'read', write: 'none', summary: '各类数据当天的覆盖率与缺日线的股票，用来判断数据够不够用。' },
  get_price_bars: { group: 'read', write: 'none', summary: '某只股票最近若干根日线：开高低收与成交量。' },
  get_indicators: { group: 'read', write: 'none', summary: '某只股票当天的指标：收盘、均线、相对强度等。' },
  get_news: { group: 'read', write: 'none', summary: '某只股票最近几天的新闻，最多 20 条。' },
  get_filings: { group: 'read', write: 'none', summary: '某只股票最近的 SEC 申报，最多 20 条。' },
  get_earnings: { group: 'read', write: 'none', summary: '某只股票下一次财报日。' },
  get_fundamentals: { group: 'read', write: 'none', summary: '某只股票最近几个财季的基本面数字。' },
  get_positions: { group: 'read', write: 'none', summary: '当前持仓：数量、成本、浮动盈亏、止损、已到第几个目标位与下一个交易日的操作。' },
  get_plans: { group: 'read', write: 'none', summary: '交易计划及其变化记录，可按状态、股票或编号筛选。' },
  get_account: { group: 'read', write: 'none', summary: '账户：现金、总资产、盈亏、最近一次对账差额与最近平仓结果。' },
  get_agenda: { group: 'read', write: 'none', summary: '当天待办：要复查的持仓、待二次确认的买入信号，以及一句话总结是否已写。' },
  get_concept: { group: 'read', write: 'none', summary: '操作手册里的概念卡；不指定时给出目录。' },
  compute_plan_levels: { group: 'plan', write: 'none', summary: '按规则算一只股票当天买入信号对应的入场区、止损、三个目标位、有效期、股数与钱够不够；只计算，不保存。' },
  save_verdict: { group: 'plan', write: 'direct', summary: '保存对一只股票当天买入信号的二次确认结论（确认 / 否决 / 无法判断）；否决会作废它的待入场计划。' },
  save_plan: { group: 'plan', write: 'direct', summary: '给已确认的买入信号保存交易计划；价位、目标位与股数都由系统计算。' },
  cancel_plan: { group: 'plan', write: 'confirm', summary: '取消一份待入场计划。' },
  save_holding_review: { group: 'plan', write: 'direct', summary: '保存一只持仓的复查结论；论点不成立时转成下次开盘卖出。' },
  raise_stop: { group: 'plan', write: 'confirm', summary: '把一只持仓的止损调高；只上调不下调。' },
  confirm_stop_order: { group: 'plan', write: 'confirm', summary: '确认你已在券商挂好止损单。' },
  save_summary: { group: 'plan', write: 'direct', summary: '保存当天简报的一句话总结。' },
  record_trade: { group: 'ledger', write: 'confirm', summary: '记一笔成交；买入会关联计划并给出止损单指令，卖完给出平仓结果。' },
  record_cash_flow: { group: 'ledger', write: 'confirm', summary: '记一笔出入金：期初、入金、出金或调整。' },
  record_equity: { group: 'ledger', write: 'confirm', summary: '记一次对账：填券商显示的总资产，返回与系统算出的差额。' },
  void_record: { group: 'ledger', write: 'confirm', summary: '作废一笔录错的成交或出入金。' },
  watchlist_add: { group: 'watch', write: 'confirm', summary: '把一只股票加进关注名单，可记下行业、供应链位置与关注理由；名单上限 30 只。' },
  watchlist_remove: { group: 'watch', write: 'confirm', summary: '把一只股票移出关注名单；有持仓不能移出。' },
  ensure_data: { group: 'watch', write: 'direct', summary: '给名单外的股票补齐日线、新闻、申报、财报日与基本面数据。' },
}

export function toolsByGroup() {
  return TOOL_GROUPS.map(({ key, label }) => ({
    key,
    label,
    tools: (Object.entries(TOOL_CATALOG) as [ToolName, (typeof TOOL_CATALOG)[ToolName]][])
      .filter(([, tool]) => tool.group === key)
      .map(([name, tool]) => ({ name, label: TOOL_LABELS[name], write: tool.write, summary: tool.summary })),
  }))
}
