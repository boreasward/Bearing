"""Everything the brief needs, assembled from the database (spec §11; v3.5 spec §5.8): the ``view`` dict that
``facts.brief.render_brief`` consumes, plus ``today_actions`` shared by the brief, the page and the stop-order
discipline. Host facts plus whatever the agent already saved today — no model, no rendering here.

``run`` is the day's run row (or the dict the job passes before inserting it): it must carry ``market`` and
``coverage``, and may carry ``checkups`` (the job does; later callers' rows don't, in which case they are read from
the run persisted for the session)."""

from __future__ import annotations

import logging
from datetime import date, datetime
from decimal import Decimal
from zoneinfo import ZoneInfo

from investment_assistant.analysis.checkup import TREND_TEXT
from investment_assistant.analysis.signals import HOLD_KINDS, SIGNAL_TEXT
from investment_assistant.config import AssistantConfig
from investment_assistant.core.texts import quantity_value
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days, trading_days_between
from investment_assistant.execution.plan_levels import cent
from investment_assistant.execution.plan_line import next_action
from investment_assistant.execution.positions import PositionError, build
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts.backtest_view import no_run_reference, plan_reference, visible_run
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.account import account_view
from investment_assistant.facts.agenda import agenda
from investment_assistant.facts.checkups import OUTCOME_TEXT, watch_items
from investment_assistant.facts.exposure import exposure_row
from investment_assistant.facts.holdings import holdings_view

_BEIJING = ZoneInfo("Asia/Shanghai")
log = logging.getLogger(__name__)

# spec §7.4 的次序：第 1–4 条进「今日操作」，第 5 条（继续持有）不进；v3.5：目标位卖出排在全部卖出指令之后、缺日线之前
ACTION_ORDER = {"stop_hit_unresolved": 0, "sell_next_open": 1, "target_sell": 2, "unchecked": 3, "stop_order": 4}
ENDED_EVENTS = ("expired", "invalidated", "replaced", "cancelled", "closed")
HOLDING_EVENTS = (
    "stop_hit",
    "target_hit",
    "target2_hit",
    "target3_hit",
    "stop_raised",
    "sell_instruction",
    "stop_quantity_stale",
    "weakening",
)
NO_STOP_TEXT = "缺日线，未能给出止损"  # 补录计划还没算出止损（spec §6.6）
WEAKENING_TEXT = SIGNAL_TEXT["weakening"]
WEAKENING_SESSIONS = 10  # 形态走弱的预警，事件之后挂几个交易日


