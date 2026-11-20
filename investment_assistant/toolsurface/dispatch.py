"""Tool registry and call dispatch: schema checks, error envelopes, one v3_tool_calls row per call."""

from __future__ import annotations

import hashlib
import json
from collections.abc import Callable
from dataclasses import dataclass
from typing import Any

import investment_assistant.core.tx as core_tx
from investment_assistant.core.tx import _jsonable
from investment_assistant.facts import repo as facts_repo
from investment_assistant.toolsurface import chat as chat_tools
from investment_assistant.toolsurface import ledger as ledger_tools
from investment_assistant.toolsurface import planning, reads
from investment_assistant.toolsurface import plans as plan_tools
from investment_assistant.toolsurface import watchlist as watchlist_tools
from investment_assistant.toolsurface.env import ToolEnv

BOTH = ("brief", "chat")
CHAT_ONLY = ("chat",)
RECORD_FAILURE_REF = "call:0"  # 调用记录写不进去时的 ref；seq 从 1 起，永不相撞

_STRING = {"type": "string"}
_STRINGS = {"type": "array", "items": {"type": "string"}}


def _schema(properties: dict, required: tuple[str, ...] = ()) -> dict:
    return {"type": "object", "properties": properties, "required": list(required), "additionalProperties": False}


@dataclass(frozen=True)
class ToolDef:
    name: str
    fn: Callable[..., Any]
    modes: tuple[str, ...]
    description: str
    input_schema: dict


