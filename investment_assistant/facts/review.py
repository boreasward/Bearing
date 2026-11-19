"""The host's daily plan review (spec §5 补查, §6.3, §7.1): every active plan, one day at a time.

Each plan catches up from ``reviewed_through + 1`` (or its start anchor) through the session,
over trading days only. All arithmetic lives in ``execution.plan_line``; this module owns the
reads, the writes and the day order. A holding's day also reads the bars for the trend break, the
latest swing low after the third target and the ATR (v3.5 spec §5.5). Host events are idempotent per (plan, session, event) —
``plan_repo.insert_event`` returning ``None`` means the day was already processed. The caller
owns the transaction; every ``update_plan`` call carries at least one field.
"""

from __future__ import annotations

from datetime import date, datetime
from decimal import Decimal
from zoneinfo import ZoneInfo

from investment_assistant.analysis.checkup import LEVEL_TEXT, checkup, signal_reason
from investment_assistant.analysis.signals import signals_on
from investment_assistant.analysis.swings import swing_points
from investment_assistant.config import AssistantConfig
from investment_assistant.core.texts import price_text
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days, trading_days_between
from investment_assistant.derivation.indicators import price as price_indicators
import investment_assistant.execution.plan_line as plan_line
from investment_assistant.execution.basis import bars_as_of, factor_after, price_as_of
from investment_assistant.execution.plan_levels import cent, rule_levels
from investment_assistant.execution.positions import PositionError, build
from investment_assistant.execution.targets import adopted_targets
from investment_assistant.facts import plan_repo
from investment_assistant.facts import repo as facts_repo
from investment_assistant.facts.checkups import signal_params

NY = ZoneInfo("America/New_York")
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
        except Exception as exc:  # noqa: BLE001 - 记录原因后续着复查其余计划；连接级故障在 ROLLBACK 时自然上抛
            conn.execute("ROLLBACK TO SAVEPOINT v3_review_one_plan")
            changes[:] = [row for row in changes if row["plan_id"] != plan["id"]]
            unchecked[:] = [ticker for ticker in unchecked if ticker != plan["ticker"]]
            errors.append({"plan_id": plan["id"], "ticker": plan["ticker"], "error": str(exc)[:200]})
        else:
            conn.execute("RELEASE SAVEPOINT v3_review_one_plan")
    return {"changes": changes, "unchecked": unchecked, "errors": errors}


def _trade_day(trade: dict) -> date:
    return trade["executed_at"].astimezone(NY).date()


def _holding_on(trades: list[dict], splits: list, day: date) -> tuple[Decimal, Decimal]:
    """Average cost and shares held at the end of ``day`` (trades executed on a New York date up to it, splits
    folded the same way as for today's position); zero when nothing is held or the records do not add up. A
    back-filled review must not see later buys and sells."""
    upto = [trade for trade in trades if _trade_day(trade) <= day]
    try:
        position = build(upto, splits=splits)["position"]
    except PositionError:
        position = None
    if position is None:
        return Decimal(0), Decimal(0)
    return position["avg_cost"], position["quantity"]


def _tranche_base(trades: list[dict], splits: list, day: date) -> int | None:
    """The shares held at the open of ``day`` — the base of a staged-exit tranche (spec §5.5): the position after
    the previous sessions' trades plus the buys of ``day`` itself (its sells are not taken off: a limit order that
    filled that day is offset against the instruction instead, see ``_sold_since``). None when the records do not
    add up (a sell beyond the position), so the tranche stays empty rather than becoming zero."""
    seen = [t for t in trades if _trade_day(t) < day or (_trade_day(t) == day and t["side"] == "buy")]
    try:
        position = build(seen, splits=splits)["position"]
    except PositionError:
        return None
    return 0 if position is None else int(position["quantity"] / factor_after(splits, day))


