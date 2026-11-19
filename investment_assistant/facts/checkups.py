"""The host's daily check-up step (v3.5 spec §5.2–§5.7): who is checked, the serialized check-up of every
stock, the signals it records with their preset outcomes, the plan a buy signal gets, and the scored returns.

``analysis.checkup`` is the pure function of the daily bars; this module owns the reads, the background
(valuation, earnings, industry), the JSON shape of the interface contract and the writes through
``checkup_repo``. The caller owns the transaction. Money and prices are strings in every returned row."""

from __future__ import annotations

import dataclasses
import logging
from datetime import date, datetime
from decimal import ROUND_HALF_UP, Decimal
from typing import Any

import investment_assistant.analysis.background as bg
from investment_assistant.analysis.checkup import LEVEL_TEXT, TREND_TEXT, checkup, nearest
from investment_assistant.analysis.signals import BUY_KINDS, HOLD_KINDS, SIGNAL_TEXT, SignalParams
from investment_assistant.config import AssistantConfig
from investment_assistant.core.constants import BENCHMARK
from investment_assistant.core.texts import price_text, price_value
from investment_assistant.data import repo as data_repo
from investment_assistant.data.calendar import add_trading_days, trading_days_between
from investment_assistant.data.identity import stock_id
from investment_assistant.derivation.indicators import fiscal
from investment_assistant.derivation.indicators.breadth import sector_strength
from investment_assistant.execution.plan_levels import earnings_flags, size, validity
from investment_assistant.execution.targets import signal_levels
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts.account import account_view

log = logging.getLogger(__name__)

CHECKUP_BARS = 320  # 日线根数：252 日高低点、200 日线与信号的不重复窗口都装得下；同一个值保证同一份日线同一份体检
NEAR_LEVELS = 4  # 收盘上方、下方各列几个关键价位
ACTIVE_PLAN_TEXT = "已有计划，不出新计划"
EARNINGS_TEXT = "财报临近，不出计划"
OUTCOME_TEXT = {  # 信号结果的词（接口契约）
    "planned": "已出计划",
    "vetoed": "已否决",
    "unknown": "无法判断",
    "active_plan": ACTIVE_PLAN_TEXT,
    "earnings": EARNINGS_TEXT,
    "unprocessed": "未处理",
}
NO_BAR_TEXT = "缺日线：{session} 当天没有这只股票的日线"
_FOUR = Decimal("0.0001")
_TWO = Decimal("0.01")
_ONE = Decimal("0.1")


def signal_params(cfg: AssistantConfig) -> SignalParams:
    """The spec's defaults with the overrides of ``cfg.v3.signals``."""
    return dataclasses.replace(SignalParams(), **cfg.v3.signals)


def watch_items(conn) -> list[dict]:
    """The active watchlist rows with industry and chain note (``db.list_watchlist_items`` has neither)."""
    with conn.cursor() as cur:
        cur.execute(
            "SELECT ticker, thesis, industry, chain_note FROM watchlist_items WHERE status = 'active' ORDER BY ticker"
        )
        return [dict(zip(("ticker", "thesis", "industry", "chain_note"), row)) for row in cur.fetchall()]


def watch_industries(conn) -> dict[str, str]:
    """``{ticker: industry}`` of every watchlist row that has one, whatever its status."""
    with conn.cursor() as cur:
        cur.execute("SELECT ticker, industry FROM watchlist_items WHERE industry IS NOT NULL AND btrim(industry) <> ''")
        return {ticker.upper(): industry for ticker, industry in cur.fetchall()}


def targets(conn) -> dict[str, str]:
    """``{ticker: "watch" | "holding"}``: the active watchlist and the stocks with an open plan; a holding wins."""
    roles = {row["ticker"].upper(): "watch" for row in watch_items(conn)}
    for plan in plan_repo.plans_by_status(conn, ("open",)):
        roles[plan["ticker"].upper()] = "holding"
    return roles


# ------------------------------------------------------------------------------------------------ serialization


def _ratio(value: Decimal | float | None, places: Decimal = _FOUR) -> str | None:
    return None if value is None else f"{Decimal(str(value)).quantize(places, ROUND_HALF_UP):f}"