_DEFS: tuple[ToolDef, ...] = (
    ToolDef(
        "get_market",
        reads.get_market,
        BOTH,
        "读取当日市场环境：区制标签与档位、广度、SPY 20 日收益、行业 ETF 强弱表与宏观指标；每天看盘先调它。",
        _schema({}),
    ),
    ToolDef(
        "get_watchlist",
        reads.get_watchlist,
        BOTH,
        "读取关注名单一览：每只股票（含持仓）的行业、链条位置、趋势、今天的信号或指令、离最近上下关键价位的距离与计划编号；"
        "有信号的在前，持仓其次。",
        _schema({}),
    ),
    ToolDef(
        "get_checkup",
        reads.get_checkup,
        BOTH,
        "读取某只股票当天的体检：趋势与理由、上下关键价位、当天的买入与持仓信号、估值、财报与行业背景；"
        "名单或持仓里的读当天存下的那一行，名单外的按日线现算（不入库）。",
        _schema({"ticker": _STRING}, ("ticker",)),
    ),
    ToolDef(
        "get_signal_stats",
        reads.get_signal_stats,
        BOTH,
        "读取信号计分：每种信号出现过几次，5 / 10 / 20 个交易日后的上涨次数与平均涨跌；不足 10 次标样本不足，不能当结论。",
        _schema({}),
    ),
    ToolDef(
        "get_coverage",
        reads.get_coverage,
        BOTH,
        "读取当日各取数族的覆盖率与缺日线清单，判断数据是否够用。",
        _schema({}),
    ),
    ToolDef(
        "get_price_bars",
        reads.get_price_bars,
        BOTH,
        "读取某只股票到当日为止的最近 lookback 根日线（开高低收与成交量）。",
        _schema({"ticker": _STRING, "lookback": {"type": "integer", "default": 60}}, ("ticker",)),
    ),
    ToolDef(
        "get_indicators",
        reads.get_indicators,
        BOTH,
        "读取某只股票的当日指标快照（收盘、均线、相对强度等）；没有日线时报 no_bars。",
        _schema({"ticker": _STRING}, ("ticker",)),
    ),
    ToolDef(
        "get_news",
        reads.get_news,
        BOTH,
        "读取某只股票最近 days 天的资讯，最多 20 条，按时间倒序。",
        _schema({"ticker": _STRING, "days": {"type": "integer", "default": 7}}, ("ticker",)),
    ),
    ToolDef(
        "get_filings",
        reads.get_filings,
        BOTH,
        "读取某只股票最近 days 天的 SEC 申报（类型、申报日、受理时间、条目），最多 20 条。",
        _schema({"ticker": _STRING, "days": {"type": "integer", "default": 30}}, ("ticker",)),
    ),
    ToolDef(
        "get_earnings",
        reads.get_earnings,
        BOTH,
        "读取某只股票下一次已知的财报日与状态；没有答案时返回 null。",
        _schema({"ticker": _STRING}, ("ticker",)),
    ),
    ToolDef(
        "get_fundamentals",
        reads.get_fundamentals,
        BOTH,
        "读取某只股票最近几个财季的 SEC 基本面数字（每条指标一行，最新在前），最多 40 行。",
        _schema({"ticker": _STRING}, ("ticker",)),
    ),
    ToolDef(
        "get_positions",
        reads.get_positions,
        BOTH,
        "读取当前持仓：每只的数量、成本、最新收盘、浮动盈亏、当前止损、所处阶段（已到第几个目标位）与下一个目标位、"
        "止损单状态、已持有交易日数与下一个交易日的操作。",
        _schema({}),
    ),
    ToolDef(
        "get_plans",
        reads.get_plans,
        BOTH,
        "读取计划：缺省返回全部有效计划；可按状态（pending/open/closed/expired/invalidated/"
        "cancelled，replaced 是旧计划的状态）、股票或计划编号过滤，每份带它的变化记录时间线与三个目标位、所处阶段。",
        _schema({"status": _STRING, "ticker": _STRING, "plan_id": {"type": "integer"}}),
    ),
    ToolDef(
        "get_account",
        ledger_tools.get_account,
        BOTH,
        "读取账户：现金、总资产、持仓市值、浮动与已实现盈亏、最近一次对账差额与最近平仓结果。",
        _schema({}),
    ),
    ToolDef(
        "get_agenda",
        reads.get_agenda,
        BOTH,
        "读取当天待办：持仓复查与当天买入信号的二次确认队列、一句话总结是否已写；"
        "会话开始时先调它，按它逐项做。",
        _schema({}),
    ),
    ToolDef(
        "get_concept",
        reads.get_concept,
        BOTH,
        "读取操作手册的概念卡；不给 concept_id 时返回全部概念的目录。",
        _schema({"concept_id": _STRING}),
    ),
    ToolDef(
        "compute_plan_levels",
        planning.compute_plan_levels,
        BOTH,
        "按宿主算术读出某只股票当天买入信号对应的计划：入场区间、止损、三个目标位及来源、有效期、按风险预算的股数、"
        "钱够不够（short）与警告；当天没有买入信号时报 no_signal。出计划前先调它。",
        _schema({"ticker": _STRING}, ("ticker",)),
    ),
    ToolDef(
        "save_verdict",
        planning.save_verdict,
        BOTH,
        "保存对某只股票的二次确认结论（confirm / veto / unknown），需给出理由；confirm 与 veto 要引用看过的工具调用；"
        "veto 与 unknown 把当天的买入信号记成已否决、无法判断，不出计划；对有待入场计划的股票保存 veto 会把该计划作废。",
        _schema(
            {"ticker": _STRING, "verdict": _STRING, "reasons": _STRING, "counter": _STRING, "refs": _STRINGS},
            ("ticker", "verdict", "reasons"),
        ),
    ),
    ToolDef(
        "save_plan",
        planning.save_plan,
        BOTH,
        "保存某只已确认股票的交易计划；只给论点、作废条件、反证与引用，价位、三个目标位、股数与有效期全由宿主按当天买入信号算，"
        "带 levels / stop / target1–3 / shares / quantity / max_hold_sessions 一律拒绝；当天没有买入信号、"
        "该股票已有有效计划、财报在有效期内、买不起 1 股时拒绝；钱不够时照常保存并在警告里写差额。",
        _schema(
            {
                "ticker": _STRING,
                "thesis": _STRING,
                "invalidation": _STRING,
                "entry_type": _STRING,
                "counter": _STRING,
                "refs": _STRINGS,
            },
            ("ticker", "thesis", "invalidation"),
        ),
    ),
    ToolDef(
        "save_holding_review",
        plan_tools.save_holding_review,
        BOTH,
        "保存一只持仓的复查结论（holds / broken / unknown），附理由与引用；论点不成立时宿主会转成下次开盘卖出。",
        _schema(
            {
                "plan_id": {"type": "integer"},
                "verdict": _STRING,
                "reasons": _STRING,
                "counter": _STRING,
                "refs": _STRINGS,
            },
            ("plan_id", "verdict", "reasons"),
        ),
    ),
    ToolDef(
        "save_summary",
        plan_tools.save_summary,
        BOTH,
        "保存当天的一句话总结（1–300 字）：概括信号、计划和持仓的变化，不引入名单与持仓之外的股票。",
        _schema({"text": _STRING}, ("text",)),
    ),
    ToolDef(
        "get_backtest_reference",
        reads.get_backtest_reference,
        CHAT_ONLY,
        "读取某种买入信号（kind：pullback_end / range_breakout / oversold_base）的历史回测参照（仅对话模式）：给了 ticker 按它的"
        "行业与当天的市场环境查，否则可给 regime（risk_on / neutral / risk_off）与 industry；返回用的分组层级、次数、胜率、"
        "每笔平均 R、盈亏比、比对照高多少、样本数与回测截止日；没有回测结果、信号参数已变或样本不足时写明原因。"
        "只是历史参照，不是确认或否决的理由；样本不足时不能当结论。",
        _schema({"kind": _STRING, "ticker": _STRING, "regime": _STRING, "industry": _STRING}, ("kind",)),
    ),
    ToolDef(
        "record_cash_flow",
        ledger_tools.record_cash_flow,
        CHAT_ONLY,
        "记一笔出入金：期初现金 / 入金 / 出金 / 调整（仅对话模式）；先复述，confirmed 为真才写，"
        "按 request_id 幂等；同一时间只允许一笔有效期初现金。",
        _schema(
            {
                "kind": _STRING,
                "amount": {"type": "number"},
                "request_id": _STRING,
                "confirmed": {"type": "boolean"},
                "effective_at": _STRING,
                "note": _STRING,
            },
            ("kind", "amount", "request_id", "confirmed"),
        ),
    ),
    ToolDef(
        "confirm_stop_order",
        plan_tools.confirm_stop_order,
        CHAT_ONLY,
        "确认已在券商挂上止损单（仅对话模式）：挂单价必须等于计划当前止损；确认前今日操作一直提示未确认。",
        _schema(
            {
                "plan_id": {"type": "integer"},
                "price": {"type": "number"},
                "request_id": _STRING,
                "confirmed": {"type": "boolean"},
            },
            ("plan_id", "price", "request_id", "confirmed"),
        ),
    ),
    ToolDef(
        "raise_stop",
        plan_tools.raise_stop,
        CHAT_ONLY,
        "把一只持仓的止损调高（仅对话模式）：只上调不下调，且须低于最新收盘；先复述，confirmed 为真才写。",
        _schema(
            {
                "plan_id": {"type": "integer"},
                "stop": {"type": "number"},
                "request_id": _STRING,
                "confirmed": {"type": "boolean"},
            },
            ("plan_id", "stop", "request_id", "confirmed"),
        ),
    ),
    ToolDef(
        "cancel_plan",
        plan_tools.cancel_plan,
        CHAT_ONLY,
        "取消一份待入场计划（仅对话模式）；先复述，confirmed 为真才写，按 request_id 幂等。",
        _schema(
            {
                "plan_id": {"type": "integer"},
                "request_id": _STRING,
                "confirmed": {"type": "boolean"},
                "reason": _STRING,
            },
            ("plan_id", "request_id", "confirmed"),
        ),
    ),
    ToolDef(
        "void_record",
        ledger_tools.void_record,
        CHAT_ONLY,
        "作废一笔录错的成交或出入金（仅对话模式）：作废前宿主会用剩余记录重算持仓，算不通则拒绝；"
        "先复述，confirmed 为真才写。",
        _schema(
            {
                "kind": _STRING,
                "target_id": {"type": "integer"},
                "request_id": _STRING,
                "confirmed": {"type": "boolean"},
                "reason": _STRING,
            },
            ("kind", "target_id", "request_id", "confirmed"),
        ),
    ),
    ToolDef(
        "watchlist_add",
        watchlist_tools.watchlist_add,
        CHAT_ONLY,
        "把一只股票加进关注名单，可带行业、在供应链上的位置（chain_note）与关注理由（仅对话模式）；名单上限 30 只，"
        "满了拒绝；先复述，confirmed 为真才写。",
        _schema(
            {
                "ticker": _STRING,
                "request_id": _STRING,
                "confirmed": {"type": "boolean"},
                "thesis": _STRING,
                "industry": _STRING,
                "chain_note": _STRING,
            },
            ("ticker", "request_id", "confirmed"),
        ),
    ),
    ToolDef(
        "watchlist_remove",
        watchlist_tools.watchlist_remove,
        CHAT_ONLY,
        "把一只股票移出关注名单（仅对话模式）：有持仓拒绝，有待入场计划则一并作废；先复述，confirmed 为真才写。",
        _schema(
            {"ticker": _STRING, "request_id": _STRING, "confirmed": {"type": "boolean"}},
            ("ticker", "request_id", "confirmed"),
        ),
    ),
    ToolDef(
        "record_equity",
        ledger_tools.record_equity,
        CHAT_ONLY,
        "记录一次账户对账：报券商显示的总资产，宿主返回它与自己算出的总资产的差额（仅对话模式）；"
        "先复述，confirmed 为真才写，按 request_id 幂等。",
        _schema(
            {
                "equity": {"type": "number"},
                "request_id": _STRING,
                "confirmed": {"type": "boolean"},
                "as_of": _STRING,
                "note": _STRING,
            },
            ("equity", "request_id", "confirmed"),
        ),
    ),
    ToolDef(
        "record_trade",
        chat_tools.record_trade,
        CHAT_ONLY,
        "记录一笔成交（仅对话模式）：买入会关联或补录计划并返回止损单指令，卖完返回平仓结果；"
        "先复述，confirmed 为真才写，按 request_id 幂等，卖出不得超过持仓。",
        _schema(
            {
                "ticker": _STRING,
                "side": _STRING,
                "quantity": {"type": "number"},
                "price": {"type": "number"},
                "executed_at": _STRING,
                "request_id": _STRING,
                "confirmed": {"type": "boolean"},
                "fee": {"type": "number"},
                "plan_id": {"type": "integer"},
                "note": _STRING,
            },
            ("ticker", "side", "quantity", "price", "executed_at", "request_id", "confirmed"),
        ),
    ),
    ToolDef(
        "ensure_data",
        chat_tools.ensure_data,
        CHAT_ONLY,
        "给名单外的股票补日线、资讯、申报、财报日与基本面五族数据（仅对话模式），返回各族覆盖率；补完后可调 get_checkup 看体检。",
        _schema({"ticker": _STRING}, ("ticker",)),
    ),
)
_BY_NAME = {tool.name: tool for tool in _DEFS}


