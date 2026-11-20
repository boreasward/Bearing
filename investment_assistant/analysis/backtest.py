"""Replay of the buy signals over history into hypothetical trades (v3.6 spec §5.2–§5.5). Pure functions.

Everything here reads the daily bars it is given and nothing else: a signal, a plan level, a fill or an exit on one
day never depends on a bar after that day. The signals of day ``t`` equal what ``analysis.checkup.checkup`` gives on
the 320 bars ending at ``t`` (the window the daily flow reads), but are taken from one series built once per stock.

A trade row has the shape of the plan's interface contract with Python types (``date``, ``Decimal``, ``int``, ``None``;
the repository turns them into JSON); ``regime`` / ``industry`` / ``industry_tier`` are added by the caller, who knows
the pool.

A plan fills only on a day the price was inside its entry zone, at the open clamped into the zone (``hypothetical``'s
``zone_fill``); a gap that opens below the zone is not a fill, since nobody following the plan buys there.
"""
from __future__ import annotations

import math
import random
import statistics
from bisect import bisect_left, bisect_right
from dataclasses import dataclass, fields
from datetime import date
from decimal import ROUND_HALF_UP, Decimal

from investment_assistant.analysis.checkup import LEVEL_TEXT, key_levels, signal_reason
from investment_assistant.analysis.regime import label
from investment_assistant.analysis.signals import (
    BUY_KINDS, MA_SLOW, Series, SignalParams, signals_at, trend_label,
)
from investment_assistant.analysis.swings import swing_points
from investment_assistant.core.texts import price_value
from investment_assistant.execution.plan_levels import cent, validity
from investment_assistant.execution.retrospect import hypothetical
from investment_assistant.execution.targets import signal_levels

PRIOR_BARS = 399  # a trade is walked from this many bars before its signal day (the daily review reads ~400)
HIGH_BARS = 252
RETURN_HORIZONS = (5, 10, 20)
LEVEL_KEYS = ("entry_low", "entry_high", "stop", "target1", "target2", "target3")
_ZERO = Decimal(0)
# Sample sizes of ``facts.factors.industry_strength`` (``_ABOVE_MA_SAMPLES`` and ``_RS_SAMPLES``), repeated here
# because ``analysis`` may not import ``facts``; ``test_industry_tiers_equal_industry_strength`` keeps them equal.
ABOVE_MA_SAMPLES = 50
RS_SAMPLES = 21


@dataclass(frozen=True)
class BacktestParams:
    """Cost, holding and control-group parameters (plan Global Constraints; ``backtest`` section of the config)."""

    slippage: Decimal = Decimal("0.0005")
    hold_cap: int = 252
    control_per_year: int = 4
    control_stop_atr: Decimal = Decimal(2)
    control_seed: int = 20261120
    valid_sessions: int = 5
    window: int = 320

    def __post_init__(self):
        for f in fields(self):
            if f.type in (Decimal, "Decimal"):
                object.__setattr__(self, f.name, Decimal(str(getattr(self, f.name))))


# ---------------------------------------------------------------- the signals of every day, from one series

class _WindowSeries(Series):
    """A ``Series`` whose confirmed swing points are those of the ``window`` bars ending at the session being read.

    ``checkup`` on 320 bars finds swing points inside those bars only. On one long series the same points are the
    ones from index ``first + k`` (a point needs ``k`` bars before it) up to ``t - k`` (``k`` bars after it); a point
    inside that range has the same neighbours either way. ``at(t)`` moves the window before a day is read.
    """

    def __init__(self, bars: list[dict], params: SignalParams, window: int):
        super().__init__(bars, params)
        self.window, self.first = window, 0
        self._high_index = [point["index"] for point in self.swings["highs"]]
        self._low_index = [point["index"] for point in self.swings["lows"]]
        self._trends: dict[int, str] = {}

    def at(self, t: int) -> None:
        first = t - self.window + 1
        if first != self.first:
            self.first, self._trends = first, {}

    def _inside(self, points: list[dict], index: list[int], t: int) -> list[dict]:
        k = self.p.swing_k
        return points[bisect_left(index, self.first + k):bisect_right(index, t - k)]

    def highs_at(self, t: int) -> list[dict]:
        return self._inside(self.swings["highs"], self._high_index, t)

    def lows_at(self, t: int) -> list[dict]:
        return self._inside(self.swings["lows"], self._low_index, t)

    def trend(self, t: int) -> str:
        if t not in self._trends:
            before = t - self.p.ma_slope_sessions
            self._trends[t] = trend_label(
                self.c[t], self.ma(MA_SLOW, t), self.ma(MA_SLOW, before) if before >= 0 else None,
                self.highs_at(t), self.lows_at(t))
        return self._trends[t]


