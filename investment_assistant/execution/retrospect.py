"""Retrospect pure functions (v3.2 spec §5; v3.5 spec §5.5, §5.7): the validity window, deviation tags, the
hypothetical 「如果照做」simulation through the staged exits, one record per ended plan, week-end detection,
the weekly summary and the rule statistics.

No SQL, no facts imports — plan/event/trade/bar/candidate rows arrive as plain dicts in
the shapes ``facts.plan_repo`` / ``facts.repo`` / ``data.repo`` return: bars carry
``price_date`` and Decimal prices, ``executed_at`` is timezone-aware New York time.
"""

from __future__ import annotations

from datetime import date, datetime, timedelta
from decimal import Decimal
from zoneinfo import ZoneInfo

from investment_assistant.core.texts import quantity_value
from investment_assistant.data.calendar import add_trading_days, trading_days_between
from investment_assistant.execution.plan_levels import _cent
from investment_assistant.execution.plan_line import ENDED, held_sessions, holding_check

NY = ZoneInfo("America/New_York")

DEVIATIONS = (
    "not_bought_in_zone",
    "entry_out_of_zone",
    "over_bought",
    "stop_order_missing",
    "late_sell_after_stop",
    "late_sell_after_instruction",
    "early_sell",
    "over_cap",
)
NOT_FILLED = "not_filled"
TAG_TEXT = {
    "not_bought_in_zone": "未买入：价格进过入场区间",
    NOT_FILLED: "未买入：价格未进入场区间",
    "entry_out_of_zone": "买价出区间",
    "over_bought": "多买",
    "stop_order_missing": "止损未挂",
    "late_sell_after_stop": "止损触及后晚卖 {n} 个交易日",
    "late_sell_after_instruction": "卖出指令后晚卖 {n} 个交易日",
    "early_sell": "早卖",
    "over_cap": "买入后超出仓位上限",
}
FOLLOWED_TEXT = "照做"
# 信号类型的文案：与 analysis.signals.SIGNAL_TEXT 同一张表（执行层不能引分析层，测试守着两边一致）
SIGNAL_KIND_TEXT = {
    "pullback_end": "回调结束",
    "range_breakout": "整理突破",
    "oversold_base": "超跌企稳",
    "trend_break": "趋势破坏",
    "weakening": "形态走弱",
}
NOMINAL_SHARES = 3  # 计划没有股数（没提供账户资金）时，假设结果按 3 股演示三分之一的分批
TARGET_EVENTS = ("target_hit", "target2_hit", "target3_hit")
TARGET_SELL_REASON = {"target_hit": "target1", "target2_hit": "target2", "target3_hit": "target3"}


def _tag(code: str, sessions: int | None = None) -> dict:
    return {"code": code, "text": TAG_TEXT[code].format(n=sessions), "sessions": sessions}


def _unvoided(trades: list[dict], side: str) -> list[dict]:
    return [trade for trade in trades if trade.get("side") == side and trade.get("voided_at") is None]


def _ordered(trades: list[dict], side: str) -> list[dict]:
    return sorted(_unvoided(trades, side), key=lambda trade: (trade["executed_at"], str(trade["id"])))


def _ny_date(value: datetime) -> date:
    return value.astimezone(NY).date()


def _decimal_or_none(value) -> Decimal | None:
    """仓储的 jsonb 编码把 Decimal 存成字符串（core.dbutil._plan_json），回读后归一回 Decimal；
    None 原样返回，聚合（weekly_summary / rule_stats）只见到 Decimal。"""
    if value is None or isinstance(value, Decimal):
        return value
    return Decimal(str(value))


def validity_window(plan: dict) -> tuple[date, date]:
    """保存日的下一个交易日到最终 ``valid_until``（延续会覆盖 ``valid_from``，审阅记录 R2）。"""
    return add_trading_days(plan["session"], 1), plan["valid_until"]


def touched_zone(plan: dict, bars: list[dict]) -> bool:
    """有效期窗口内是否有任何一个交易日的日线进过入场区间（``low ≤ entry_high`` 且 ``high ≥ entry_low``）。"""
    start, end = validity_window(plan)
    return any(
        start <= bar["price_date"] <= end and bar["low"] <= plan["entry_high"] and bar["high"] >= plan["entry_low"]
        for bar in bars
    )


def _deviation_reason(events: list[dict], keyword: str) -> bool:
    return any(event["event"] == "deviation" and keyword in event.get("reason", "") for event in events)


