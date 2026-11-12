"""The "tomorrow before the open" section of the A-share brief (v3.4): pure assembly of the buy,
sell and conditional-order lines from rows the host collected. No SQL; the calendar is the current
market's. Prices use ``price_text``, quantities ``quantity_value``.
"""

from __future__ import annotations

from datetime import date
from typing import Any

from investment_assistant.core.texts import price_text, quantity_value
from investment_assistant.data.calendar import add_trading_days, trading_days_between

EMPTY_LINE = "没有需要在开盘前处理的事项。"


def _with_plan_id(row: dict[str, Any], source: dict[str, Any]) -> dict[str, Any]:
    if "plan_id" in source:
        row["plan_id"] = source["plan_id"]
    return row


def _qty(value) -> str:
    return f"{quantity_value(value):f}"


def build(*, session: date, pending: list[dict], sells: list[dict], stops: list[dict]) -> dict:
    nxt = add_trading_days(session, 1)
    rows: list[dict[str, Any]] = []

    for plan in pending:
        shares = plan.get("shares")
        if not shares:
            continue
        window = trading_days_between(plan["valid_from"], plan["valid_until"])
        if nxt not in window:
            continue
        limit = price_text(plan["entry_high"])
        text = f"买入 {plan['ticker']} 限价 {limit} {shares} 股（计划第 {window.index(nxt) + 1}/{len(window)} 天）"
        rows.append(
            _with_plan_id(
                {"kind": "buy", "ticker": plan["ticker"], "text": text, "limit": limit, "shares": str(shares)}, plan
            )
        )

    for sell in sells:
        quantity = _qty(sell["quantity"])
        text = f"卖出 {sell['ticker']} 开盘卖出 {quantity} 股（原因：{sell['reason']}）"
        rows.append(_with_plan_id({"kind": "sell", "ticker": sell["ticker"], "text": text, "quantity": quantity}, sell))

    unchanged = 0
    for stop in stops:
        ticker, price, quantity = stop["ticker"], price_text(stop["stop"]), _qty(stop["quantity"])
        confirmed, confirmed_quantity = stop.get("confirmed_stop_order"), stop.get("confirmed_stop_quantity")
        changed = False
        if confirmed is None:
            text = f"条件单 {ticker} 新设 止损 {price} {quantity} 股"
            rows.append(
                _with_plan_id({"kind": "stop_set", "ticker": ticker, "text": text, "stop": price, "quantity": quantity}, stop)
            )
            continue
        if confirmed < stop["stop"]:
            text = f"条件单 {ticker} 上调 止损 {price_text(confirmed)} → {price}"
            rows.append(
                _with_plan_id({"kind": "stop_raise", "ticker": ticker, "text": text, "stop": price, "quantity": quantity}, stop)
            )
            changed = True
        if confirmed_quantity is not None and confirmed_quantity != stop["quantity"]:
            text = f"条件单 {ticker} 改数量 {_qty(confirmed_quantity)} → {quantity} 股"
            rows.append(
                _with_plan_id({"kind": "stop_qty", "ticker": ticker, "text": text, "stop": price, "quantity": quantity}, stop)
            )
            changed = True
        if not changed:
            unchanged += 1

    lines = [row["text"] for row in rows]
    if unchanged:
        lines.append(f"没有变化的条件单：{unchanged} 张")
    if not lines:
        lines = [EMPTY_LINE]
    return {"rows": rows, "lines": lines, "unchanged_stops": unchanged}
