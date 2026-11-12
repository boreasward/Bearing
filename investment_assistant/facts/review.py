"""The host's daily plan review (spec §5 补查, §6.3, §7.1): every active plan, one day at a time.

Each plan catches up from ``reviewed_through + 1`` (or its start anchor) through the session,
over trading days only. All arithmetic lives in ``execution.plan_line``; this module owns the
reads, the writes and the day order. Host events are idempotent per (plan, session, event) —
``plan_repo.insert_event`` returning ``None`` means the day was already processed. The caller
owns the transaction; every ``update_plan`` call carries at least one field.
"""

from __future__ import annotations

from datetime import date, datetime
from decimal import Decimal

import investment_assistant.core.market as market_profile
from investment_assistant.config import AssistantConfig
from investment_assistant.core.texts import price_text
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import CalendarNotCovered, add_trading_days, trading_days_between
from investment_assistant.derivation.indicators import price as price_indicators
import investment_assistant.execution.plan_line as plan_line
from investment_assistant.execution.basis import bars_as_of, price_as_of
from investment_assistant.execution.limits import limit_state
from investment_assistant.execution.plan_levels import rule_levels
from investment_assistant.execution.positions import PositionError, build
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts import rotation as facts_rotation

BARS_LIMIT = 400  # 起算日以来的日线：补查窗口远小于一年的交易日


def _emit(
    conn,
    plan_id: int,
    day: date,
    event: str,
    reason: str,
    *,
    source: str = "host",
    before: dict | None = None,
    after: dict | None = None,
) -> dict | None:
    return plan_repo.insert_event(
        conn,
        {
            "plan_id": plan_id,
            "session": day,
            "event": event,
            "reason": reason,
            "before": before or {},
            "after": after or {},
            "source": source,
            "refs": [],
        },
    )


def _start_anchor(plan: dict) -> date | None:
    """复查的起算日：reviewed_through 的下一个交易日，缺省回到起算日或有效期首日。"""
    if plan["reviewed_through"] is not None:
        return add_trading_days(plan["reviewed_through"], 1)
    if plan["start_session"] is not None:
        return plan["start_session"]
    return plan["valid_from"]


def _updatable(fields: dict) -> dict:
    return {key: value for key, value in fields.items() if key in plan_repo.UPDATABLE}