def _over_cap_deviation(events: list[dict]) -> bool:
    """v3.3：买入后仓位占比高于上限的偏差（原因以「买入后仓位占比」开头，spec §5.3）。"""
    return any(
        event["event"] == "deviation" and event.get("reason", "").startswith("买入后仓位占比") for event in events
    )


def _instruction_delay(events: list[dict], sells: list[dict]) -> int | None:
    """卖出指令（交易日 X）后晚卖的交易日数：Y 晚于 X 的下一个交易日才算，N = X 后第 2 个交易日起到 Y。"""
    instructions = [event["session"] for event in events if event["event"] == "sell_instruction"]
    if not instructions or not sells:
        return None
    x, y = max(instructions), _ny_date(sells[-1]["executed_at"])
    if y <= add_trading_days(x, 1):
        return None
    sessions = len(trading_days_between(add_trading_days(x, 2), y))
    return sessions if sessions >= 1 else None


def deviation_tags(*, plan: dict, events: list[dict], trades: list[dict], bars: list[dict]) -> list[dict]:
    """一份计划的偏差标签（spec §5.2 逐条）；补录（``kind = adopted``）不打标签；
    ``not_filled`` 不算偏差、算「照做」。"""
    if plan.get("kind") == "adopted":
        return []
    buys, sells = _ordered(trades, "buy"), _ordered(trades, "sell")
    outcome = plan.get("outcome") or {}
    tags: list[dict] = []
    pending_terminal = plan["status"] in ENDED and plan["status"] != "closed"
    if pending_terminal and not buys:
        touched = touched_zone(plan, bars)
        if plan["status"] == "expired" and touched:
            tags.append(_tag("not_bought_in_zone"))  # 替换 / 取消 / 作废不打：结束不是用户的决定
        elif not touched:
            tags.append(_tag(NOT_FILLED))
    if buys and (outcome.get("entry_in_zone") is False or _deviation_reason(events, "不在入场区间")):
        tags.append(_tag("entry_out_of_zone"))
    if _deviation_reason(events, "多于计划"):
        tags.append(_tag("over_bought"))
    if _over_cap_deviation(events):
        tags.append(_tag("over_cap"))
    if buys and not any(event["event"] == "stop_order_confirmed" for event in events):
        tags.append(_tag("stop_order_missing"))
    if (outcome.get("stop_delay_sessions") or 0) >= 1:
        tags.append(_tag("late_sell_after_stop", outcome["stop_delay_sessions"]))
    instruction_delay = _instruction_delay(events, sells)
    if instruction_delay is not None:
        tags.append(_tag("late_sell_after_instruction", instruction_delay))
    if outcome.get("exit_reason") == "manual" and not any(
        event["event"] in ("stop_hit", "sell_instruction") for event in events
    ):
        tags.append(_tag("early_sell"))
    return tags