def _sold_since(trades: list[dict], splits: list, day: date) -> int:
    """Shares sold with a New York trade date on or after ``day`` (recorded, not voided), in the share basis of
    ``day``. They offset the tranche due on ``day`` (spec §5.5: a limit order placed beforehand and filled)."""
    total = Decimal(0)
    for trade in trades:
        if trade["side"] != "sell" or trade.get("voided_at") is not None or _trade_day(trade) < day:
            continue
        total += Decimal(trade["quantity"]) * factor_after(splits, _trade_day(trade)) / factor_after(splits, day)
    return int(total)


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
    params = signal_params(cfg)
    anchor = _start_anchor(plan)
    pending_splits = [split for split in splits if anchor is None or split[0] >= anchor]

    for day in trading_days_between(anchor, session) if anchor is not None else []:
        while pending_splits and pending_splits[0][0] <= day:
            split_day, factor = pending_splits.pop(0)
            plan = _apply_split(conn, plan, split_day, factor, changes)
        day_bars = bars_as_of(bars, splits, day)
        avg_cost, quantity = _holding_on(trades, splits, day)  # 补查某天用那天收盘时的持仓，不是现在的
        bar = next((row for row in day_bars if row["price_date"] == day), None)
        if plan["kind"] == "adopted" and plan["stop"] is None and bar is not None:
            plan = _fill_adopted_levels(
                conn, plan, day, day_bars, price_as_of(avg_cost, splits, day), params, changes
            )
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
            if day == session:
                unchecked.append(ticker)
            continue
        plan = _holding_day(
            conn,
            plan,
            day=day,
            bar=bar,
            bars=day_bars,
            avg_cost=price_as_of(avg_cost, splits, day),
            quantity=int(quantity / factor_after(splits, day)),
            base_quantity=_tranche_base(trades, splits, day),
            sold_since=_sold_since(trades, splits, day),
            params=params,
            changes=changes,
            unchecked=unchecked,
        )
    while pending_splits and pending_splits[0][0] <= session:  # 最后一根日线之后、session 之内的拆股
        split_day, factor = pending_splits.pop(0)
        plan = _apply_split(conn, plan, split_day, factor, changes)


def _decimal_bar(bar: dict) -> dict:
    """The day's bar with Decimal prices: ``read_bars`` gives floats, the stop and target arithmetic compares exactly."""
    return {**bar, **{key: Decimal(str(bar[key])) for key in ("open", "high", "low", "close")}}


def swing_low_since(history: list[dict], since: date | None, k: int) -> Decimal | None:
    """The latest swing low confirmed after ``since`` (the confirming bar is ``k`` sessions after the low);
    None when ``since`` is None or none has been confirmed since."""
    if since is None:
        return None
    lows = [
        point["price"]
        for point in swing_points(history, k=k)["lows"]
        if history[point["index"] + k]["price_date"] > since  # 确认那天晚于 since
    ]
    return lows[-1] if lows else None


def _swing_low_after_target3(conn, plan: dict, history: list[dict], k: int) -> Decimal | None:
    """The latest swing low confirmed after the day the plan reached its third target; None before stage 3 or
    when none has been confirmed since (spec §5.5: the trail only follows lows made after the third target)."""
    if (plan.get("stage") or 0) < 3:
        return None
    reached = max(
        (event["session"] for event in plan_repo.events(conn, plan["id"]) if event["event"] == "target3_hit"),
        default=None,
    )
    return swing_low_since(history, reached, k)