def _jsonable(value: Any) -> Any:
    if isinstance(value, Decimal):
        return _ratio(value)
    if hasattr(value, "isoformat"):
        return value.isoformat()
    if isinstance(value, dict):
        return {key: _jsonable(item) for key, item in value.items()}
    if isinstance(value, (list, tuple)):
        return [_jsonable(item) for item in value]
    return value


def _signal_json(signal: dict) -> dict:
    return {
        "kind": signal["kind"],
        "text": SIGNAL_TEXT[signal["kind"]],
        "stop": None if signal["stop"] is None else price_text(signal["stop"]),
        "facts": _jsonable(signal["facts"]),
    }


def _levels_json(levels: dict) -> dict:
    def one(level: dict) -> dict:
        return {
            "price": price_text(level["price"]),
            "kind": level["kind"],
            "text": LEVEL_TEXT[level["kind"]],
            "date": level["date"].isoformat() if level["date"] else None,
        }

    return {side: [one(level) for level in levels[side]] for side in ("above", "below")}


# ------------------------------------------------------------------------------------------------ background


def _quarters(conn, ticker: str, *, cutoff_at: datetime) -> list[dict]:
    """The derived quarterly series (a fourth quarter comes from the annual report); empty when there is none."""
    try:
        return fiscal.financial_series(data_repo.read_rows(conn, stock_id(ticker), "financials", as_of=cutoff_at))
    except ValueError:
        return []


def _pe_json(quarters: list[dict], bars: list[dict], close: Decimal | None) -> dict:
    if close is None or not quarters:
        return {"status": "no_data", "pe": None, "low": None, "high": None, "position": None}
    current = bg.ttm_pe(quarters, close=close)
    spread = bg.pe_range(quarters, bars) if current["status"] == "ok" else None
    return {
        "status": current["status"],
        "pe": _ratio(current["pe"], _ONE),
        "low": _ratio(spread["low"], _ONE) if spread else None,
        "high": _ratio(spread["high"], _ONE) if spread else None,
        "position": _ratio(spread["position"], _TWO) if spread else None,
    }


def _last_gap(conn, ticker: str, bars: list[dict], *, session: date, cutoff_at: datetime) -> dict | None:
    """The jump after the last earnings day, only when a stored answer names that day and its bars are there:
    the larger of the open against the earnings day's prior close and the next open against its close."""
    history = data_repo.read_earnings_history(conn, ticker, cutoff_at=cutoff_at, limit=20)
    past = [
        row["earnings_date"]
        for row in history
        if row.get("status") == "known" and row.get("earnings_date") and row["earnings_date"] < session
    ]
    if not past:
        return None
    day = max(past)
    index = next((i for i, bar in enumerate(bars) if bar["price_date"] == day), None)
    if index is None or index == 0:
        return None
    jumps = [Decimal(str(bars[index]["open"])) / Decimal(str(bars[index - 1]["close"])) - 1]
    if index + 1 < len(bars):
        jumps.append(Decimal(str(bars[index + 1]["open"])) / Decimal(str(bars[index]["close"])) - 1)
    jump = max(jumps, key=abs)
    if jump == 0:
        return None
    return {"date": day.isoformat(), "direction": "up" if jump > 0 else "down", "pct": _ratio(abs(jump))}


def _earnings_json(
    conn, ticker: str, bars: list[dict], quarters: list[dict], *, session: date, cutoff_at: datetime
) -> dict:
    row = data_repo.latest_earnings(conn, ticker, cutoff_at=cutoff_at)
    next_date = row["earnings_date"] if row and row.get("status") == "known" and row.get("earnings_date") else None
    if next_date is not None and next_date < session:
        next_date = None
    sessions_to = None
    if next_date is not None:
        sessions_to = 0 if next_date == session else len(trading_days_between(add_trading_days(session, 1), next_date))
    return {
        "next_date": next_date.isoformat() if next_date else None,
        "sessions_to": sessions_to,
        "growth": [
            {
                "period": item["period"],
                "revenue_yoy": _ratio(item["revenue_yoy"]),
                "net_income_yoy": _ratio(item["net_income_yoy"]),
            }
            for item in bg.yoy_growth(quarters)
        ],
        "last_gap": _last_gap(conn, ticker, bars, session=session, cutoff_at=cutoff_at),
    }