def tool_defs(mode: str) -> list[ToolDef]:
    return [tool for tool in _DEFS if mode in tool.modes]


def call(env: ToolEnv, name: str, args: dict) -> dict:
    """一次工具调用：信封 {'ref': 'call:N', 'data': …} 或 {'ref': 'call:N', 'error': '代码[: 说明]'}；
    携带 detail 的拒绝（如 active_plan_exists）另带 'detail' 键。"""
    if not isinstance(args, dict):
        return _finish(env, name, {}, None, "invalid_argument: arguments 必须是对象")
    defn = _BY_NAME.get(name)
    if defn is None:
        return _finish(env, name, args, None, "unknown_tool")
    if env.mode not in defn.modes:
        return _finish(env, name, args, None, "not_available_in_mode")
    try:
        _check_args(defn, args)
        data = defn.fn(env, **args)
        return _finish(env, name, args, data, None)  # 成功路径也在异常链内，序列化出错不停服务循环
    except ValueError as exc:
        return _finish(env, name, args, None, str(exc) or "invalid_argument", detail=getattr(exc, "detail", None))
    except core_tx.Unavailable:
        return _finish(env, name, args, None, "unavailable")
    except Exception as exc:  # noqa: BLE001 - 错误信封报告后继续服务下一条
        return _finish(env, name, args, None, f"invalid_argument: {str(exc)[:200]}")