def hypothetical(
    *, plan: dict, bars: list[dict], context, max_sessions: int | None = None, zone_fill: bool = False
) -> dict:
    """「如果照做会怎样」（spec §5.3）：有效期窗口内按 ``low ≤ entry_high`` 成交（价 ``min(open, entry_high)``），
    收盘跌破止损先于成交 → 未成交；成交后逐日用 ``plan_line.holding_check`` 推演分批出场：目标位的三分之一与
    趋势破坏的剩余全部都在下一根日线开盘卖出，``stop_hit`` 当天按 ``min(open, 当日生效止损)`` 卖出剩余；
    日线用完 → 进行中，剩余按最后一根收盘算。R 倍数是各笔卖出的盈亏合计除以（股数 × 初始风险）。

    ``context(history, since, start)`` 由事实层给：``{"trend_break": 原因 | None, "swing_low", "atr"}``，
    ``since`` 是推演到第三目标位的那天（之前为 None），``start`` 是成交日（趋势破坏的「不重复」只往回数到它，
    与每日复查同一读法）。替换 / 取消 / 否决与财报作废一概不理——假设的意思就是这份计划没被动过。

    结果另带 ``sells``（每一笔卖出 ``{"session", "price", "shares", "reason"}``，股数合计等于总股数；进行中的剩余
    按最后收盘记一笔，``reason`` 为 None）与 ``stage``（到过第几个目标位）。``void_session`` 是成交前收盘跌破止损的那一天
    （每日流程在这天作废计划），其他情况 None。``max_sessions`` 给了的话，成交后持有满这么多个交易日仍未结束，
    当天收盘卖出剩余，状态 ``exited``、原因 ``cap``。

    ``zone_fill``（缺省关，每周复盘照旧）给回测用：只有进过入场区间的那一天才成交（``low ≤ entry_high`` 且
    ``high ≥ entry_low``，与 ``touched_zone`` 同一读法），成交价是开盘价夹进区间——``min(max(open, entry_low),
    entry_high)``，所以跳空落在区间下方不会在区间下沿之下成交。没进区间的那天不成交，「收盘跌破止损先于成交」
    照旧对它生效。成交之后的一切不变。"""
    result: dict = {
        "status": None,
        "reason": None,
        "fill_session": None,
        "fill_price": None,
        "exit_session": None,
        "exit_price": None,
        "exit_reason": None,
        "sessions_held": None,
        "r_multiple": None,
        "sells": [],
        "stage": 0,
        "void_session": None,
    }
    start, end = validity_window(plan)
    ordered = sorted(bars, key=lambda bar: bar["price_date"])
    fill_index: int | None = None
    for index, bar in enumerate(ordered):
        if bar["price_date"] < start:
            continue
        if bar["price_date"] > end:
            break
        if zone_fill:
            fills = bar["low"] <= plan["entry_high"] and bar["high"] >= plan["entry_low"]
            price = min(max(bar["open"], plan["entry_low"]), plan["entry_high"])
        else:
            fills, price = bar["low"] <= plan["entry_high"], min(bar["open"], plan["entry_high"])
        if fills:
            result["fill_session"], result["fill_price"] = bar["price_date"], price
            fill_index = index
            break
        if plan.get("stop") is not None and bar["close"] < plan["stop"]:
            result["status"], result["reason"] = "not_filled", "close_below_stop"
            result["void_session"] = bar["price_date"]
            return result
    if fill_index is None:
        result["status"], result["reason"] = "not_filled", "never_in_zone"
        return result

    fill = result["fill_price"]
    total = int(plan["shares"]) if plan.get("shares") else NOMINAL_SHARES
    risk = fill - plan["initial_stop"]
    held = total  # 还没卖掉的股数
    gained = Decimal(0)  # 各笔卖出的（卖价 − 成交价）× 股数

    def sell(shares: int, price: Decimal, session: date, reason: str | None) -> None:
        nonlocal held, gained
        gained += (price - fill) * shares
        held -= shares
        if shares:
            result["sells"].append({"session": session, "price": price, "shares": shares, "reason": reason})

    def finish(*, status, exit_session, exit_price, exit_reason, sessions) -> dict:
        sell(held, exit_price, exit_session, exit_reason)
        result.update(
            stage=sim["stage"],
            status=status,
            exit_session=exit_session,
            exit_price=exit_price,
            exit_reason=exit_reason,
            sessions_held=sessions,
            r_multiple=_cent(gained / (total * risk)) if risk else None,
        )
        return result

    sim = {
        "stop": plan["initial_stop"],
        "sell_instruction": None,
        "sell_quantity": None,
        "stage": 0,
        "tranche_shares": None,
        "start_session": result["fill_session"],
        "target1": plan.get("target1"),
        "target2": plan.get("target2"),
        "target3": plan.get("target3"),
    }
    pending_sells: list[tuple[int, str]] = []  # 昨天到目标位的卖出（股数, 原因），今天开盘成交
    pending_exit = False  # 昨天的趋势破坏：今天开盘卖出剩余
    third_day = None
    counted_day, sessions = result["fill_session"], 0  # 持有的交易日数逐日累加：与 held_sessions 同值，不必每天重数
    for index in range(fill_index, len(ordered)):
        bar = ordered[index]
        day = bar["price_date"]
        sessions += held_sessions(counted_day, day)
        counted_day = day
        if pending_exit:
            return finish(
                status="exited", exit_session=day, exit_price=bar["open"], exit_reason="trend_broken", sessions=sessions
            )
        for shares, reason in pending_sells:
            sell(min(shares, held), bar["open"], day, reason)
        if pending_sells:
            pending_sells, sim["sell_instruction"], sim["sell_quantity"] = [], None, None
        seen = context(ordered[: index + 1], third_day, result["fill_session"])
        check = holding_check(
            plan=sim,
            bar=bar,
            session=day,
            avg_cost=fill,
            quantity=held,
            trend_break=seen["trend_break"],
            swing_low=seen["swing_low"],
            atr=seen["atr"],
        )
        names = {event["event"] for event in check["events"]}
        if "stop_hit" in names:  # 离场价用今天生效的止损（今天的上移明天才生效）
            return finish(
                status="exited",
                exit_session=day,
                exit_price=min(bar["open"], sim["stop"]),
                exit_reason="trailing_stop" if sim["stage"] else "initial_stop",
                sessions=sessions,
            )
        for event in check["events"]:
            if event["event"] in TARGET_EVENTS:
                shares = int(event["after"].get("sell_shares") or 0)
                if shares:
                    pending_sells.append((shares, TARGET_SELL_REASON[event["event"]]))
                if event["event"] == "target3_hit":
                    third_day = day
        pending_exit = "sell_instruction" in names
        sim.update(
            stop=check["stop"],
            stage=check["stage"],
            tranche_shares=check["tranche_shares"],
            sell_instruction=check["sell_instruction"],
            sell_quantity=check["sell_quantity"],
        )
        if max_sessions is not None and sessions >= max_sessions:  # 持有满上限：当天收盘卖出剩余
            return finish(
                status="exited", exit_session=day, exit_price=bar["close"], exit_reason="cap", sessions=sessions
            )
    last = ordered[-1]  # 日线用完还没离场 → 进行中，剩余按最后一根收盘算浮动 R
    return finish(
        status="unfinished",
        exit_session=last["price_date"],
        exit_price=last["close"],
        exit_reason=None,
        sessions=sessions,
    )