def _industry_json(conn, ticker: str, bars: list[dict], spy_bars: list[dict], industry: dict, *, session: date,
                   cutoff_at: datetime) -> dict:
    sector = data_repo.latest_sectors(conn, [ticker], cutoff_at=cutoff_at).get(ticker.upper()) or {}
    group = sector.get("group")
    strength = sector_strength(bars, spy_bars, session) if bars and spy_bars else None
    return {
        "group": group,
        "tier": ((industry or {}).get(group) or {}).get("tier", "insufficient") if group else "insufficient",
        "rs20": _ratio(strength["rs20"]) if strength else None,
        "rs60": _ratio(strength["rs60"]) if strength else None,
    }


def _background(conn, ticker: str, bars: list[dict], spy_bars: list[dict], industry: dict, *, session: date,
                cutoff_at: datetime) -> dict:
    quarters = _quarters(conn, ticker, cutoff_at=cutoff_at)
    close = Decimal(str(bars[-1]["close"])) if bars else None
    return {
        "pe": _pe_json(quarters, bars, close),
        "earnings": _earnings_json(conn, ticker, bars, quarters, session=session, cutoff_at=cutoff_at),
        "industry": _industry_json(conn, ticker, bars, spy_bars, industry, session=session, cutoff_at=cutoff_at),
    }


# ------------------------------------------------------------------------------------------------ the check-up


def _read_bars(conn, ticker: str, *, session: date, cutoff_at: datetime) -> list[dict]:
    return data_repo.read_bars(conn, ticker, session, cutoff_at=cutoff_at, limit=CHECKUP_BARS)


def _empty(ticker: str, role: str, session: date, *, status: str, reason: str, background: dict) -> dict:
    return {
        "ticker": ticker,
        "role": role,
        "session": session.isoformat(),
        "status": status,
        "close": None,
        "atr": None,
        "trend": "insufficient",
        "trend_text": TREND_TEXT["insufficient"],
        "reasons": [reason],
        "levels": {"above": [], "below": []},
        "signals": [],
        "background": background,
    }


