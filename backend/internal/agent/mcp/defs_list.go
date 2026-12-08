package mcp

// The tools in the order of toolsurface/dispatch.py. The schemas are the literal JSON Python sends in tools/list;
// contracts/mcp/tool_defs.json is what the test holds this file to.

// Defs are the 32 tools.
var Defs = []Def{
	{
		Name: "get_market", Modes: both,
		Description: "读取当日市场环境：区制标签与档位、广度、SPY 20 日收益、行业 ETF 强弱表与宏观指标；每天看盘先调它。",
		Schema:      raw(`{"type": "object", "properties": {}, "required": [], "additionalProperties": false}`),
	},
	{
		Name: "get_watchlist", Modes: both,
		Description: "读取关注名单一览：每只股票（含持仓）的行业、链条位置、趋势、今天的信号或指令、离最近上下关键价位的距离与计划编号；有信号的在前，持仓其次。",
		Schema:      raw(`{"type": "object", "properties": {}, "required": [], "additionalProperties": false}`),
	},
	{
		Name: "get_checkup", Modes: both,
		Description: "读取某只股票当天的体检：趋势与理由、上下关键价位、当天的买入与持仓信号、估值、财报与行业背景；名单或持仓里的读当天存下的那一行，名单外的按日线现算（不入库）。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}}, "required": ["ticker"], "additionalProperties": false}`),
	},
	{
		Name: "get_signal_stats", Modes: both,
		Description: "读取信号计分：每种信号出现过几次，5 / 10 / 20 个交易日后的上涨次数与平均涨跌；不足 10 次标样本不足，不能当结论。",
		Schema:      raw(`{"type": "object", "properties": {}, "required": [], "additionalProperties": false}`),
	},
	{
		Name: "get_coverage", Modes: both,
		Description: "读取当日各取数族的覆盖率与缺日线清单，判断数据是否够用。",
		Schema:      raw(`{"type": "object", "properties": {}, "required": [], "additionalProperties": false}`),
	},
	{
		Name: "get_price_bars", Modes: both,
		Description: "读取某只股票到当日为止的最近 lookback 根日线（开高低收与成交量）。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}, "lookback": {"type": "integer", "default": 60}}, "required": ["ticker"], "additionalProperties": false}`),
	},
	{
		Name: "get_indicators", Modes: both,
		Description: "读取某只股票的当日指标快照（收盘、均线、相对强度等）；没有日线时报 no_bars。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}}, "required": ["ticker"], "additionalProperties": false}`),
	},
	{
		Name: "get_news", Modes: both,
		Description: "读取某只股票最近 days 天的资讯，最多 20 条，按时间倒序。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}, "days": {"type": "integer", "default": 7}}, "required": ["ticker"], "additionalProperties": false}`),
	},
	{
		Name: "get_filings", Modes: both,
		Description: "读取某只股票最近 days 天的 SEC 申报（类型、申报日、受理时间、条目），最多 20 条。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}, "days": {"type": "integer", "default": 30}}, "required": ["ticker"], "additionalProperties": false}`),
	},
	{
		Name: "get_earnings", Modes: both,
		Description: "读取某只股票下一次已知的财报日与状态；没有答案时返回 null。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}}, "required": ["ticker"], "additionalProperties": false}`),
	},
	{
		Name: "get_fundamentals", Modes: both,
		Description: "读取某只股票最近几个财季的 SEC 基本面数字（每条指标一行，最新在前），最多 40 行。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}}, "required": ["ticker"], "additionalProperties": false}`),
	},
	{
		Name: "get_positions", Modes: both,
		Description: "读取当前持仓：每只的数量、成本、最新收盘、浮动盈亏、当前止损、所处阶段（已到第几个目标位）与下一个目标位、止损单状态、已持有交易日数与下一个交易日的操作。",
		Schema:      raw(`{"type": "object", "properties": {}, "required": [], "additionalProperties": false}`),
	},
	{
		Name: "get_plans", Modes: both,
		Description: "读取计划：缺省返回全部有效计划；可按状态（pending/open/closed/expired/invalidated/cancelled，replaced 是旧计划的状态）、股票或计划编号过滤，每份带它的变化记录时间线与三个目标位、所处阶段。",
		Schema:      raw(`{"type": "object", "properties": {"status": {"type": "string"}, "ticker": {"type": "string"}, "plan_id": {"type": "integer"}}, "required": [], "additionalProperties": false}`),
	},
	{
		Name: "get_account", Modes: both,
		Description: "读取账户：现金、总资产、持仓市值、浮动与已实现盈亏、最近一次对账差额与最近平仓结果。",
		Schema:      raw(`{"type": "object", "properties": {}, "required": [], "additionalProperties": false}`),
	},
	{
		Name: "get_agenda", Modes: both,
		Description: "读取当天待办：持仓复查与当天买入信号的二次确认队列、一句话总结是否已写；会话开始时先调它，按它逐项做。",
		Schema:      raw(`{"type": "object", "properties": {}, "required": [], "additionalProperties": false}`),
	},
	{
		Name: "get_concept", Modes: both,
		Description: "读取操作手册的概念卡；不给 concept_id 时返回全部概念的目录。",
		Schema:      raw(`{"type": "object", "properties": {"concept_id": {"type": "string"}}, "required": [], "additionalProperties": false}`),
	},
	{
		Name: "compute_plan_levels", Modes: both,
		Description: "按宿主算术读出某只股票当天买入信号对应的计划：入场区间、止损、三个目标位及来源、有效期、按风险预算的股数、钱够不够（short）与警告；当天没有买入信号时报 no_signal。出计划前先调它。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}}, "required": ["ticker"], "additionalProperties": false}`),
	},
	{
		Name: "save_verdict", Modes: both,
		Description: "保存对某只股票的二次确认结论（confirm / veto / unknown），需给出理由；confirm 与 veto 要引用看过的工具调用；veto 与 unknown 把当天的买入信号记成已否决、无法判断，不出计划；对有待入场计划的股票保存 veto 会把该计划作废。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}, "verdict": {"type": "string"}, "reasons": {"type": "string"}, "counter": {"type": "string"}, "refs": {"type": "array", "items": {"type": "string"}}}, "required": ["ticker", "verdict", "reasons"], "additionalProperties": false}`),
	},
	{
		Name: "save_plan", Modes: both,
		Description: "保存某只已确认股票的交易计划；只给论点、作废条件、反证与引用，价位、三个目标位、股数与有效期全由宿主按当天买入信号算，带 levels / stop / target1–3 / shares / quantity / max_hold_sessions 一律拒绝；当天没有买入信号、该股票已有有效计划、财报在有效期内、买不起 1 股时拒绝；钱不够时照常保存并在警告里写差额。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}, "thesis": {"type": "string"}, "invalidation": {"type": "string"}, "entry_type": {"type": "string"}, "counter": {"type": "string"}, "refs": {"type": "array", "items": {"type": "string"}}}, "required": ["ticker", "thesis", "invalidation"], "additionalProperties": false}`),
	},
	{
		Name: "save_holding_review", Modes: both,
		Description: "保存一只持仓的复查结论（holds / broken / unknown），附理由与引用；论点不成立时宿主会转成下次开盘卖出。",
		Schema:      raw(`{"type": "object", "properties": {"plan_id": {"type": "integer"}, "verdict": {"type": "string"}, "reasons": {"type": "string"}, "counter": {"type": "string"}, "refs": {"type": "array", "items": {"type": "string"}}}, "required": ["plan_id", "verdict", "reasons"], "additionalProperties": false}`),
	},
	{
		Name: "save_summary", Modes: both,
		Description: "保存当天的一句话总结（1–300 字）：概括信号、计划和持仓的变化，不引入名单与持仓之外的股票。",
		Schema:      raw(`{"type": "object", "properties": {"text": {"type": "string"}}, "required": ["text"], "additionalProperties": false}`),
	},
	{
		Name: "get_backtest_reference", Modes: chatOnly,
		Description: "读取某种买入信号（kind：pullback_end / range_breakout / oversold_base）的历史回测参照（仅对话模式）：给了 ticker 按它的行业与当天的市场环境查，否则可给 regime（risk_on / neutral / risk_off）与 industry；返回用的分组层级、次数、胜率、每笔平均 R、盈亏比、比对照高多少、样本数与回测截止日；没有回测结果、信号参数已变或样本不足时写明原因。只是历史参照，不是确认或否决的理由；样本不足时不能当结论。",
		Schema:      raw(`{"type": "object", "properties": {"kind": {"type": "string"}, "ticker": {"type": "string"}, "regime": {"type": "string"}, "industry": {"type": "string"}}, "required": ["kind"], "additionalProperties": false}`),
	},
	{
		Name: "record_cash_flow", Modes: chatOnly,
		Description: "记一笔出入金：期初现金 / 入金 / 出金 / 调整（仅对话模式）；先复述，confirmed 为真才写，按 request_id 幂等；同一时间只允许一笔有效期初现金。",
		Schema:      raw(`{"type": "object", "properties": {"kind": {"type": "string"}, "amount": {"type": "number"}, "request_id": {"type": "string"}, "confirmed": {"type": "boolean"}, "effective_at": {"type": "string"}, "note": {"type": "string"}}, "required": ["kind", "amount", "request_id", "confirmed"], "additionalProperties": false}`),
	},
	{
		Name: "confirm_stop_order", Modes: chatOnly,
		Description: "确认已在券商挂上止损单（仅对话模式）：挂单价必须等于计划当前止损；确认前今日操作一直提示未确认。",
		Schema:      raw(`{"type": "object", "properties": {"plan_id": {"type": "integer"}, "price": {"type": "number"}, "request_id": {"type": "string"}, "confirmed": {"type": "boolean"}}, "required": ["plan_id", "price", "request_id", "confirmed"], "additionalProperties": false}`),
	},
	{
		Name: "raise_stop", Modes: chatOnly,
		Description: "把一只持仓的止损调高（仅对话模式）：只上调不下调，且须低于最新收盘；先复述，confirmed 为真才写。",
		Schema:      raw(`{"type": "object", "properties": {"plan_id": {"type": "integer"}, "stop": {"type": "number"}, "request_id": {"type": "string"}, "confirmed": {"type": "boolean"}}, "required": ["plan_id", "stop", "request_id", "confirmed"], "additionalProperties": false}`),
	},
	{
		Name: "cancel_plan", Modes: chatOnly,
		Description: "取消一份待入场计划（仅对话模式）；先复述，confirmed 为真才写，按 request_id 幂等。",
		Schema:      raw(`{"type": "object", "properties": {"plan_id": {"type": "integer"}, "request_id": {"type": "string"}, "confirmed": {"type": "boolean"}, "reason": {"type": "string"}}, "required": ["plan_id", "request_id", "confirmed"], "additionalProperties": false}`),
	},
	{
		Name: "void_record", Modes: chatOnly,
		Description: "作废一笔录错的成交或出入金（仅对话模式）：作废前宿主会用剩余记录重算持仓，算不通则拒绝；先复述，confirmed 为真才写。",
		Schema:      raw(`{"type": "object", "properties": {"kind": {"type": "string"}, "target_id": {"type": "integer"}, "request_id": {"type": "string"}, "confirmed": {"type": "boolean"}, "reason": {"type": "string"}}, "required": ["kind", "target_id", "request_id", "confirmed"], "additionalProperties": false}`),
	},
	{
		Name: "watchlist_add", Modes: chatOnly,
		Description: "把一只股票加进关注名单，可带行业、在供应链上的位置（chain_note）与关注理由（仅对话模式）；名单上限 30 只，满了拒绝；先复述，confirmed 为真才写。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}, "request_id": {"type": "string"}, "confirmed": {"type": "boolean"}, "thesis": {"type": "string"}, "industry": {"type": "string"}, "chain_note": {"type": "string"}}, "required": ["ticker", "request_id", "confirmed"], "additionalProperties": false}`),
	},
	{
		Name: "watchlist_remove", Modes: chatOnly,
		Description: "把一只股票移出关注名单（仅对话模式）：有持仓拒绝，有待入场计划则一并作废；先复述，confirmed 为真才写。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}, "request_id": {"type": "string"}, "confirmed": {"type": "boolean"}}, "required": ["ticker", "request_id", "confirmed"], "additionalProperties": false}`),
	},
	{
		Name: "record_equity", Modes: chatOnly,
		Description: "记录一次账户对账：报券商显示的总资产，宿主返回它与自己算出的总资产的差额（仅对话模式）；先复述，confirmed 为真才写，按 request_id 幂等。",
		Schema:      raw(`{"type": "object", "properties": {"equity": {"type": "number"}, "request_id": {"type": "string"}, "confirmed": {"type": "boolean"}, "as_of": {"type": "string"}, "note": {"type": "string"}}, "required": ["equity", "request_id", "confirmed"], "additionalProperties": false}`),
	},
	{
		Name: "record_trade", Modes: chatOnly,
		Description: "记录一笔成交（仅对话模式）：买入会关联或补录计划并返回止损单指令，卖完返回平仓结果；先复述，confirmed 为真才写，按 request_id 幂等，卖出不得超过持仓。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}, "side": {"type": "string"}, "quantity": {"type": "number"}, "price": {"type": "number"}, "executed_at": {"type": "string"}, "request_id": {"type": "string"}, "confirmed": {"type": "boolean"}, "fee": {"type": "number"}, "plan_id": {"type": "integer"}, "note": {"type": "string"}}, "required": ["ticker", "side", "quantity", "price", "executed_at", "request_id", "confirmed"], "additionalProperties": false}`),
	},
	{
		Name: "ensure_data", Modes: chatOnly,
		Description: "给名单外的股票补日线、资讯、申报、财报日与基本面五族数据（仅对话模式），返回各族覆盖率；补完后可调 get_checkup 看体检。",
		Schema:      raw(`{"type": "object", "properties": {"ticker": {"type": "string"}}, "required": ["ticker"], "additionalProperties": false}`),
	},
}