def plan_record(
    *,
    plan: dict,
    events: list[dict],
    trades: list[dict],
    bars: list[dict],
    candidate: dict | None,
    context,
    industry: str | None = None,
) -> dict:
    """复盘一行的全部纯内存组装（spec §5.1）：计划说的 / 实际做的 / 结果 / 偏差标签 /
    假设结果（只对没买的 ``planned`` 计划）/ 分组键。新计划（有 ``signal_kinds``）按信号类型分组，行业取传进来的
    ``industry``；旧计划没有信号类型，沿用保存当天候选行的旧触发规则标签，研究转成的记「用户研究」。"""
    buys, sells = _ordered(trades, "buy"), _ordered(trades, "sell")
    first_buy = (
        {
            "price": buys[0]["price"],
            "session": _ny_date(buys[0]["executed_at"]),
            "quantity": quantity_value(buys[0]["quantity"]),
        }
        if buys
        else None
    )
    last_sell = {"price": sells[-1]["price"], "session": _ny_date(sells[-1]["executed_at"])} if sells else None
    tags = deviation_tags(plan=plan, events=events, trades=trades, bars=bars)
    followed = not [tag for tag in tags if tag["code"] != NOT_FILLED] and (
        bool(buys) or any(tag["code"] == NOT_FILLED for tag in tags)
    )
    outcome = plan.get("outcome") or {}
    if plan.get("kind") == "adopted":
        origin_kind = "adopted"
        groups = {"signal_kinds": [], "industry": None}
    elif plan.get("signal_kinds"):
        origin_kind = "signal"
        groups = {
            "signal_kinds": [SIGNAL_KIND_TEXT.get(kind, kind) for kind in plan["signal_kinds"]],
            "industry": industry,
        }
    elif plan.get("research_id"):
        origin_kind = "research"
        groups = {"signal_kinds": ["用户研究"], "industry": "用户研究"}
    else:
        origin_kind = "rule"
        groups = {
            "signal_kinds": list((candidate or {}).get("trigger_rules") or []),
            "industry": (candidate or {}).get("industry"),
        }
    simulation = (
        hypothetical(plan=plan, bars=bars, context=context)
        if plan["status"] != "closed" and plan["kind"] == "planned"
        else None
    )
    window_start, window_end = validity_window(plan)  # 「计划说的」用复盘窗口，不吃被延续覆盖的列值（R2）
    return {
        "plan_id": plan["id"],
        "ticker": plan["ticker"],
        "status": plan["status"],
        "kind": plan["kind"],
        "origin_kind": origin_kind,
        "session": plan["session"],
        "ended_session": plan.get("ended_session"),
        "end_reason": plan.get("end_reason"),
        "planned": {
            "entry_low": plan.get("entry_low"),
            "entry_high": plan.get("entry_high"),
            "initial_stop": plan.get("initial_stop"),
            "target1": plan.get("target1"),
            "target2": plan.get("target2"),
            "target3": plan.get("target3"),
            "valid_from": window_start,
            "valid_until": window_end,
            "shares": plan.get("shares"),
        },
        "actual": {
            "first_buy": first_buy,
            "last_sell": last_sell,
            "quantity": sum((trade["quantity"] for trade in buys), Decimal(0)),
        },
        "outcome": outcome,
        "r_multiple": _decimal_or_none(outcome.get("r_multiple")),
        "r_text": outcome.get("r_text"),
        "tags": tags,
        "followed": followed,
        "hypothetical": simulation,
        "groups": groups,
    }


def is_week_end(session: date) -> bool:
    """当天的下一个交易日落在另一个 ISO 周 → 本周最后一个交易日（spec §5.4 的产出判定）。"""
    return add_trading_days(session, 1).isocalendar()[:2] != session.isocalendar()[:2]


