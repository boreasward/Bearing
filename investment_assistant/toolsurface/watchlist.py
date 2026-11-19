"""Watchlist write tools (v3.5 spec §5.1): chat-only confirmed writes to ``watchlist_items``. Adding refuses past the
cap and stores the industry and the chain note; removing refuses a held stock and voids a pending plan."""

from __future__ import annotations

from investment_assistant import db
from investment_assistant.data import repo as data_repo
from investment_assistant.execution.positions import PositionError, build
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.toolsurface.env import ToolEnv
from investment_assistant.toolsurface.validation import confirmed_flag, normalize_ticker, note_text, text_arg

REMOVE_REASON = "移出关注名单"


def _active(conn, ticker: str) -> bool:
    row = conn.execute("SELECT 1 FROM watchlist_items WHERE ticker = %s AND status = 'active'", (ticker,)).fetchone()
    return row is not None


def watchlist_add(
    env: ToolEnv,
    *,
    ticker: str,
    request_id: str,
    confirmed,
    thesis: str = "",
    industry: str = "",
    chain_note: str = "",
) -> dict:
    """把一只股票加进关注名单，记行业、供应链位置与关注理由；先复述，confirmed 为真才写，名单满了拒绝。"""
    ticker = normalize_ticker(ticker)
    request_id = text_arg(request_id, "request_id")
    thesis_text = note_text(thesis).strip()
    industry_text = note_text(industry).strip()
    chain_text = note_text(chain_note).strip()
    if not confirmed_flag(confirmed):
        parts = [
            f"{label}：{text}"
            for label, text in (("行业", industry_text), ("链条位置", chain_text), ("论点", thesis_text))
            if text
        ]
        suffix = f"（{'；'.join(parts)}）" if parts else ""
        return {"write": False, "preview": f"将把 {ticker} 加入关注名单{suffix}。确认后写入。"}
    cap = env.cfg.v3.watch_cap

    def _work(conn):
        if not _active(conn, ticker) and db.count_watchlist_items(conn) >= cap:
            raise ValueError(f"watch_cap: 关注名单已满（{cap} 只）")
        fields = {
            key: text
            for key, text in (("thesis", thesis_text), ("industry", industry_text), ("chain_note", chain_text))
            if text
        }
        return {"item": db.upsert_watchlist_item(conn, ticker=ticker, status="active", **fields)}

    return env.write(_work)


def _blockers(conn, env: ToolEnv, ticker: str) -> dict | None:
    """The pending plan of the stock (voided with the removal); a holding raises ``holding_exists``."""
    plan = plan_repo.active_plan(conn, ticker)
    if plan is not None and plan["status"] == "open":
        raise ValueError("holding_exists: 这只股票有持仓，不能移出关注名单")
    try:
        position = build(
            facts_repo.list_trades(conn, ticker), splits=data_repo.split_events(conn, ticker, cutoff_at=env.cutoff_at)
        )["position"]
    except PositionError:
        position = None
    if position is not None:
        raise ValueError("holding_exists: 这只股票有持仓，不能移出关注名单")
    return plan


def watchlist_remove(env: ToolEnv, *, ticker: str, request_id: str, confirmed) -> dict:
    """把一只股票移出关注名单；先复述，confirmed 为真才写。有持仓拒绝；有待入场计划则一并作废。"""
    ticker = normalize_ticker(ticker)
    request_id = text_arg(request_id, "request_id")
    if not confirmed_flag(confirmed):
        pending = env.read(lambda conn: _blockers(conn, env, ticker))
        extra = f"，并作废它的待入场计划 {pending['id']}" if pending is not None else ""
        return {"write": False, "preview": f"将把 {ticker} 从关注名单移除{extra}。确认后写入。"}

    def _work(conn):
        pending = _blockers(conn, env, ticker)
        if pending is not None:
            plan_repo.update_plan(
                conn, pending["id"], status="invalidated", ended_session=env.session, end_reason=REMOVE_REASON
            )
            plan_repo.insert_event(
                conn,
                {
                    "plan_id": pending["id"],
                    "session": env.session,
                    "event": "invalidated",
                    "reason": REMOVE_REASON,
                    "before": {"status": "pending"},
                    "after": {"status": "invalidated"},
                    "source": "user",
                    "refs": [request_id],
                },
            )
        result = db.delete_watchlist_item(conn, ticker)
        return {**result, "plan_voided": None if pending is None else pending["id"]}

    return env.write(_work)