# save_plan 不接受的价格、股数与持有天数：这些全由宿主算，agent 带上任何一个都按 invalid_argument 拒绝
HOST_ONLY_PLAN_ARGS = (
    "levels",
    "stop",
    "target1",
    "target2",
    "target3",
    "shares",
    "quantity",
    "max_hold_sessions",
)


def _check_args(defn: ToolDef, args: dict) -> None:
    """按 input_schema 查多余与缺失参数；save_plan 里的价位、股数、持有天数直接拒（归宿主）。"""
    properties = defn.input_schema.get("properties", {})
    for key in args:
        if key not in properties:
            if defn.name == "save_plan" and key in HOST_ONLY_PLAN_ARGS:
                raise ValueError(f"invalid_argument: {key} 由宿主计算，agent 不能指定")
            raise ValueError(f"unknown_argument: {key}")
    for key in defn.input_schema.get("required", []):
        if key not in args:
            raise ValueError(f"missing_argument: {key}")
    for key, value in args.items():
        expected = properties[key].get("type")
        if _wrong_type(value, expected):
            raise ValueError(f"invalid_argument: {key} 的类型需为 {expected}")


def _wrong_type(value: Any, expected: str | None) -> bool:
    if expected is None:
        return False
    if expected == "integer":
        return isinstance(value, bool) or not isinstance(value, int)
    if expected == "number":
        return isinstance(value, bool) or not isinstance(value, (int, float))
    if expected == "boolean":
        return not isinstance(value, bool)
    checks = {"string": str, "array": list, "object": dict}
    check = checks.get(expected)
    return not isinstance(value, check) if check is not None else False