def week_bounds(session: date) -> tuple[date, date]:
    return session - timedelta(days=session.weekday()), session


def _signals_summary(signals_week: list[dict]) -> dict:
    """本周信号（v3.5 spec §5.7）：每种信号出现几次、其中出了计划几次；没出现的种类不列。"""
    kinds = []
    for kind, text in SIGNAL_KIND_TEXT.items():
        found = [row for row in signals_week if row["kind"] == kind]
        if found:
            kinds.append(
                {
                    "kind": kind,
                    "text": text,
                    "count": len(found),
                    "planned": sum(1 for row in found if row.get("outcome") == "planned"),
                }
            )
    return {"total": len(signals_week), "kinds": kinds}


def weekly_summary(
    *,
    records: list[dict],
    week_start: date,
    week_end: date,
    equity_start: Decimal | None,
    equity_end: Decimal | None,
    realized_pnl: Decimal,
    signals_week: list[dict],
) -> dict:
    """一周的复盘汇总（spec §5.4）：只统计 ``ended_session`` 落在本周的复盘记录；
    ``tag_counts`` 只数偏差标签（``not_filled`` 不算），键是带 N 的标签文案。"""
    week = [
        record
        for record in records
        if record.get("ended_session") is not None and week_start <= record["ended_session"] <= week_end
    ]
    tag_counts: dict[str, int] = {}
    for record in week:
        for tag in record.get("tags") or []:
            if tag["code"] != NOT_FILLED:
                tag_counts[tag["text"]] = tag_counts.get(tag["text"], 0) + 1
    closed = [
        {
            "plan_id": record["plan_id"],
            "ticker": record["ticker"],
            "r_multiple": record.get("r_multiple"),
            "exit_reason": (record.get("outcome") or {}).get("exit_reason"),
            "tags": [tag["text"] for tag in record.get("tags") or [] if tag["code"] != NOT_FILLED],
        }
        for record in week
        if record["status"] == "closed"
    ]
    return {
        "week_start": week_start,
        "week_end": week_end,
        "ended": len(week),
        "followed": sum(1 for record in week if record["followed"]),
        "deviated": sum(
            1 for record in week if any(tag["code"] in DEVIATIONS for tag in record.get("tags") or [])
        ),  # 有偏差 = 打了偏差标签，不等价于不照做（被替换且进过区间的未买计划两边都不是）
        "tag_counts": tag_counts,
        "closed": closed,
        "total_r": sum((row["r_multiple"] for row in closed if row["r_multiple"] is not None), Decimal(0)),
        "not_bought": [
            {
                "plan_id": record["plan_id"],
                "ticker": record["ticker"],
                "end_reason": record.get("end_reason"),
                "hypothetical": record.get("hypothetical"),
            }
            for record in week
            if record["status"] != "closed" and record["kind"] == "planned"
        ],
        "equity_start": equity_start,
        "equity_end": equity_end,
        "realized_pnl": realized_pnl,
        "signals": _signals_summary(signals_week),
    }


def rule_stats(records: list[dict], *, key: str, realized: bool, min_sample: int) -> list[dict]:
    """规则检验（spec §5.5）：按 ``signal_kinds`` / ``industry`` 分组；
    真实表用已平仓 ``planned`` 计划的 R，假设表用假设结果已离场的 R，两张表互不相加。
    样本不足门槛的组只给样本数（三项为 None、``insufficient`` 为真）。"""
    samples: dict[str, list[Decimal]] = {}
    for record in records:
        if realized:
            if not (record.get("status") == "closed" and record.get("kind") == "planned"):
                continue
            value = record.get("r_multiple")
        else:
            simulation = record.get("hypothetical") or {}
            if simulation.get("status") != "exited":
                continue
            value = simulation.get("r_multiple")
        if value is None:
            continue
        members = (record.get("groups") or {}).get(key) or []
        for group in members if isinstance(members, list) else [members]:
            samples.setdefault(str(group), []).append(value)
    stats = []
    for group, values in samples.items():
        sample = len(values)
        insufficient = sample < min_sample
        stats.append(
            {
                "group": group,
                "sample": sample,
                "win_rate": None if insufficient else Decimal(sum(1 for value in values if value > 0)) / sample,
                "avg_r": None if insufficient else sum(values, Decimal(0)) / sample,
                "total_r": None if insufficient else sum(values, Decimal(0)),
                "insufficient": insufficient,
            }
        )
    return sorted(stats, key=lambda row: (-row["sample"], row["group"]))