def review_plans(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> dict:
    """One pass over every active plan; returns ``{'changes': [events], 'unchecked': [tickers],
    'errors': [{'plan_id', 'ticker', 'error'}]}``. 一份计划一个事务（SAVEPOINT）：单份计划的
    毒数据只回滚它自己，不拖垮其余计划与整次运行（spec §5 步骤 3）。"""
    changes: list[dict] = []
    unchecked: list[str] = []
    errors: list[dict] = []
    for plan in plan_repo.plans_by_status(conn, ("pending", "open")):
        conn.execute("SAVEPOINT v3_review_one_plan")
        try:
            _review_one(conn, plan, session=session, cutoff_at=cutoff_at, cfg=cfg, changes=changes, unchecked=unchecked)
        except CalendarNotCovered:  # 日历到期不是单份计划的毒数据：整次运行写错误日（事务随之回滚）
            raise
        except Exception as exc:  # noqa: BLE001 - 记录原因后续着复查其余计划；连接级故障在 ROLLBACK 时自然上抛
            conn.execute("ROLLBACK TO SAVEPOINT v3_review_one_plan")
            changes[:] = [row for row in changes if row["plan_id"] != plan["id"]]
            unchecked[:] = [ticker for ticker in unchecked if ticker != plan["ticker"]]
            errors.append({"plan_id": plan["id"], "ticker": plan["ticker"], "error": str(exc)[:200]})
        else:
            conn.execute("RELEASE SAVEPOINT v3_review_one_plan")
    # v3.3：B 的计划没买就结束而 A 的换仓指令还在 → 撤回（spec §6.6）；放在逐份复查之后，当天过期的 B 也算
    changes.extend(facts_rotation.withdraw_orphans(conn, session=session))
    return {"changes": changes, "unchecked": unchecked, "errors": errors}


def _review_one(
    conn, plan: dict, *, session: date, cutoff_at: datetime, cfg: AssistantConfig, changes: list, unchecked: list
) -> None:
    ticker = plan["ticker"]
    # 读到的日线整段在「截止时间已知的最后一次拆股之后」的口径（execution.basis）；计划价位在
    # 「复查日当时」的口径（拆股日才折算）。逐日运行时两者相同；补查到拆股之前的某天时，日线
    # 与成本先换到那天的口径再比较。
    bars = data_repo.read_bars(conn, ticker, session, cutoff_at=cutoff_at, limit=BARS_LIMIT)
    earnings = data_repo.latest_earnings(conn, ticker, cutoff_at=cutoff_at)
    splits = data_repo.split_events(conn, ticker, cutoff_at=cutoff_at)
    trades = facts_repo.list_trades(conn, ticker)
    try:
        position = build(trades, splits=splits)["position"]
    except PositionError:
        position = None
    avg_cost = position["avg_cost"] if position is not None else Decimal(0)
    trail_atr = Decimal(str(cfg.v3.trail_atr))
    anchor = _start_anchor(plan)
    pending_splits = [split for split in splits if anchor is None or split[0] >= anchor]
    profile = market_profile.current()
    # A 股：停牌日（有记录、没有日线）不算缺日线；前收盘用来判断收盘是否在跌停价上。美股两样都不读。
    suspended: set[date] = set()
    if profile.suspensions and anchor is not None:
        suspended = data_repo.suspended_days(conn, ticker, since=anchor, until=session, cutoff_at=cutoff_at)
    extras: dict = {}
    if profile.limit_pct is not None:
        extras = data_repo.read_bar_extras(conn, ticker, session, cutoff_at=cutoff_at, limit=BARS_LIMIT)

    for day in trading_days_between(anchor, session) if anchor is not None else []:
        while pending_splits and pending_splits[0][0] <= day:
            split_day, factor = pending_splits.pop(0)
            plan = _apply_split(conn, plan, split_day, factor, changes)
        day_bars = bars_as_of(bars, splits, day)
        bar = next((row for row in day_bars if row["price_date"] == day), None)
        if plan["kind"] == "adopted" and plan["stop"] is None and bar is not None:
            plan = _fill_adopted_levels(conn, plan, day, day_bars, changes)
        if plan["status"] == "pending":
            hit = plan_line.pending_check(plan=plan, bar=bar, earnings=earnings, session=day)
            if hit is not None:
                saved = _emit(conn, plan["id"], day, hit["event"], hit["reason"])
                plan = plan_repo.update_plan(
                    conn,
                    plan["id"],
                    status=hit["event"],
                    ended_session=day,
                    end_reason=hit["reason"],
                    reviewed_through=day,
                )
                if saved is not None:
                    changes.append(saved)
                return  # 终态：本计划到此为止
            if bar is not None:  # 缺日线不推进：日线补上后「收盘跌破止损」还能查（spec §6.3）
                plan = plan_repo.update_plan(conn, plan["id"], reviewed_through=day)
            continue
        if bar is None:  # 缺日线：其他检查不做，不推进复查
            if day == session and day not in suspended:  # 停牌日不是「没查」：复牌当天按正常口径补查
                unchecked.append(ticker)
            continue
        plan = _holding_day(
            conn,
            plan,
            day=day,
            bar=bar,
            bars=day_bars,
            avg_cost=price_as_of(avg_cost, splits, day),
            trail_atr=trail_atr,
            changes=changes,
            limit=_limit_of(extras, splits, bar, day, profile.limit_pct),
        )
    while pending_splits and pending_splits[0][0] <= session:  # 最后一根日线之后、session 之内的拆股
        split_day, factor = pending_splits.pop(0)
        plan = _apply_split(conn, plan, split_day, factor, changes)


def _limit_of(extras: dict, splits: list, bar: dict, day: date, pct: Decimal | None) -> str | None:
    """'down' when the day's close sits on the limit-down price (previous close in the day's own basis), else ``None``;
    no previous close means no judgement."""
    prev_close = (extras.get(day) or {}).get("prev_close")
    if pct is None or prev_close is None:
        return None
    prev = price_as_of(Decimal(str(prev_close)), splits, day)
    return "down" if limit_state(Decimal(str(bar["close"])), prev, pct) == "down" else None


def _highest_close(bars: list[dict], start: date, day: date) -> Decimal | None:
    """起算日到当日的最高收盘（spec §7.1），与当日 stop / ATR 同口径：``bars`` 已整段换到当日
    口径，拆股前的高点仍是有效高点，直接取最大值。"""
    closes = [Decimal(str(row["close"])) for row in bars if start <= row["price_date"] <= day]
    return max(closes) if closes else None


def _holding_day(
    conn,
    plan: dict,
    *,
    day: date,
    bar: dict,
    bars: list[dict],
    avg_cost: Decimal,
    trail_atr: Decimal,
    changes: list,
    limit: str | None = None,
) -> dict:
    start = plan["start_session"]
    highest_close = None
    if start is not None:
        highest_close = _highest_close(bars, start, day)
    result = plan_line.holding_check(
        plan=plan,
        bar=bar,
        session=day,
        highest_close=highest_close,
        avg_cost=avg_cost,
        held_sessions=plan_line.held_sessions(start, day) if start else 0,
        trail_atr=trail_atr,
        limit=limit,
    )
    fields: dict = {
        "reviewed_through": day,
        "stop": result["stop"],
        "trailing": result["trailing"],
        "sell_instruction": result["sell_instruction"],
    }
    for event in result["events"]:
        if event["event"] == "stop_hit":
            fields["stop_hit_session"] = day
        elif event["event"] == "target_hit":
            fields["target_hit_session"] = day
    if result["rotation_superseded"] is not None:
        # v3.3：换仓指令被止损触及 / 持有到期取代；库约束要求三列一起改（同一条 UPDATE，spec §6.6）
        fields["sell_quantity"] = None
        fields["rotation_id"] = None
    plan = plan_repo.update_plan(conn, plan["id"], **fields)
    for event in result["events"]:
        saved = _emit(
            conn, plan["id"], day, event["event"], event["reason"], before=event.get("before"), after=event.get("after")
        )
        if saved is not None:
            changes.append(saved)
    return plan


def _apply_split(conn, plan: dict, split_day: date, factor: Decimal, changes: list) -> dict:
    before, after = plan_line.split_adjust(plan, factor)
    if not before:
        return plan
    reason = f"拆股 {factor}，价位、ATR 与股数按比例调整"
    saved = _emit(conn, plan["id"], split_day, "split_adjusted", reason, before=before, after=after)
    fields = _updatable(after)
    assert fields  # stop/atr/shares 总在 updatable 集合里
    plan = plan_repo.update_plan(conn, plan["id"], **fields)
    plan_repo.scale_confirmed_quantity(conn, plan["id"], factor)  # 已确认的止损单数量跟着股数变
    if saved is not None:
        changes.append(saved)
    return plan


def _fill_adopted_levels(conn, plan: dict, day: date, bars: list[dict], changes: list) -> dict:
    """补录计划缺价位：到这天为止的日线够算 ATR 就按规则价位补齐（spec §6.6）。"""
    history = [row for row in bars if row["price_date"] <= day]
    atr = price_indicators.atr14(history)
    if atr is None or atr <= 0:
        return plan  # 历史不够：下一天再试
    close = Decimal(str(history[-1]["close"]))
    levels = rule_levels(close, atr)
    reason = f"补录价位：最新收盘 {price_text(close)}，止损 {price_text(levels['stop'])}（2 倍 ATR {price_text(atr)}）"
    after = {**levels, "atr": atr}
    saved = _emit(conn, plan["id"], day, "stop_set", reason, before={}, after=after)
    plan = plan_repo.update_plan(
        conn,
        plan["id"],
        entry_low=levels["entry_low"],
        entry_high=levels["entry_high"],
        stop=levels["stop"],
        target1=levels["target1"],
        atr=atr,
    )
    if saved is not None:
        changes.append(saved)
    return plan
