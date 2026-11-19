"""Plan-line pure functions (v3.1 spec §6–§8, v3.5 spec §5.5): pending review, staged-exit holding
checks, next-session actions, slot replacement, close outcomes and split adjustment.

No SQL, no facts imports — this module is the arithmetic core the host orchestration calls.
All prices are Decimal, rounded to cents via plan_levels._cent.
"""

from __future__ import annotations

from datetime import date, timedelta
from decimal import ROUND_HALF_UP, Decimal

from investment_assistant.core.texts import price_text, quantity_value

from investment_assistant.data.calendar import trading_days_between
from investment_assistant.execution.plan_levels import _cent, earnings_flags
from investment_assistant.execution.targets import tranche_shares

ACTIVE = ("pending", "open")
ENDED = ("closed", "expired", "invalidated", "replaced", "cancelled")

# 「下一个交易日的操作」的固定文案（spec §7.4；stop_order 的「需上调」「数量需改」与 rotation_sell 的文案另拼）
NEXT_ACTION_TEXT = {
    "stop_hit_unresolved": "止损已触及，未见卖出记录",
    "sell_next_open": "下次开盘卖出",
    "unchecked": "缺日线，无法检查止损",
    "stop_order": "未确认止损单",
    "hold": "继续持有",
}
_SELL_REASON = {"thesis_broken": "论点失效", "trend_broken": "趋势破坏"}
STOP_BELOW_SWING_ATR = Decimal("0.25")  # 阶段 3：止损抬到最近确认的波段低点下方 0.25 ATR


def pending_check(*, plan: dict, bar: dict | None, earnings: dict | None, session: date) -> dict | None:
    """The daily review of a pending plan (spec §6.3), first hit wins:

    1. close below stop (skipped when the day's bar is missing), 2. earnings entering the
    validity window, 3. expiry at valid_until. No hit -> None.
    """
    stop = plan["stop"]
    if bar is not None and stop is not None and bar["close"] < stop:
        return {"event": "invalidated", "reason": f"收盘 {price_text(bar['close'])} 跌破止损 {price_text(stop)}，未买入"}
    invalid, _ = earnings_flags(
        earnings, signal_date=session, valid_from=plan["valid_from"], valid_until=plan["valid_until"]
    )
    if "earnings_in_validity" in invalid:
        return {"event": "invalidated", "reason": "财报进入有效期"}
    if session >= plan["valid_until"]:
        sessions = len(trading_days_between(plan["valid_from"], plan["valid_until"]))
        return {"event": "expired", "reason": f"{sessions} 个交易日未买入"}
    return None