def _finish(env: ToolEnv, name: str, args: dict, data: Any, error: str | None, detail: Any = None) -> dict:
    if error is not None:
        result = {"error": error}
        if detail is not None:
            result["detail"] = _jsonable(detail)
        serialized = json.dumps(result, sort_keys=True, ensure_ascii=False).encode("utf-8")
        digest = None
    else:
        result = _jsonable(data)
        serialized = json.dumps(result, sort_keys=True, ensure_ascii=False).encode("utf-8")
        digest = hashlib.sha256(serialized).hexdigest()
    truncated = len(serialized) > env.cfg.v3.tool_result_max_bytes
    stored_result = {"truncated": True, "bytes": len(serialized)} if truncated else result
    seq = _record(env, name, args, digest, error, stored_result, truncated)
    ref = f"call:{seq}" if seq is not None else RECORD_FAILURE_REF
    if error is not None:
        return {"ref": ref, **result}
    return {"ref": ref, "data": result}


def _record(
    env: ToolEnv, name: str, args: dict, digest: str | None, error: str | None, result: Any, truncated: bool
) -> int | None:
    """每次调用（含出错的）写一行 v3_tool_calls；写记录失败不影响返回。"""

    def _work(conn):
        seq = facts_repo.next_seq(conn, env.agent_session)
        facts_repo.insert_tool_call(
            conn,
            {
                "agent_session": env.agent_session,
                "mode": env.mode,
                "session": env.session,
                "seq": seq,
                "tool": name,
                "args": args,
                "result_sha256": digest,
                "error": error,
                "result": result,
                "truncated": truncated,
            },
        )
        return seq

    try:
        return env.write(_work)
    except Exception:  # noqa: BLE001 - 审计行写不进去也不挡工具结果
        return None