class _Replay:
    """The check-up of every day of one stock's bars that has a full window behind it."""

    def __init__(self, bars: list[dict], *, start: date | None, signal_params: SignalParams, window: int):
        self.bars, self.params, self.window = bars, signal_params, window
        self.series = _WindowSeries(bars, signal_params, window)
        self.days = [
            t for t in range(window - 1, len(bars)) if start is None or bars[t]["price_date"] >= start
        ]

    def ok(self, t: int) -> bool:
        """The check-up status: ``ok`` unless the window gives no trend."""
        self.series.at(t)
        return self.series.trend(t) != "insufficient"

    def buy_signals(self, t: int) -> list[dict]:
        self.series.at(t)
        return signals_at(self.series, t, kinds=BUY_KINDS)

    def day(self, t: int, *, kinds: list[str], stop: Decimal) -> dict:
        """The day the plan is made from: ``checkup``'s close, ATR, trend and key levels on the window ending at
        ``t``."""
        self.series.at(t)
        window = self.bars[t - self.window + 1:t + 1]
        atr = self.series.atr(t)
        return {
            "index": t,
            "session": self.bars[t]["price_date"],
            "kinds": kinds,
            "stop": stop,
            "close": self.series.c[t],
            "atr": atr,
            "levels": key_levels(window, swing_points(window, k=self.params.swing_k), atr=atr, params=self.params),
            "trend": self.series.trend(t),
        }


def replay_signals(bars: list[dict], *, start: date | None, signal_params: SignalParams,
                   window: int = 320) -> list[dict]:
    """One item per session with a buy signal, from ``start`` on and only where a full ``window`` of bars precedes:
    ``{"index", "session", "kinds", "stop", "close", "atr", "levels", "trend"}``. ``stop`` is the first signal's
    (``BUY_KINDS`` order, as the daily plan takes it). Nothing before the first full window, and nothing on a day
    whose check-up is ``insufficient``."""
    replay = _Replay(bars, start=start, signal_params=signal_params, window=window)
    out = []
    for t in replay.days:
        found = replay.buy_signals(t)
        if found and replay.ok(t):
            out.append(replay.day(t, kinds=[signal["kind"] for signal in found], stop=found[0]["stop"]))
    return out


# ---------------------------------------------------------------- the hypothetical plan and its readings

def hypothetical_plan(day: dict, *, valid_sessions: int, level_text: dict[str, str] = LEVEL_TEXT) -> dict:
    """The plan ``hypothetical()`` walks: the daily flow's levels (``signal_levels``) and validity, no share count."""
    levels = signal_levels(
        close=day["close"], atr=day["atr"], signal_stop=day["stop"], levels=day["levels"], level_text=level_text
    )
    plan = {key: levels[key] for key in LEVEL_KEYS}
    return {
        "session": day["session"],
        "valid_until": validity(day["session"], valid_sessions)[1],
        **plan,
        "initial_stop": plan["stop"],
    }


def day_context(bars: list[dict], signal_params: SignalParams):
    """``context(history, since, start)`` for ``hypothetical``: the readings of ``facts.retrospect._signal_context``
    (trend break counted back to the fill day ``start``, swing low confirmed after ``since``, the day's ATR),
    taken by index from one series of ``bars`` instead of rebuilding it on every ``history``. ``history`` must be a
    run of ``bars`` ending on the day read."""
    series = Series(bars, signal_params)
    position = {bar["price_date"]: index for index, bar in enumerate(bars)}
    k = signal_params.swing_k

    def context(history: list[dict], since: date | None, start: date | None) -> dict:
        t = position[history[-1]["price_date"]]
        found = signals_at(series, t, kinds=("trend_break",), repeat_since=start)
        swing_low = None
        if since is not None:
            confirmed = [
                point["price"] for point in series.swings["lows"]
                if point["index"] + k <= t and series.dates[point["index"] + k] > since
            ]
            swing_low = confirmed[-1] if confirmed else None
        return {
            "trend_break": signal_reason(found[0]) if found else None,
            "swing_low": swing_low,
            "atr": series.atr(t),
        }

    return context