def _blocked(conn, ticker: str, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> tuple[str, str] | None:
    """Why a buy signal of this stock gets no plan: ``("active_plan", text)`` when it has a pending or open plan,
    ``("earnings", text)`` when earnings fall in the plan's validity window; None when nothing stops a plan."""
    if plan_repo.active_plan(conn, ticker) is not None:
        return "active_plan", ACTIVE_PLAN_TEXT
    valid_from, valid_until = validity(session, cfg.v3.valid_sessions)
    invalid, _ = earnings_flags(
        data_repo.latest_earnings(conn, ticker, cutoff_at=cutoff_at),
        signal_date=session, valid_from=valid_from, valid_until=valid_until,
    )
    return ("earnings", EARNINGS_TEXT) if "earnings_in_validity" in invalid else None


def checkup_for(conn, ticker: str, role: str, *, session: date, cutoff_at: datetime, cfg: AssistantConfig,
                industry: dict | None = None, spy_bars: list[dict] | None = None) -> dict:
    """One stock's serialized check-up (the interface contract). Missing today's bar gives ``no_bar``, too little
    history ``insufficient``; neither raises."""
    ticker = ticker.upper()
    bars = _read_bars(conn, ticker, session=session, cutoff_at=cutoff_at)
    if spy_bars is None:
        spy_bars = data_repo.read_bars(conn, BENCHMARK, session, cutoff_at=cutoff_at, limit=300)
    background = _background(conn, ticker, bars, spy_bars, industry or {}, session=session, cutoff_at=cutoff_at)
    if not bars or bars[-1]["price_date"] != session:
        return _empty(ticker, role, session, status="no_bar", reason=NO_BAR_TEXT.format(session=session),
                      background=background)
    result = checkup(bars, params=signal_params(cfg))
    close = result["close"]
    reasons = list(result["reasons"])
    if any(signal["kind"] in BUY_KINDS for signal in result["signals"]):
        blocked = _blocked(conn, ticker, session=session, cutoff_at=cutoff_at, cfg=cfg)
        if blocked is not None:
            reasons.append(blocked[1])  # 体检上写明为什么这个信号不出计划
    return {
        "ticker": ticker,
        "role": role,
        "session": session.isoformat(),
        "status": result["status"],
        "close": price_text(close),
        "atr": None if result["atr"] is None else price_text(result["atr"]),
        "trend": result["trend"],
        "trend_text": TREND_TEXT[result["trend"]],
        "reasons": reasons,
        "levels": _levels_json(nearest(result["levels"], close, n=NEAR_LEVELS)),
        "signals": [_signal_json(signal) for signal in result["signals"]],
        "background": background,
    }


def build(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig, industry: dict) -> list[dict]:
    """The check-up of every target (``targets``), by ticker. One stock failing leaves its own row (status
    ``insufficient`` with the reason) and does not touch the others: each runs in its own SAVEPOINT."""
    spy_bars = data_repo.read_bars(conn, BENCHMARK, session, cutoff_at=cutoff_at, limit=300)
    rows: list[dict] = []
    for ticker, role in sorted(targets(conn).items()):
        conn.execute("SAVEPOINT v3_checkup_one")
        try:
            row = checkup_for(conn, ticker, role, session=session, cutoff_at=cutoff_at, cfg=cfg,
                              industry=industry, spy_bars=spy_bars)
        except Exception as exc:  # noqa: BLE001 - 记下原因，其余股票照常
            conn.execute("ROLLBACK TO SAVEPOINT v3_checkup_one")
            log.warning("check-up of %s failed: %s", ticker, exc)
            row = _empty(
                ticker, role, session, status="insufficient", reason=f"体检出错：{str(exc)[:200]}",
                background={"pe": _pe_json([], [], None), "earnings": None, "industry": None},
            )
        else:
            conn.execute("RELEASE SAVEPOINT v3_checkup_one")
        rows.append(row)
    return rows


# ------------------------------------------------------------------------------------------------ signals


def record_signals(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig, rows: list[dict]) -> list[dict]:
    """Store the day's signals (buy signals of every stock, holding signals of holdings) and preset the outcome
    of a buy signal that cannot become a plan: ``active_plan`` when the stock has a pending or open plan,
    ``earnings`` when earnings fall in the plan's validity window. The rest stay open for the agent. A signal
    already stored keeps its row. Returns the signal rows of the session."""
    new: list[dict] = []
    for row in rows:
        if row["status"] != "ok":
            continue
        ticker = row["ticker"].upper()
        for signal in row["signals"]:
            kind = signal["kind"]
            if kind in HOLD_KINDS and row["role"] != "holding":
                continue
            record = {
                "ticker": ticker,
                "session": date.fromisoformat(row["session"]),
                "kind": kind,
                "close": Decimal(row["close"]),
                "stop": None if signal["stop"] is None else Decimal(signal["stop"]),
            }
            if kind in BUY_KINDS:
                blocked = _blocked(conn, ticker, session=session, cutoff_at=cutoff_at, cfg=cfg)
                if blocked is not None:
                    record.update(outcome=blocked[0], outcome_reason=blocked[1])
            new.append(record)
    return [row for row in checkup_repo.insert_signals(conn, new) if row["session"] == session]


def fill_returns(conn, *, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> int:
    """Fill the 5 / 10 / 20 session returns of stored signals whose bar is now there: the close that many trading
    days after the signal over the signal day's close, minus one. A bar not there yet (or missing) leaves the
    column empty for a later run. Returns the number of returns filled."""
    pending = checkup_repo.pending_returns(conn)
    bars_of: dict[str, dict[date, Decimal]] = {}
    filled = 0
    for signal in pending:
        ticker = signal["ticker"]
        if ticker not in bars_of:
            bars_of[ticker] = {
                bar["price_date"]: Decimal(str(bar["close"]))
                for bar in data_repo.read_bars(conn, ticker, session, cutoff_at=cutoff_at, limit=400)
            }
        closes = bars_of[ticker]
        base = closes.get(signal["session"], Decimal(str(signal["close"])))  # 与目标日同一口径（拆股后重采）
        if base <= 0:
            continue
        for horizon in cfg.v3.signal_horizons:
            column = checkup_repo.HORIZON_COLUMNS[horizon]
            if signal[column] is not None:
                continue
            day = add_trading_days(signal["session"], horizon)
            if day > session or day not in closes:
                continue
            checkup_repo.set_return(conn, signal["id"], horizon, (closes[day] / base - 1).quantize(Decimal("0.000001")))
            filled += 1
    return filled


# ------------------------------------------------------------------------------------------------ the plan


def signal_plan(conn, *, ticker: str, session: date, cutoff_at: datetime, cfg: AssistantConfig) -> dict:
    """Levels, validity, shares and warnings of the plan a buy signal of the day gets (spec §5.4).

    The stop comes from the first buy signal in ``BUY_KINDS`` order; ``signal_kinds`` lists all of them. The
    share count is the smaller of the risk budget and the single-name cap: the total cap and the cash do not lower
    it, ``sizing["short"]`` / ``["short_amount"]`` say when the money is short. ``invalid`` lists what forbids a
    plan (``active_plan``, ``earnings_in_validity``, ``no_room``). Raises ``ValueError("no_signal: …")`` when the
    stock has no buy signal today."""
    ticker = ticker.upper()
    bars = _read_bars(conn, ticker, session=session, cutoff_at=cutoff_at)
    result = checkup(bars, params=signal_params(cfg)) if bars and bars[-1]["price_date"] == session else None
    found = {s["kind"]: s for s in (result["signals"] if result else []) if s["kind"] in BUY_KINDS}
    if not found or result["atr"] is None or result["atr"] <= 0:
        raise ValueError("no_signal: 当天没有买入信号")
    ordered = [found[kind] for kind in BUY_KINDS if kind in found]
    close, atr = result["close"], result["atr"]
    levels = signal_levels(
        close=close, atr=atr, signal_stop=ordered[0]["stop"], levels=result["levels"], level_text=LEVEL_TEXT
    )
    valid_from, valid_until = validity(session, cfg.v3.valid_sessions)
    invalid, warnings = earnings_flags(
        data_repo.latest_earnings(conn, ticker, cutoff_at=cutoff_at),
        signal_date=session, valid_from=valid_from, valid_until=valid_until,
    )
    if plan_repo.active_plan(conn, ticker) is not None:
        invalid = ["active_plan", *invalid]
    view = account_view(conn, session=session, cutoff_at=cutoff_at)
    held = next((row["market_value"] for row in view["ledger"]["positions"] if row["ticker"] == ticker), None)
    sizing, size_invalid = size(
        snapshot=view["sizing_snapshot"],
        ref_price=price_value(close),
        stop=levels["stop"],
        entry_high=levels["entry_high"],
        ticker_value=held if held is not None else Decimal(0),
        total_value=view["ledger"]["market_value"],
        cash=view["ledger"]["cash"],
        params=cfg.workbench,
    )
    if sizing.get("shares") is not None and sizing["shares"] < 0:
        sizing = {**sizing, "shares": 0}
    return {
        "ticker": ticker,
        "session": session,
        "close": close,
        "atr": atr,
        "signals": ordered,
        "signal_kinds": [signal["kind"] for signal in ordered],
        "signal_stop": ordered[0]["stop"],
        "levels": {key: levels[key] for key in ("entry_low", "entry_high", "stop", "target1", "target2", "target3")},
        "target_sources": levels["target_sources"],
        "risk": levels["risk"],
        "near_resistance": levels["near_resistance"],
        "valid_from": valid_from,
        "valid_until": valid_until,
        "sizing": sizing,
        "shares": sizing["shares"],
        "invalid": [*invalid, *size_invalid],
        "warnings": [*levels["warnings"], *warnings],
    }