def holding_check(
    *,
    plan: dict,
    bar: dict | None,
    session: date,
    avg_cost: Decimal,
    quantity: int,
    trend_break: str | None,
    swing_low: Decimal | None,
    atr: Decimal | None,
) -> dict:
    """One trading day of the staged exits (v3.5 spec §5.5). The incoming `plan` carries the stop in
    effect today (set at yesterday's close); a raised stop applies from the next session. The order
    on one bar is the conservative one: 1. stop, 2. trend break, 3. targets, 4. raise the stop,
    5. on the entry day no target is recognised and the stop is judged on the close only.

    ``trend_break`` is today's trend-break reason (or None), ``swing_low`` the latest confirmed swing
    low. A target sell is added to ``sell_quantity`` (one tranche per target 1 and 2, never more than
    is held and never the last share); target events carry the shares in ``after`` and no separate
    ``sell_instruction`` event. A missing bar marks the plan unchecked and changes nothing.
    """
    stop = plan["stop"]
    stage = plan.get("stage") or 0
    tranche = plan.get("tranche_shares")
    instruction = plan.get("sell_instruction")
    sell_quantity = plan.get("sell_quantity")
    if bar is None:
        return {
            "events": [],
            "stop": stop,
            "stage": stage,
            "tranche_shares": tranche,
            "sell_instruction": instruction,
            "sell_quantity": sell_quantity,
            "unchecked": True,
        }
    events: list[dict] = []
    entry_day = session == plan["start_session"]
    protected = instruction in ("thesis_broken", "trend_broken")

    def result() -> dict:
        return {
            "events": events,
            "stop": stop,
            "stage": stage,
            "tranche_shares": tranche,
            "sell_instruction": instruction,
            "sell_quantity": sell_quantity,
            "unchecked": False,
        }

    # 1. 止损：起算日只看收盘（最低价可能在买入之前）；出局的这一天不再认目标位
    if stop is not None:
        if entry_day:
            hit, how = bar["close"] < stop, f"收盘 {price_text(bar['close'])} 跌破止损 {price_text(stop)}"
        else:
            hit, how = bar["low"] <= stop, f"最低 {price_text(bar['low'])} 触及止损 {price_text(stop)}"
        if hit:
            events.append({"event": "stop_hit", "reason": how, "before": {}, "after": {}})
            return result()
    # 2. 趋势破坏：卖出剩余全部，这一天不再给目标位的卖出指令
    trend_broken_today = trend_break is not None
    if trend_broken_today:
        if instruction not in ("thesis_broken", "trend_broken"):
            instruction, sell_quantity = "trend_broken", None
            events.append(
                {
                    "event": "sell_instruction",
                    "reason": trend_break,
                    "before": {},
                    "after": {"sell_instruction": "trend_broken"},
                }
            )
    # 3. 目标位（买入当天不认）
    if not trend_broken_today and not entry_day:
        for number, key, event in (
            (1, "target1", "target_hit"),
            (2, "target2", "target2_hit"),
            (3, "target3", "target3_hit"),
        ):
            level = plan.get(key)
            if stage >= number or level is None or bar["high"] < level:
                continue
            stage = number
            sold = 0
            if number <= 2:
                if tranche is None:
                    tranche = tranche_shares(quantity)
                if not protected:
                    current = int(sell_quantity) if instruction == "target" and sell_quantity is not None else 0
                    total = min(quantity - 1, current + tranche)  # 不超过持有，也不卖掉最后一股
                    if tranche > 0 and total > current:
                        sold = total - current
                        instruction, sell_quantity = "target", total
            events.append(
                {
                    "event": event,
                    "reason": f"最高 {price_text(bar['high'])} 触及第 {number} 目标位 {price_text(level)}",
                    "before": {"stage": stage - 1},
                    "after": {"stage": stage, "sell_shares": sold},
                }
            )
    # 4. 抬止损：只上不下，也不设在收盘价之上；当天抬高的止损从下一个交易日起生效。
    # 台阶是累积的（成本价 / 第一目标位 / 第二目标位与波段低点下方），取低于收盘的最高一级，
    # 这样最高一级压在收盘之上时，低一级的台阶不会丢。
    steps: list[Decimal | None] = []
    if stage >= 1:
        steps.append(avg_cost)
    if stage >= 2:
        steps.append(plan.get("target1"))
    if stage >= 3:
        steps.append(plan.get("target2"))
        if swing_low is not None and atr is not None:
            steps.append(swing_low - STOP_BELOW_SWING_ATR * atr)
    reachable = [_cent(step) for step in steps if step is not None and _cent(step) < bar["close"]]
    if reachable:
        new_stop = max(reachable)
        if stop is None or new_stop > stop:
            events.append(
                {
                    "event": "stop_raised",
                    "reason": f"止损 {price_text(stop)} → {price_text(new_stop)}",
                    "before": {"stop": stop},
                    "after": {"stop": new_stop},
                }
            )
            stop = new_stop
    return result()


def next_action(*, plan: dict, position: dict | None, unchecked: bool) -> dict:
    """The first applicable rule of spec §7.4 for one open position: unresolved stop hit, a
    full-sale instruction, a target tranche (v3.5), 缺日线, then the stop-order rules."""
    if plan.get("stop_hit_session") is not None and position is not None and position["quantity"] > 0:
        return {
            "kind": "stop_hit_unresolved",
            "text": NEXT_ACTION_TEXT["stop_hit_unresolved"],
            "stop": plan["stop"],
            "reason": None,
        }
    instruction = plan.get("sell_instruction")
    if instruction in ("thesis_broken", "trend_broken"):
        return {
            "kind": "sell_next_open",
            "text": NEXT_ACTION_TEXT["sell_next_open"],
            "stop": None,
            "reason": _SELL_REASON[instruction],
        }
    if instruction == "target":
        # 第三目标位不卖，文案写最后一个产生卖出的目标位（第 1 或第 2）
        return {
            "kind": "target_sell",
            "text": f"下次开盘卖出 {quantity_value(plan['sell_quantity'])} 股（第 {min(plan['stage'], 2)} 目标位）",
            "stop": None,
            "reason": "目标位",
            "sell_quantity": plan["sell_quantity"],
        }
    if unchecked:
        return {"kind": "unchecked", "text": NEXT_ACTION_TEXT["unchecked"], "stop": None, "reason": None}
    confirmed = plan.get("confirmed_stop_order")
    stop = plan["stop"]
    if confirmed is None:
        return {"kind": "stop_order", "text": NEXT_ACTION_TEXT["stop_order"], "stop": stop, "reason": None}
    if stop is not None and confirmed < stop:
        return {
            "kind": "stop_order",
            "text": f"止损单需上调至 {price_text(stop)}（当前挂单 {price_text(confirmed)}）",
            "stop": stop,
            "reason": None,
        }
    if plan.get("stop_quantity_stale") and position is not None:
        return {
            "kind": "stop_order",
            "text": f"止损单数量需改为 {quantity_value(position['quantity'])} 股",
            "stop": stop,
            "reason": None,
        }
    return {"kind": "hold", "text": NEXT_ACTION_TEXT["hold"], "stop": stop, "reason": None}