def _holding_day(
    conn,
    plan: dict,
    *,
    day: date,
    bar: dict,
    bars: list[dict],
    avg_cost: Decimal,
    quantity: int,
    base_quantity: int | None,
    sold_since: int,
    params,
    changes: list,
    unchecked: list,
) -> dict:
    history = [row for row in bars if row["price_date"] <= day]
    # 趋势破坏的「十日内不重复」只数买入当天及之后：买入之前的那次不吞掉持仓的第一次（v3.5 spec §7 第 14 条）
    signals = {
        signal["kind"]: signal
        for signal in signals_on(history, params=params, repeat_since=plan["start_session"])
    }
    trend_break = signal_reason(signals["trend_break"]) if "trend_break" in signals else None
    result = plan_line.holding_check(
        plan=plan,
        bar=_decimal_bar(bar),
        session=day,
        avg_cost=avg_cost,
        quantity=quantity,
        trend_break=trend_break,
        swing_low=_swing_low_after_target3(conn, plan, history, params.swing_k),
        atr=price_indicators.atr14(history),
        base_quantity=base_quantity,
        sold_since=sold_since,
    )
    if result["tranche_unknown"] and plan["ticker"] not in unchecked:
        unchecked.append(plan["ticker"])  # 账本对不上，每档股数没法定：留空等之后补对，并在结果里标出来
    fields: dict = {
        "reviewed_through": day,
        "stop": result["stop"],
        "stage": result["stage"],
        "tranche_shares": result["tranche_shares"],
        "sell_instruction": result["sell_instruction"],
        "sell_quantity": result["sell_quantity"],
    }
    if plan["rotation_id"] is not None and result["sell_instruction"] != "rotation":
        fields["rotation_id"] = None  # 库约束：换仓指令、换仓记录与数量成对（v3.5 起不再有换仓）
    events = list(result["events"])
    for event in events:
        if event["event"] == "stop_hit":
            fields["stop_hit_session"] = day
        elif event["event"] == "target_hit":
            fields["target_hit_session"] = day
    plan = plan_repo.update_plan(conn, plan["id"], **fields)
    if "weakening" in signals and not any(event["event"] == "stop_hit" for event in events):
        events.append({"event": "weakening", "reason": signal_reason(signals["weakening"]), "before": {}, "after": {}})
    for event in events:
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
    if saved is not None:
        changes.append(saved)
    return plan


def _fill_adopted_levels(
    conn, plan: dict, day: date, bars: list[dict], avg_cost: Decimal, params, changes: list
) -> dict:
    """补录计划缺价位：到这天为止的日线够算 ATR 就补止损（最新收盘下方 2 ATR）与入场区间，并按同一套规则补三个
    目标位，「风险」取成交均价与收盘中较高者到这个止损的距离（目标位都在现价之上），之后不随止损重算（spec §5.4）。"""
    history = [row for row in bars if row["price_date"] <= day]
    atr = price_indicators.atr14(history)
    if atr is None or atr <= 0:
        return plan  # 历史不够：下一天再试
    close = Decimal(str(history[-1]["close"]))
    levels = rule_levels(close, atr)
    targets = adopted_targets(
        cost=avg_cost if avg_cost > 0 else close,
        close=close,
        stop=levels["stop"],
        atr=atr,
        levels=checkup(history, params=params)["levels"],
        level_text=LEVEL_TEXT,
    )
    # 库约束：入场带在第一目标位之下（成本远低于收盘时目标位可能压在收盘附近）；与 toolsurface 的补录同一做法
    entry_high = min(levels["entry_high"], cent(targets["target1"] - Decimal("0.01")))
    entry_low = min(levels["entry_low"], entry_high)
    reason = f"补录价位：最新收盘 {price_text(close)}，止损 {price_text(levels['stop'])}（2 倍 ATR {price_text(atr)}）"
    after = {
        "entry_low": entry_low,
        "entry_high": entry_high,
        "stop": levels["stop"],
        "atr": atr,
        **targets,
    }
    saved = _emit(conn, plan["id"], day, "stop_set", reason, before={}, after=after)
    plan = plan_repo.update_plan(
        conn,
        plan["id"],
        entry_low=entry_low,
        entry_high=entry_high,
        stop=levels["stop"],
        atr=atr,
        **targets,
    )
    if saved is not None:
        changes.append(saved)
    return plan