def net_r(result: dict, *, slippage: Decimal) -> Decimal | None:
    """R after costs: each share costs ``fill × (1 + s)`` and sells for ``price × (1 − s)``; the sum over the sell
    legs over (all shares × (fill − initial stop)), to the cent. ``result`` is ``hypothetical()``'s plus the plan's
    ``initial_stop``. None when the trade has no fill or the risk is not positive."""
    fill, stop, sells = result.get("fill_price"), result.get("initial_stop"), result.get("sells") or []
    if fill is None or stop is None or not sells or fill - stop <= 0:
        return None
    gained = sum((leg["shares"] * (leg["price"] * (1 - slippage) - fill * (1 + slippage)) for leg in sells), _ZERO)
    return cent(gained / (sum(leg["shares"] for leg in sells) * (fill - stop)))


# ---------------------------------------------------------------- one row per trade

def _quantize(value: Decimal, places: str) -> Decimal:
    quantized = value.quantize(Decimal(places), ROUND_HALF_UP)
    return quantized if quantized else abs(quantized)  # no -0.000


def _close(bar: dict) -> Decimal:
    return Decimal(str(bar["close"]))


def _return(bars: list[dict], index: int, horizon: int) -> Decimal | None:
    if index + horizon >= len(bars):
        return None
    return _quantize(_close(bars[index + horizon]) / _close(bars[index]) - 1, "0.001")


def trade_row(*, ticker: str, day: dict, plan: dict, result: dict, bars: list[dict], control: bool,
              params: BacktestParams) -> dict:
    """The row of one trade in the shape of the interface contract (no ``regime`` / ``industry`` /
    ``industry_tier``), with Python types: sessions are ``date``, prices (cents), R and ratios ``Decimal``, counts
    ``int``, ``None`` where there is no value (the repository turns them into JSON). ``result`` is ``hypothetical()``'s,
    or ``{"status": "skipped", "reason": "active_plan", ...}`` for a signal that came while the stock's last trade was
    still on. The features use the bars up to the signal day; the returns are the closes 5, 10 and 20 bars later (None
    when the bars end sooner)."""
    index, close = day["index"], day["close"]
    walked = {**result, "initial_stop": plan["initial_stop"]}
    r_gross, r_net = net_r(walked, slippage=_ZERO), net_r(walked, slippage=params.slippage)
    unfinished = result["status"] == "unfinished"
    high = max(Decimal(str(bar["high"])) for bar in bars[max(0, index - HIGH_BARS + 1):index + 1])
    return {
        "ticker": ticker,
        "session": day["session"],
        "control": control,
        "kinds": list(day["kinds"]),
        "close": price_value(close),
        "atr": price_value(day["atr"]),
        "levels": {key: price_value(plan[key]) for key in LEVEL_KEYS},
        "status": result["status"],
        "reason": result["reason"],
        "fill_session": result["fill_session"],
        "fill_price": price_value(result["fill_price"]),
        "sells": [
            {"session": leg["session"], "price": price_value(leg["price"]), "shares": int(leg["shares"]),
             "reason": leg["reason"]}
            for leg in result["sells"] if leg["reason"] is not None  # an unfinished trade's rest is a mark, not a sale
        ],
        "exit_session": None if unfinished else result["exit_session"],
        "exit_reason": result["exit_reason"],
        "sessions_held": result["sessions_held"],
        "stage": result["stage"],
        "r_gross": r_gross,
        "r_net": r_net,
        **{f"ret{n}": _return(bars, index, n) for n in RETURN_HORIZONS},
        "atr_pct": _quantize(day["atr"] / close, "0.0001"),
        "off_high": _quantize(close / high - 1, "0.001"),
        "trend": day["trend"],
    }


def _skipped() -> dict:
    return {
        "status": "skipped", "reason": "active_plan", "fill_session": None, "fill_price": None, "exit_session": None,
        "exit_price": None, "exit_reason": None, "sessions_held": None, "r_multiple": None, "sells": [], "stage": 0,
    }