def plan_actions(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> list[dict]:
    """每只未平仓持仓「下一个交易日的操作」全表（spec §7.4 五条，含第 5 条「继续持有」，v3.5 起多一条目标位卖出）。

    简报持仓段、Discord 推送与 get_positions 的持仓行都取这张全表；「今日操作」用 :func:`today_actions` 的过滤视图。"""
    del cfg  # 目前无需配置；签名留给页面与简报共用
    by_ticker: dict[str, list[dict]] = {}
    for trade in facts_repo.list_trades(conn):
        by_ticker.setdefault(trade["ticker"], []).append(trade)
    actions: list[dict] = []
    for plan in plan_repo.plans_by_status(conn, ("open",)):
        ticker = plan["ticker"]
        if ticker not in by_ticker:
            continue
        splits = data_repo.split_events(conn, ticker, cutoff_at=cutoff_at)
        try:
            position = build(by_ticker[ticker], splits=splits)["position"]
        except PositionError:
            continue  # 无法核算的持仓不进今日操作
        if position is None:
            continue
        bars = data_repo.read_bars(conn, ticker, session, cutoff_at=cutoff_at)
        unchecked = not bars or bars[-1]["price_date"] != session
        if plan["stop"] is None:
            action = {"kind": "unchecked", "text": NO_STOP_TEXT, "stop": None, "reason": None}
        else:
            # 给用户看的止损价取到分：库里 NUMERIC(18,6) 的 98.000000 应显示为 98.00
            shown = dict(plan)
            shown["stop"] = cent(plan["stop"])
            if shown.get("confirmed_stop_order") is not None:
                shown["confirmed_stop_order"] = cent(shown["confirmed_stop_order"])
            action = next_action(plan=shown, position=position, unchecked=unchecked)
        actions.append(
            {
                "plan_id": plan["id"],
                "ticker": ticker,
                "kind": action["kind"],
                "text": action["text"],
                "stop": action["stop"],
                "quantity": quantity_value(position["quantity"]),
                "reason": action["reason"],
                "sell_quantity": quantity_value(plan["sell_quantity"]) if action["kind"] == "target_sell" else None,
                "stale_quantity": bool(plan["stop_quantity_stale"]),
            }
        )
    actions.sort(key=lambda row: ACTION_ORDER.get(row["kind"], len(ACTION_ORDER)))
    return actions


def today_actions(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> list[dict]:
    """每只未平仓持仓「下一个交易日的操作」（spec §7.4 第 1–4 条），按规则次序排序。

    第 5 条（继续持有）不进「今日操作」，但持仓行仍带它。"""
    return [row for row in plan_actions(conn, session=session, cutoff_at=cutoff_at, cfg=cfg) if row["kind"] != "hold"]


def actions_by_ticker(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> dict[str, dict]:
    """持仓行的操作表（含「继续持有」）：ticker -> {kind, text, stop, reason, sell_quantity, stale_quantity}。"""
    return {
        row["ticker"]: {
            "kind": row["kind"],
            "text": row["text"],
            "stop": row["stop"],
            "reason": row["reason"],
            "sell_quantity": row["sell_quantity"],
            "stale_quantity": row["stale_quantity"],
        }
        for row in plan_actions(conn, session=session, cutoff_at=cutoff_at, cfg=cfg)
    }


def _weakening_in_force(conn, plan_id: int, session: date) -> bool:
    """The 形态走弱 warning stays on a holding for ``WEAKENING_SESSIONS`` sessions after its ``weakening`` event
    (the holding check shows every day whether there is a warning, and the event itself is written once)."""
    days = [event["session"] for event in plan_repo.events(conn, plan_id) if event["event"] == "weakening"]
    return any(day <= session <= add_trading_days(day, WEAKENING_SESSIONS) for day in days)


def _changes(conn, session: date) -> dict:
    """当天事件拼成「和昨天比变了什么」的几组句子（spec §11 第 2 段）。"""
    plan_tickers: dict[int, str] = {}

    def ticker_of(plan_id: int) -> str:
        if plan_id not in plan_tickers:
            row = plan_repo.plan(conn, plan_id)
            plan_tickers[plan_id] = row["ticker"] if row is not None else "?"
        return plan_tickers[plan_id]

    new_plans, ended_plans, holding_changes = [], [], []
    for event in plan_repo.events_on(conn, session):
        ticker = ticker_of(event["plan_id"])
        if event["event"] in ("created", "adopted"):
            new_plans.append(f"新计划 {ticker}：{event['reason']}")
        elif event["event"] in ENDED_EVENTS:
            ended_plans.append(f"结束 {ticker}：{event['reason']}")
        elif event["event"] in HOLDING_EVENTS:
            holding_changes.append(f"{ticker} {event['reason']}")
    return {"new_plans": new_plans, "ended_plans": ended_plans, "holding_changes": holding_changes}


def _checkup_rows(conn, session: date, run: dict) -> list[dict]:
    """The day's check-up bodies: the ones the job passes, else those stored for the session's run."""
    rows = run.get("checkups")
    if rows is None:
        latest = facts_repo.latest_run(conn, session)
        rows = [row["body"] for row in checkup_repo.checkups(conn, latest["run_id"])] if latest is not None else []
    return list(rows)


def _trend_changes(conn, session: date, today: list[dict]) -> tuple[list[str], bool]:
    """「AAAA 趋势：上升 → 横盘」各一句：与上一个有成功运行记录的交易日比，两天都判得出趋势且变了的股票。"""
    previous_run = facts_repo.previous_ok_run(conn, before=session)
    if previous_run is None:
        return [], True
    before = {row["ticker"]: row["trend"] for row in checkup_repo.checkups(conn, previous_run["run_id"])}
    lines = []
    for row in today:
        old = before.get(row["ticker"])
        if row["status"] == "ok" and old not in (None, "insufficient") and old != row["trend"]:
            lines.append(f"{row['ticker']} 趋势：{TREND_TEXT[old]} → {row['trend_text']}")
    return lines, False


def _nearest(levels: dict, close: Decimal, side: str) -> dict | None:
    items = levels.get(side) or []
    if not items:
        return None
    level = items[0]
    price = Decimal(level["price"])
    return {"price": level["price"], "text": level["text"], "pct": (price - close) / close if close else None}


def _signal_rows(conn, session: date) -> list[dict]:
    """The day's buy signals, one row per ticker: kinds, the outcome so far and the plan it became."""
    by_ticker: dict[str, list[dict]] = {}
    for row in checkup_repo.signals_on(conn, session):
        if row["kind"] in checkup_repo.BUY_KINDS:
            by_ticker.setdefault(row["ticker"], []).append(row)
    order = checkup_repo.BUY_KINDS.index
    rows = []
    for ticker, found in sorted(by_ticker.items()):
        found.sort(key=lambda row: order(row["kind"]))
        first = found[0]
        rows.append(
            {
                "ticker": ticker,
                "kinds": [row["kind"] for row in found],
                "kind_texts": [SIGNAL_TEXT[row["kind"]] for row in found],
                "close": first["close"],
                "stop": first["stop"],
                "outcome": first["outcome"],
                "outcome_text": OUTCOME_TEXT.get(first["outcome"]) if first["outcome"] else None,
                "reason": first["outcome_reason"],
                "plan_id": first["plan_id"],
            }
        )
    return rows


def _watch_rows(checkups: list[dict], items: dict[str, dict]) -> list[dict]:
    """关注名单一览，一行一只：有信号的在前，持仓其次，其余按离最近关键价位由近到远。"""
    rows = []
    for body in checkups:
        close = Decimal(body["close"]) if body.get("close") else None
        above = _nearest(body["levels"], close, "above") if close else None
        below = _nearest(body["levels"], close, "below") if close else None
        gaps = [abs(side["pct"]) for side in (above, below) if side is not None and side["pct"] is not None]
        buy = [s for s in body["signals"] if s["kind"] in checkup_repo.BUY_KINDS]
        rows.append(
            {
                "ticker": body["ticker"],
                "role": body["role"],
                "industry": (items.get(body["ticker"]) or {}).get("industry"),
                "status": body["status"],
                "trend": body["trend"],
                "trend_text": body["trend_text"],
                "signals": [s["text"] for s in buy],
                "has_signal": bool(buy),
                "above": above,
                "below": below,
                "gap": min(gaps) if gaps else None,
            }
        )
    rows.sort(
        key=lambda row: (
            not row["has_signal"],
            row["role"] != "holding",
            row["gap"] is None,
            row["gap"] if row["gap"] is not None else Decimal(0),
            row["ticker"],
        )
    )
    return rows


def _stats_rows(conn, cfg: AssistantConfig) -> list[dict]:
    """信号计分表：三种买入信号一直列出（不足 10 次写「样本不足」），持仓信号有记录才列。"""
    found: dict[str, dict] = {}
    for row in checkup_repo.signal_stats(conn):
        item = found.setdefault(row["kind"], {"kind": row["kind"], "count": row["count"], "horizons": {}})
        item["horizons"][str(row["horizon"])] = {"n": row["n"], "wins": row["wins"], "mean": row["mean"]}
    out = []
    for kind in (*checkup_repo.BUY_KINDS, *(k for k in HOLD_KINDS if k in found)):
        item = found.get(kind, {"kind": kind, "count": 0, "horizons": {}})
        out.append(
            {
                **item,
                "text": SIGNAL_TEXT[kind],
                "sufficient": item["count"] >= cfg.v3.signal_min_sample,
                "horizons": {
                    str(h): item["horizons"].get(str(h), {"n": 0, "wins": 0, "mean": None})
                    for h in cfg.v3.signal_horizons
                },
            }
        )
    return out


def _guarded(conn, fn, fallback):
    """``fn()`` in its own savepoint: whatever it raises (a failed SQL statement included) rolls back only itself and
    gives ``fallback``, so the backtest can never abort the brief or leave the daily job's transaction aborted."""
    try:
        with conn.transaction():
            return fn()
    except Exception as exc:  # noqa: BLE001 - the history reference is optional; the brief must still be written
        log.warning("the backtest reference was left out of the brief: %s", exc)
        return fallback


def brief_view(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig, run: dict) -> dict:
    """``render_brief`` 的全部输入；agent 已保存的结论（复查、信号结果、一句话）一并带入。"""
    run = run or {}
    market = run.get("market") or {}
    cov = run.get("coverage") or {}
    checkups = _checkup_rows(conn, session, run)
    trend_lines, first_run = _trend_changes(conn, session, checkups)

    active = plan_repo.plans_by_status(conn, ("pending", "open"))
    trades = facts_repo.list_trades(conn)
    closes: dict[str, float] = {}
    splits: dict[str, list] = {}
    for ticker in sorted({trade["ticker"] for trade in trades}):
        bars = data_repo.read_bars(conn, ticker, session, cutoff_at=cutoff_at)
        if bars:
            closes[ticker] = bars[-1]["close"]
        splits[ticker] = data_repo.split_events(conn, ticker, cutoff_at=cutoff_at)
    plans_map = {plan["ticker"]: dict(plan) for plan in active}
    actions = actions_by_ticker(conn, session=session, cutoff_at=cutoff_at, cfg=cfg)
    holdings = holdings_view(trades, closes=closes, plans=plans_map, splits=splits, actions=actions)
    reviews = plan_repo.holding_reviews(conn, session)
    plans_by_id = {plan["id"]: plan for plan in active}
    trend_of = {body["ticker"]: body for body in checkups}
    for row in holdings:
        plan = plans_by_id.get(row.get("plan_id"))
        if plan is None:
            continue
        stage = plan["stage"] or 0
        target = plan.get(f"target{stage + 1}") if stage < 3 else None
        last_close = row.get("last_close")
        row["stage"] = stage
        row["next_target"] = (
            {
                "number": stage + 1,
                "price": target,
                "pct": float(target) / last_close - 1 if last_close else None,
            }
            if target is not None
            else None
        )
        body = trend_of.get(plan["ticker"])
        row["trend_text"] = body["trend_text"] if body and body["status"] == "ok" else None
        row["warning"] = WEAKENING_TEXT if _weakening_in_force(conn, plan["id"], session) else None
        if plan["id"] in reviews:
            review = reviews[plan["id"]]
            row["review"] = {"verdict": review["verdict"], "reasons": review["reasons"]}
        earnings = data_repo.latest_earnings(conn, plan["ticker"], cutoff_at=cutoff_at)
        if earnings is not None and earnings.get("status") == "known" and earnings.get("earnings_date"):
            row["earnings_note"] = f"财报日 {earnings['earnings_date']:%m-%d}"

    account = account_view(conn, session=session, cutoff_at=cutoff_at)
    ledger = account["ledger"]
    has_account = ledger["cash"] is not None or ledger["positions"] or ledger["realized_pnl"]
    unrealized = sum(
        (row["unrealized_pnl"] for row in ledger["positions"] if row["unrealized_pnl"] is not None), Decimal(0)
    )
    account_row = (
        {
            "cash": ledger["cash"],
            "equity": ledger["equity"],
            "unrealized_pnl": unrealized,
            "realized_pnl": ledger["realized_pnl"],
            "cash_negative": ledger["cash_negative"],
            "notes": ledger["notes"],
            "exposure": exposure_row(conn, session=session, cutoff_at=cutoff_at, cfg=cfg),
        }
        if has_account
        else None
    )

    day_agenda = agenda(conn, session=session, cfg=cfg, cutoff_at=cutoff_at)
    signals = _signal_rows(conn, session)
    unresolved_items = [f"持仓复查 {item['ticker']}" for item in day_agenda["holdings"] if not item["done"]]
    unresolved_items += [f"二次确认 {item['ticker']}" for item in day_agenda["signals"] if not item["done"]]
    if not day_agenda["summary_done"]:
        unresolved_items.append("一句话总结")
    unprocessed = [
        f"未处理：{row['ticker']}（{'、'.join(row['kind_texts'])}），当天没有结论，不出计划"
        for row in signals
        if row["outcome"] == "unprocessed"
    ]
    missing = list(cov.get("missing_bars") or [])
    missing += [body["ticker"] for body in checkups if body["status"] == "no_bar" and body["ticker"] not in missing]

    brief_row = plan_repo.brief(conn, session)
    # 待入场计划的当日缺日线标志（spec §6.3 末段）：与 today_actions / 计划卡片同一判定
    # （bars[-1]["price_date"] != session），保证卡片与简报不会各说各话。
    pending_plans = []
    run_state: list = []  # the visible backtest run, read once for all the plans (and only when there is a plan)
    for plan in active:
        if plan["status"] != "pending":
            continue
        if not run_state:
            run_state.append(
                _guarded(conn, lambda: visible_run(conn, cfg, today=cutoff_at.date()), (None, "no_run"))
            )
        bars = data_repo.read_bars(conn, plan["ticker"], session, cutoff_at=cutoff_at)
        sizing = plan["sizing"] or {}
        pending_plans.append(
            {
                "ticker": plan["ticker"],
                "day": len(trading_days_between(plan["session"], session)),  # 两端都算：保存当天是第 1 天
                "entry_low": plan["entry_low"],
                "entry_high": plan["entry_high"],
                "stop": plan["stop"],
                "target1": plan["target1"],
                "target2": plan["target2"],
                "target3": plan["target3"],
                "shares": plan["shares"],
                "valid_until": plan["valid_until"],
                "missing_bar": not bars or bars[-1]["price_date"] != session,
                "signal_kinds": [SIGNAL_TEXT.get(kind, kind) for kind in plan["signal_kinds"] or []],
                "short_amount": Decimal(str(sizing["short_amount"])) if sizing.get("short_amount") else None,
                "reference": _guarded(
                    conn,
                    lambda: plan_reference(conn, plan, cutoff_at=cutoff_at, cfg=cfg, run_state=run_state[0]),
                    no_run_reference(),
                ),
            }
        )
    changes = _changes(conn, session)
    changes["trends"] = trend_lines
    footer = (
        {
            "runtime": brief_row["runtime"],
            "provider": brief_row["provider"],
            "model": brief_row["model"],
            "usage": brief_row["usage"] or {},
            "elapsed_seconds": brief_row["elapsed_seconds"],
        }
        if brief_row is not None
        else {}
    )
    return {
        "session": session,
        "as_of": cutoff_at.astimezone(_BEIJING),
        "error": None,
        "today_actions": today_actions(conn, session=session, cutoff_at=cutoff_at, cfg=cfg),
        "changes": changes,
        "market": market,
        "holdings": holdings,
        "signals": signals,
        "pending_plans": pending_plans,
        "watchlist": _watch_rows(checkups, {row["ticker"]: row for row in watch_items(conn)}),
        "stats": _stats_rows(conn, cfg),
        "account": account_row,
        "coverage": cov,
        "unresolved": {"missing_bars": missing, "agenda": unresolved_items, "signals": unprocessed},
        "footer": footer,
        "summary": brief_row["summary"] if brief_row is not None else None,
        "first_run": first_run,
    }
