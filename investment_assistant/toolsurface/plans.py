"""Plan-line write tools (spec §7.2, §7.3, §9.3): holding review and summary, plus the chat-only stop-order,
raise-stop and cancel tools. All writes are host-validated; user-facing writes restate first and are
idempotent by ``request_id`` stored in ``v3_plan_events.refs``."""

from __future__ import annotations

from decimal import Decimal

from investment_assistant.core.texts import price_text, quantity_value
from investment_assistant.data import repo as data_repo
from investment_assistant.execution.positions import PositionError, build
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.toolsurface.env import ToolEnv
from investment_assistant.toolsurface.validation import (
    confirmed_flag,
    note_text,
    number_arg,
    plan_view,
    text_arg,
)

HOLDING_VERDICTS = ("holds", "broken", "unknown")


def _plan_or_error(conn, plan_id) -> dict:
    if not isinstance(plan_id, int) or isinstance(plan_id, bool):
        raise ValueError("invalid_argument: plan_id 必须是整数")
    plan = plan_repo.plan(conn, plan_id)
    if plan is None:
        raise ValueError("unknown_plan")
    return plan


def _known_refs(conn, env: ToolEnv, refs, *, required: bool = False) -> list[str]:
    checked = [ref for ref in (refs or [])]
    if any(not isinstance(ref, str) for ref in checked):
        raise ValueError("invalid_argument: refs 类型不符")
    known = facts_repo.tool_call_refs(conn, env.agent_session)
    if any(ref not in known for ref in checked) or (required and not checked):
        raise ValueError("invalid_refs")
    return checked


def _replayed_event(conn, plan_id: int, request_id: str, event: str) -> dict | None:
    """同一 request_id 已写过该事件：幂等重放，返回当时的事件行。"""
    for row in plan_repo.events(conn, plan_id):
        if row["event"] == event and request_id in (row["refs"] or []):
            return row
    return None


def save_holding_review(
    env: ToolEnv, *, plan_id, verdict: str, reasons: str, counter: str = "", refs: list | None = None
) -> dict:
    """持仓复查（spec §9.3 第 1 项）：只对 open；broken 由宿主转成下次开盘卖出（spec §7.4）。"""
    if verdict not in HOLDING_VERDICTS:
        raise ValueError("invalid_verdict")
    if not isinstance(reasons, str) or not 1 <= len(reasons) <= 2000:
        raise ValueError("invalid_argument: reasons 需为 1–2000 字")
    if not isinstance(counter, str):
        raise ValueError("invalid_argument: counter 必须是字符串")

    def _work(conn):
        plan = _plan_or_error(conn, plan_id)
        if plan["status"] != "open":
            raise ValueError("not_open")
        checked = _known_refs(conn, env, refs, required=(verdict == "broken"))
        review = plan_repo.upsert_holding_review(
            conn,
            {
                "plan_id": plan_id,
                "session": env.session,
                "verdict": verdict,
                "reasons": reasons,
                "counter": counter,
                "refs": checked,
                "agent_session": env.agent_session,
            },
        )
        if verdict == "broken" and plan["sell_instruction"] in (None, "target"):
            superseded = plan["sell_instruction"] == "target"
            before = {"sell_instruction": plan["sell_instruction"], "sell_quantity": plan["sell_quantity"]}
            fields = {"sell_instruction": "thesis_broken"}
            if superseded:  # 卖出全部取代分批卖出：指令与数量同一条 UPDATE 改（库约束）
                fields["sell_quantity"] = None
            plan = plan_repo.update_plan(conn, plan_id, **fields)
            plan_repo.insert_event(
                conn,
                {
                    "plan_id": plan_id,
                    "session": env.session,
                    "event": "sell_instruction",
                    "reason": "论点失效，卖出全部" if superseded else "论点失效",
                    "before": before if superseded else {},
                    "after": {"sell_instruction": "thesis_broken"},
                    "source": "agent",
                    "refs": checked,
                },
            )
        return {"review": review, "plan": plan_view(plan)}

    return env.write(_work)


def save_summary(env: ToolEnv, *, text: str) -> dict:
    """一句话总结（spec §9.3 第 4 项）：写当天的简报行，1–300 字。"""
    if not isinstance(text, str) or not 1 <= len(text) <= 300:
        raise ValueError("invalid_argument: text 需为 1–300 字")

    def _work(conn):
        if plan_repo.brief(conn, env.session) is None:
            plan_repo.upsert_brief(conn, {"session": env.session, "status": "draft"})
        return plan_repo.update_brief(conn, env.session, summary=text)

    return env.write(_work)


def _held_quantity(conn, env: ToolEnv, ticker: str) -> Decimal | None:
    """当前持仓股数（FIFO 之后）；没有持仓或无法核算时为 None。"""
    trades = facts_repo.list_trades(conn, ticker)
    try:
        position = build(trades, splits=data_repo.split_events(conn, ticker, cutoff_at=env.cutoff_at))["position"]
    except PositionError:
        return None
    return None if position is None else position["quantity"]