def _walk(bars: list[dict], day: dict, plan: dict, context, params: BacktestParams) -> dict:
    """The plan through ``hypothetical()``: bars from 399 before the signal day to the end of the data, at most
    ``hold_cap`` sessions held. The fill is the zone fill: a plan fills only on a day the price was in its entry zone,
    at the open clamped into the zone, so a gap below the zone is no fill."""
    return hypothetical(
        plan=plan, bars=bars[max(0, day["index"] - PRIOR_BARS):], context=context, max_sessions=params.hold_cap,
        zone_fill=True,
    )


def ticker_trades(bars: list[dict], *, ticker: str, signal_params: SignalParams, params: BacktestParams,
                  level_text: dict[str, str] = LEVEL_TEXT, start: date | None = None) -> list[dict]:
    """Every signal trade of one stock, ascending by signal day (``start`` as in ``replay_signals``). A signal on or
    before the end of the previous trade, or while it is still on, is a row with status ``skipped`` and reason
    ``active_plan`` and is not walked. A plan that never filled holds the stock until its expiry, or until the day the
    close broke its stop (``void_session``: the daily flow voids the plan that day and a later signal gets a new one).
    A plan that has not filled while the bars end before its expiry is ``unfinished``: nothing is known yet."""
    context = day_context(bars, signal_params)
    rows: list[dict] = []
    busy_until: date | None = None
    on = False  # the last trade is unfinished
    for day in replay_signals(bars, start=start, signal_params=signal_params, window=params.window):
        plan = hypothetical_plan(day, valid_sessions=params.valid_sessions, level_text=level_text)
        if on or (busy_until is not None and day["session"] <= busy_until):
            result = _skipped()
        else:
            result = _walk(bars, day, plan, context, params)
            if (result["status"], result["reason"]) == ("not_filled", "never_in_zone") and (
                    bars[-1]["price_date"] < plan["valid_until"]):
                result = {**result, "status": "unfinished", "reason": None}  # the validity window is not over yet
            on = result["status"] == "unfinished"
            if result["status"] == "not_filled":
                busy_until = result.get("void_session") or plan["valid_until"]
            else:
                busy_until = result["exit_session"]
        rows.append(
            trade_row(ticker=ticker, day=day, plan=plan, result=result, bars=bars, control=False, params=params))
    return rows


def control_trades(bars: list[dict], *, ticker: str, signal_days: set[date], signal_params: SignalParams,
                   params: BacktestParams, level_text: dict[str, str] = LEVEL_TEXT,
                   start: date | None = None) -> list[dict]:
    """The control group of one stock: per calendar year, ``control_per_year`` sessions drawn with a seeded
    ``random.Random`` from those with a check-up status ``ok``, a positive ATR, no buy signal (``signal_days``) and at
    least one later bar. The plan is the signal plan with the stop ``control_stop_atr`` ATR under the close; control
    trades never skip for an earlier one. Same inputs, same days."""
    replay = _Replay(bars, start=start, signal_params=signal_params, window=params.window)
    candidates: dict[int, list[int]] = {}
    for t in replay.days:
        if t < len(bars) - 1 and bars[t]["price_date"] not in signal_days and replay.ok(t):
            atr = replay.series.atr(t)
            if atr is not None and atr > 0:
                candidates.setdefault(bars[t]["price_date"].year, []).append(t)
    context = day_context(bars, signal_params)
    rows: list[dict] = []
    for year in sorted(candidates):
        pool = candidates[year]
        rng = random.Random(f"{params.control_seed}:{ticker}:{year}")
        drawn = rng.sample(pool, min(params.control_per_year, len(pool)))
        for t in sorted(drawn):
            close, atr = replay.series.c[t], replay.series.atr(t)
            day = replay.day(t, kinds=[], stop=close - params.control_stop_atr * atr)
            plan = hypothetical_plan(day, valid_sessions=params.valid_sessions, level_text=level_text)
            result = _walk(bars, day, plan, context, params)
            rows.append(
                trade_row(ticker=ticker, day=day, plan=plan, result=result, bars=bars, control=True, params=params))
    return rows


# ---------------------------------------------------------------- the market and industry readings of every day