def replacement(
    *, top_rows: list[dict], pending: list[dict], active_tickers: set[str], replaced_today: bool
) -> dict | None:
    """The once-per-day replacement candidate (spec §6.4). Callers invoke this only when the
    pending cap is full (free_slots == 0); with no pending plan there is no victim, so None.

    The candidate is the best-ranked top-N row without an active plan; the victim is the
    pending plan with today's worst rank (not in the list counts as 10**6), ties broken by
    the earliest created_at. The candidate must rank strictly better than the victim.
    """
    if replaced_today or not pending:
        return None
    candidate = next(
        (row for row in sorted(top_rows, key=lambda row: row["rank"]) if row["ticker"] not in active_tickers), None
    )
    if candidate is None:
        return None
    rank_by_ticker = {row["ticker"]: row["rank"] for row in top_rows}

    def worst_first(plan_row: dict) -> tuple[int, object]:
        return (-rank_by_ticker.get(plan_row["ticker"], 10**6), plan_row["created_at"])

    victim = min(pending, key=worst_first)
    victim_rank = rank_by_ticker.get(victim["ticker"], 10**6)
    if candidate["rank"] >= victim_rank:
        return None
    return {"candidate": candidate["ticker"], "victim_plan_id": victim["id"], "victim_rank": victim_rank}


def free_slots(*, pending_count: int, cap: int) -> int:
    return max(0, cap - pending_count)


def close_outcome(
    *, plan: dict, closed_lots: list[dict], trades: list[dict], sessions_since_stop_hit: int | None
) -> dict:
    """The recorded outcome of a closed plan (spec §8.4): pnl, risk multiple, exit reason,
    stop discipline and whether the first buy was inside the entry zone."""
    quantity = sum((lot["quantity"] for lot in closed_lots), Decimal(0))
    cost = sum((lot["quantity"] * lot["entry_cost_per_share"] for lot in closed_lots), Decimal(0))
    realized = sum((lot["realized_pnl"] for lot in closed_lots), Decimal(0))
    if plan.get("kind") == "adopted":
        r_multiple, r_text = None, "补录，不计"
    else:
        risk_per_share = (
            (cost / quantity - plan["initial_stop"])
            if quantity and plan.get("initial_stop") is not None
            else Decimal(0)
        )
        r_multiple = (
            (realized / quantity / risk_per_share).quantize(Decimal("0.01"), ROUND_HALF_UP) if risk_per_share else None
        )
        r_text = None
    if plan.get("stop_hit_session") is not None:
        exit_reason = "initial_stop" if (plan.get("stage") or 0) == 0 else "trailing_stop"
    elif plan.get("sell_instruction") in ("max_hold", "thesis_broken", "trend_broken", "rotation"):
        exit_reason = plan["sell_instruction"]
    else:
        exit_reason = "manual"
    buys = sorted(
        (t for t in trades if t.get("side") == "buy" and t.get("voided_at") is None),
        key=lambda t: (t["executed_at"], str(t["id"])),
    )
    first_price = buys[0]["price"] if buys else None
    entry_in_zone: bool | None = None
    if first_price is not None and plan.get("entry_low") is not None and plan.get("entry_high") is not None:
        entry_in_zone = plan["entry_low"] <= first_price <= plan["entry_high"]
    return {
        "realized_pnl": realized,
        "realized_pct": realized / cost if cost else None,
        "r_multiple": r_multiple,
        "r_text": r_text,
        "exit_reason": exit_reason,
        "stop_delay_sessions": sessions_since_stop_hit if plan.get("stop_hit_session") is not None else None,
        "entry_in_zone": entry_in_zone,
    }


def split_adjust(plan: dict, factor: Decimal) -> tuple[dict, dict]:
    """Adjust a plan's levels for a split (spec §7.1): prices / factor rounded to cents, ATR /
    factor, shares × factor. Returns (before, after) with only the adjusted keys; the plan
    dict itself is never mutated."""
    price_keys = (
        "entry_low",
        "entry_high",
        "stop",
        "target1",
        "target2",
        "target3",
        "initial_stop",
        "confirmed_stop_order",
    )
    before: dict = {}
    after: dict = {}
    for key, value in plan.items():
        if key in price_keys and value is not None:
            before[key], after[key] = value, _cent(value / factor)
        elif key == "atr" and value is not None:
            before[key], after[key] = value, value / factor
        elif key in ("shares", "sell_quantity", "tranche_shares") and value is not None:
            before[key], after[key] = value, value * factor
    return before, after


def held_sessions(start_session: date, session: date) -> int:
    """Trading sessions strictly after the start session through `session`."""
    return len(trading_days_between(start_session + timedelta(days=1), session))


def deviations(*, plan: dict, price: Decimal, quantity: Decimal) -> list[str]:
    """One sentence per recorded-trade deviation from the plan (spec §6.5)."""
    out: list[str] = []
    low, high = plan.get("entry_low"), plan.get("entry_high")
    if low is not None and high is not None and not low <= price <= high:
        out.append(f"成交价 {price} 不在入场区间 {low}–{high}")
    shares = plan.get("shares")
    if shares is not None and quantity > shares:
        out.append(f"买入 {quantity} 股，多于计划的 {shares} 股")
    return out