def confirm_stop_order(env: ToolEnv, *, plan_id, price, request_id, confirmed) -> dict:
    """确认已挂止损单（spec §7.2）：挂单价必须等于计划当前止损；v3.3 起同时记下当前持仓股数，
    并清掉「止损单数量待改」标记（部分卖出之后，spec §6.6）。"""
    request_id = text_arg(request_id, "request_id")
    if not confirmed_flag(confirmed):

        def _peek(conn):
            plan = _plan_or_error(conn, plan_id)
            return plan, _held_quantity(conn, env, plan["ticker"])

        plan, held = env.read(_peek)
        shares = f"，持仓 {quantity_value(held)} 股" if held is not None else ""
        return {"write": False, "preview": f"将确认 {plan['ticker']} 的止损单挂单价 {plan['stop']}{shares}。确认后写入。"}

    def _work(conn):
        plan = _plan_or_error(conn, plan_id)
        if plan["status"] != "open":
            raise ValueError("not_open")
        replay = _replayed_event(conn, plan_id, request_id, "stop_order_confirmed")
        if replay is not None:
            return {"plan": plan_view(plan_repo.plan(conn, plan_id)), "event": replay, "replay": True}
        amount = number_arg(price, "price")
        if plan["stop"] is None or amount != plan["stop"]:
            raise ValueError(f"stop_mismatch: 挂单价需等于当前止损 {plan['stop']}")
        plan = plan_repo.update_plan(conn, plan_id, confirmed_stop_order=amount, stop_quantity_stale=False)
        held = _held_quantity(conn, env, plan["ticker"])
        shares = f"，数量 {quantity_value(held)} 股" if held is not None else ""
        event = plan_repo.insert_event(
            conn,
            {
                "plan_id": plan_id,
                "session": env.session,
                "event": "stop_order_confirmed",
                "reason": f"已确认挂单，价位 {amount}{shares}",
                "before": {},
                "after": {"confirmed_stop_order": amount, "stop_quantity_stale": False},
                "source": "user",
                "refs": [request_id],
            },
        )
        return {"plan": plan_view(plan), "event": event}

    return env.write(_work)


def raise_stop(env: ToolEnv, *, plan_id, stop, request_id, confirmed) -> dict:
    """调高止损（spec §7.3 第 2 条）：只对 open；新值必须高于当前止损且低于最新收盘。"""
    request_id = text_arg(request_id, "request_id")
    if not confirmed_flag(confirmed):

        def _peek(conn):
            plan = _plan_or_error(conn, plan_id)
            return plan

        plan = env.read(_peek)
        return {"write": False, "preview": f"将把 {plan['ticker']} 的止损从 {plan['stop']} 上调。确认后写入。"}
    amount = number_arg(stop, "stop")

    def _work(conn):
        plan = _plan_or_error(conn, plan_id)
        if plan["status"] != "open":
            raise ValueError("not_open")
        replay = _replayed_event(conn, plan_id, request_id, "stop_raised")
        if replay is not None:
            return {"plan": plan_view(plan_repo.plan(conn, plan_id)), "event": replay, "replay": True}
        bars = data_repo.read_bars(conn, plan["ticker"], env.session, cutoff_at=env.cutoff_at)
        if not bars:
            raise ValueError("no_bars")
        last_close = Decimal(str(bars[-1]["close"]))
        if plan["stop"] is not None and amount <= plan["stop"]:
            raise ValueError("stop_not_higher: 止损只上调，不下调")
        if amount >= last_close:
            raise ValueError(f"stop_above_close: 止损需低于最新收盘 {last_close}")
        before = {"stop": plan["stop"]}
        plan = plan_repo.update_plan(conn, plan_id, stop=amount)
        event = plan_repo.insert_event(
            conn,
            {
                "plan_id": plan_id,
                "session": env.session,
                "event": "stop_raised",
                "reason": f"用户上调止损 {price_text(before['stop'])} → {price_text(amount)}",
                "before": before,
                "after": {"stop": amount},
                "source": "user",
                "refs": [request_id],
            },
        )
        return {"plan": plan_view(plan), "event": event}

    return env.write(_work)


def cancel_plan(env: ToolEnv, *, plan_id, request_id, confirmed, reason: str = "") -> dict:
    """取消待入场计划（spec §10）：用户在对话或页面发起。"""
    request_id = text_arg(request_id, "request_id")
    reason_text = note_text(reason)
    if not confirmed_flag(confirmed):
        suffix = f"（原因：{reason_text}）" if reason_text else ""
        return {"write": False, "preview": f"将取消计划 {plan_id}{suffix}。确认后写入。"}

    def _work(conn):
        plan = _plan_or_error(conn, plan_id)
        replay = _replayed_event(conn, plan_id, request_id, "cancelled")
        if replay is not None:
            return {"plan": plan_view(plan_repo.plan(conn, plan_id)), "event": replay, "replay": True}
        if plan["status"] != "pending":
            raise ValueError("not_pending")
        text = reason_text or "用户取消"
        plan = plan_repo.update_plan(conn, plan_id, status="cancelled", ended_session=env.session, end_reason=text)
        event = plan_repo.insert_event(
            conn,
            {
                "plan_id": plan_id,
                "session": env.session,
                "event": "cancelled",
                "reason": text,
                "before": {"status": "pending"},
                "after": {"status": "cancelled"},
                "source": "user",
                "refs": [request_id],
            },
        )
        return {"plan": plan_view(plan), "event": event}

    return env.write(_work)