def _closes(bars: list[dict]) -> tuple[dict[date, int], list]:
    history = sorted(bars, key=lambda bar: bar["price_date"])
    return {bar["price_date"]: i for i, bar in enumerate(history)}, [bar["adj_close"] for bar in history]


def regime_by_day(pool_bars: dict[str, list[dict]], days: list[date]) -> dict[date, str]:
    """``regime.label(breadth(pool_bars, day))`` for each day: the moving averages are taken the way ``breadth`` takes
    them (same slices, same sums) so the label is the same, only the bars are sorted once. The bars must carry
    ``adj_close``, which is what ``breadth`` reads."""
    prepared = [_closes(bars) for bars in pool_bars.values()]
    out: dict[date, str] = {}
    for day in days:
        eligible_50 = above_50 = eligible_200 = above_200 = 0
        for position, closes in prepared:
            i = position.get(day)
            if i is None:
                continue
            last = closes[i]
            if i + 1 >= 50:
                eligible_50 += 1
                above_50 += last > sum(closes[i - 49:i + 1]) / 50
            if i + 1 >= 200:
                eligible_200 += 1
                above_200 += last > sum(closes[i - 199:i + 1]) / 200
        out[day] = label({
            "eligible_200": eligible_200,
            "pct_200": above_200 / eligible_200 if eligible_200 else None,
            "pct_50": above_50 / eligible_50 if eligible_50 else None,
        })
    return out


def industry_tiers_by_day(pool_bars: dict[str, list[dict]], spy_bars: list[dict], groups: dict[str, str | None],
                          days: list[date], *, min_group: int) -> dict[date, dict[str, str]]:
    """``{day: {industry: tier}}`` equal to the ``tier`` of every group in ``facts.factors.industry_strength`` on
    that day: share of members above their 50-day mean and median 20-day relative strength against SPY, ranked over
    the groups with at least ``min_group`` eligible members and cut into thirds. Same arithmetic, bars sorted once.
    The bars (stocks and SPY) must carry ``adj_close``, which is what ``industry_strength`` reads."""
    members: dict[str, int] = {}
    prepared: list[tuple[str, dict[date, int], list]] = []
    for ticker, group in groups.items():
        if group is None:
            continue
        members[group] = members.get(group, 0) + 1
        if ticker in pool_bars:
            prepared.append((group, *_closes(pool_bars[ticker])))
    spy_history = sorted(spy_bars, key=lambda bar: bar["price_date"])
    spy_dates = [bar["price_date"] for bar in spy_history]
    spy_closes = [bar["adj_close"] for bar in spy_history]
    out: dict[date, dict[str, str]] = {}
    for day in days:
        known = bisect_right(spy_dates, day)
        spy_ret20 = (spy_closes[known - 1] / spy_closes[known - RS_SAMPLES] - 1) if known >= RS_SAMPLES else None
        eligible: dict[str, int] = {}
        above: dict[str, int] = {}
        rs20s: dict[str, list] = {}
        for group, position, closes in prepared:
            i = position.get(day)
            if i is None:
                continue
            if i + 1 >= ABOVE_MA_SAMPLES:
                eligible[group] = eligible.get(group, 0) + 1
                if closes[i] > sum(closes[i + 1 - ABOVE_MA_SAMPLES:i + 1]) / ABOVE_MA_SAMPLES:
                    above[group] = above.get(group, 0) + 1
            if spy_ret20 is not None and i + 1 >= RS_SAMPLES:
                rs20s.setdefault(group, []).append(closes[i] / closes[i + 1 - RS_SAMPLES] - 1 - spy_ret20)
        median = {group: statistics.median(values) for group, values in rs20s.items() if values}
        ranked = sorted(
            (group for group in members if eligible.get(group, 0) >= min_group),
            key=lambda g: (-(above.get(g, 0) / eligible[g]), math.inf if g not in median else -median[g], g),
        )
        k, cut = len(ranked), math.ceil(len(ranked) / 3)
        tiers = dict.fromkeys(members, "insufficient")
        for rank, group in enumerate(ranked, start=1):
            tiers[group] = ("neutral" if k < 3 else "favorable" if rank <= cut else
                            "unfavorable" if rank > k - cut else "neutral")
        out[day] = tiers
    return out
