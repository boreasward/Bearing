"""GET /api/today：今日操作与账户条（spec §12）。由当前状态直接算；没有运行记录时页面照常
打开（session=null、actions=[]），账户条仍按已有账本显示。"""

from __future__ import annotations

from datetime import UTC, date, datetime
from decimal import Decimal

from fastapi import APIRouter

import investment_assistant.core.market as market_profile
from investment_assistant.api import deps
from investment_assistant.config import AssistantConfig, load_config
from investment_assistant.core.texts import money_value
from investment_assistant.data.calendar import CalendarNotCovered
from investment_assistant.facts import plan_repo, research_repo
from investment_assistant.facts.account import account_view
from investment_assistant.facts.rotation import exposure_row
from investment_assistant.facts.view import plan_actions, tomorrow_view

router = APIRouter(prefix="/api")


def _account_row(conn, *, session: date | None, cutoff_at: datetime, cfg: AssistantConfig) -> dict:
    """账户条的七个字段（接口契约表，v3.3 加 exposure）：金额 Decimal，序列化成字符串。没有运行记录时
    session 为 None——read_bars 的 end_date 与 NULL 比较恒为假，等于没有收盘价。"""
    ledger = account_view(
        conn,
        session=session,  # type: ignore[arg-type]  # None 即“不取日线”
        cutoff_at=cutoff_at,  # type: ignore[arg-type]  # None 即“不取日线”
    )["ledger"]
    unrealized = sum(
        (row["unrealized_pnl"] for row in ledger["positions"] if row["unrealized_pnl"] is not None), Decimal(0)
    )
    return {  # 页面原样显示这些字符串：金额取到分（core.texts.money_value）
        "cash": money_value(ledger["cash"]),
        "equity": money_value(ledger["equity"]),
        "unrealized_pnl": money_value(unrealized),
        "realized_pnl": money_value(ledger["realized_pnl"]),
        "cash_negative": ledger["cash_negative"],
        "notes": ledger["notes"],
        "exposure": deps.exposure_payload(
            exposure_row(conn, session=session, cutoff_at=cutoff_at, cfg=cfg)  # type: ignore[arg-type]  # None 即“不取日线”
        ),
    }


def _counts(conn, actions: list) -> dict:
    return {
        "actions": len(actions),
        "holdings": len(plan_repo.plans_by_status(conn, ("open",))),
        "pending": len(plan_repo.plans_by_status(conn, ("pending",))),
        "watching": len(research_repo.research_by_status(conn, ("watching",))),
    }


NO_RUN_LINE = "还没有运行记录，没有开盘前清单。"  # 不能用「没有需要在开盘前处理的事项」：可能有待入场计划，只是没有运行记录


def _tomorrow(conn, env, actions: list[dict]) -> dict:
    """A 股的「明天开盘前」：日历覆盖不到明天时页面照常打开，只给一句说明。``actions`` 是本次请求已算好的操作全表。"""
    try:
        return tomorrow_view(  # type: ignore[return-value]
            conn, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg, actions=actions
        )
    except CalendarNotCovered as exc:
        return {"lines": [f"明天开盘前的事项没有列出：{exc}"], "rows": [], "unchanged_stops": 0}


@router.get("/today")
def get_today():
    now = datetime.now(UTC)
    cn = market_profile.current().code != "us"  # 只有 A 股多 tomorrow 键，美股的返回不变
    try:
        env = deps.web_env(now=now)
    except ValueError:  # no_run：页面照常打开，没有运行记录时今日操作为空
        def _empty(conn):
            payload = {
                "session": None,
                "cutoff_at": now,
                "actions": [],
                "counts": _counts(conn, []),
                "account": _account_row(conn, session=None, cutoff_at=now, cfg=load_config()),
            }
            if cn:
                payload["tomorrow"] = {"lines": [NO_RUN_LINE], "rows": [], "unchanged_stops": 0}
            return payload

        return deps.ok(deps.read_tx(_empty))

    def _read(conn):
        table = plan_actions(conn, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg)  # 一次请求只算一次
        actions = [row for row in table if row["kind"] != "hold"]  # 与 today_actions 同一过滤：继续持有不进今日操作
        payload = {
            "session": env.session,
            "cutoff_at": env.cutoff_at,
            "actions": actions,
            "counts": _counts(conn, actions),
            "account": _account_row(conn, session=env.session, cutoff_at=env.cutoff_at, cfg=env.cfg),
        }
        if cn:
            payload["tomorrow"] = _tomorrow(conn, env, table)
        return payload

    return deps.ok(env.read(_read))
