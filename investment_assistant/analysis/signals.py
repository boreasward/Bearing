"""The five daily signals of the v3.5 check-up (spec §5.3). Pure functions of the bars passed in.

Everything is evaluated per session index ``t`` over the bars up to ``t`` only: moving averages, ATR and volume
ratio are the values of that session's bar, a swing point counts from the session that confirms it
(``k`` sessions after it), and "yesterday's trend" is the trend as of session ``t - 1``. So truncating the bars
always gives what the full series said on that day. Prices are compared as ``Decimal``, never as floats.

A signal "appears" on a session when its raw condition holds that day and did not hold on any of the
previous ``no_repeat_sessions`` sessions (all five kinds). Stops are rounded to the cent (half up) like every price shown to the user.
"""
from __future__ import annotations

from dataclasses import dataclass, fields
from datetime import date
from decimal import Decimal
from typing import Any

from investment_assistant.analysis.swings import swing_points
from investment_assistant.core.texts import price_value
from investment_assistant.derivation.indicators._price_math import atr14

BUY_KINDS = ("pullback_end", "range_breakout", "oversold_base")
HOLD_KINDS = ("trend_break", "weakening")
SIGNAL_TEXT: dict[str, str] = {
    "pullback_end": "回调结束",
    "range_breakout": "整理突破",
    "oversold_base": "超跌企稳",
    "trend_break": "趋势破坏",
    "weakening": "形态走弱",
}

MA_SLOW = 50
ATR_BARS = 15  # 14 true ranges need 15 bars


@dataclass(frozen=True)
class SignalParams:
    """The fixed defaults of spec §5.2/§5.3. Decimal fields accept ints, floats or strings (overrides from config)."""

    swing_k: int = 3
    ma_slope_sessions: int = 10
    level_lookback: int = 120
    level_merge_atr: Decimal = Decimal("0.5")
    gap_lookback: int = 120
    big_bar_lookback: int = 60
    big_bar_range_atr: Decimal = Decimal("1.5")
    big_bar_volume_ratio: Decimal = Decimal("2")
    pullback_high_sessions: int = 20
    pullback_low_sessions: int = 5
    pullback_min_sessions: int = 3
    pullback_touch_atr: Decimal = Decimal("1")
    pullback_volume_ratio: Decimal = Decimal("0.8")
    pullback_today_volume_ratio: Decimal = Decimal("1.2")
    breakout_sessions: int = 15
    breakout_max_range_atr: Decimal = Decimal("4")
    breakout_volume_ratio: Decimal = Decimal("1.5")
    breakout_far_stop_atr: Decimal = Decimal("3")
    oversold_lookback: int = 60
    oversold_drawdown: Decimal = Decimal("0.25")
    trend_break_volume_ratio: Decimal = Decimal("1.5")
    stop_buffer_atr: Decimal = Decimal("0.25")
    no_repeat_sessions: int = 10

    def __post_init__(self):
        for f in fields(self):
            if f.type in (Decimal, "Decimal"):
                object.__setattr__(self, f.name, Decimal(str(getattr(self, f.name))))


def _dec(x: Any) -> Decimal:
    return Decimal(str(x))


def _mean(values: list[Decimal]) -> Decimal:
    return sum(values) / Decimal(len(values))


def trend_label(close: Decimal, ma50: Decimal | None, ma50_before: Decimal | None,
                highs: list[dict], lows: list[dict]) -> str:
    """Spec §5.2 table. ``highs``/``lows`` are the confirmed swing points as of the day, ascending."""
    if ma50 is None or ma50_before is None or len(highs) < 2 or len(lows) < 2:
        return "insufficient"
    higher_highs, higher_lows = highs[-1]["price"] > highs[-2]["price"], lows[-1]["price"] > lows[-2]["price"]
    lower_highs, lower_lows = highs[-1]["price"] < highs[-2]["price"], lows[-1]["price"] < lows[-2]["price"]
    if close > ma50 and ma50 > ma50_before and higher_highs and higher_lows:
        return "up"
    if close < ma50 and ma50 < ma50_before and lower_highs and lower_lows:
        return "down"
    return "flat"


class Series:
    """Decimal columns of the bars plus per-session indicator values, each computed from the bars up to that session."""

    def __init__(self, bars: list[dict], params: SignalParams):
        self.bars, self.p, self.n = bars, params, len(bars)
        self.dates = [b["price_date"] for b in bars]
        self.o = [_dec(b["open"]) for b in bars]
        self.h = [_dec(b["high"]) for b in bars]
        self.l = [_dec(b["low"]) for b in bars]
        self.c = [_dec(b["close"]) for b in bars]
        self.v = [_dec(b["volume"]) for b in bars]
        self._swings: dict[str, list[dict]] | None = None
        self._cache: dict[tuple, Any] = {}

    @property
    def swings(self) -> dict[str, list[dict]]:
        if self._swings is None:
            self._swings = swing_points(self.bars, k=self.p.swing_k)
        return self._swings

    def highs_at(self, t: int) -> list[dict]:
        return [s for s in self.swings["highs"] if s["index"] <= t - self.p.swing_k]

    def lows_at(self, t: int) -> list[dict]:
        return [s for s in self.swings["lows"] if s["index"] <= t - self.p.swing_k]

    def atr(self, t: int) -> Decimal | None:
        if t < ATR_BARS - 1:
            return None
        key = ("atr", t)
        if key not in self._cache:
            self._cache[key] = atr14(self.bars[t - ATR_BARS + 1:t + 1])
        return self._cache[key]

    def ma(self, n: int, t: int) -> Decimal | None:
        if t < n - 1:
            return None
        key = ("ma", n, t)
        if key not in self._cache:
            self._cache[key] = _mean(self.c[t - n + 1:t + 1])
        return self._cache[key]

    def volume_ratio(self, t: int) -> Decimal | None:
        """Volume of the session over the 20-session mean volume including that session."""
        if t < 19:
            return None
        average = _mean(self.v[t - 19:t + 1])
        return self.v[t] / average if average else None

    def trend(self, t: int) -> str:
        key = ("trend", t)
        if key not in self._cache:
            before = t - self.p.ma_slope_sessions
            self._cache[key] = trend_label(
                self.c[t], self.ma(MA_SLOW, t), self.ma(MA_SLOW, before) if before >= 0 else None,
                self.highs_at(t), self.lows_at(t))
        return self._cache[key]


Hit = tuple[dict, "Decimal | None"]   # (facts, stop)


def _stop(level: Decimal, atr: Decimal, p: SignalParams) -> Decimal:
    return price_value(level - p.stop_buffer_atr * atr)


# ---------------------------------------------------------------- buy signals: raw condition on session t
# Each returns a Hit, or a short code naming the first condition that failed (tests assert on the code).

def _pullback_end(s: Series, t: int) -> Hit | str:
    p = s.p
    atr, ratio = s.atr(t), s.volume_ratio(t)
    if t < 1 or atr is None or atr <= 0:
        return "history"
    if s.trend(t - 1) != "up":
        return "trend_not_up"
    highs = s.highs_at(t)
    if not highs:
        return "no_swing_high"
    high = highs[-1]
    hi = high["index"]
    if t - hi > p.pullback_high_sessions - 1:
        return "high_too_old"
    if hi + 1 > t - 1:
        return "no_pullback"
    pi = min(range(hi + 1, t), key=lambda i: (s.l[i], i))     # earliest session of the lowest low
    low = s.l[pi]
    if t - pi > p.pullback_low_sessions:                      # P is never today: it is within t-5 .. t-1
        return "low_too_old"
    if pi - hi < p.pullback_min_sessions:
        return "pullback_too_short"
    if s.l[t] < low:
        return "new_low_today"
    prior_lows = [x for x in s.lows_at(t) if x["index"] < hi]
    if not prior_lows:
        return "no_prior_swing_low"
    base = prior_lows[-1]
    supports = [(kind, level) for kind, level in
                (("ma20", s.ma(20, pi)), ("ma50", s.ma(MA_SLOW, pi)), ("swing_low", base["price"]))
                if level is not None and abs(low - level) <= p.pullback_touch_atr * atr]
    if not supports:
        return "not_at_support"
    if any(s.c[i] < base["price"] for i in range(hi + 1, pi + 1)):
        return "closed_below_swing_low"
    pullback_volume = _mean(s.v[hi + 1:pi + 1])
    run_up_volume = _mean(s.v[base["index"] + 1:hi + 1])
    if not pullback_volume < p.pullback_volume_ratio * run_up_volume:
        return "volume_not_dry"
    if not (s.c[t] > s.o[t] and s.c[t] > s.h[t - 1]):
        return "no_strong_close"
    if ratio is None or ratio < p.pullback_today_volume_ratio:
        return "volume_ratio_low"
    facts = {"high": high["price"], "high_date": high["date"], "pullback_low": low, "pullback_date": s.dates[pi],
             "support": supports[0][0], "support_price": supports[0][1],
             "prior_swing_low": base["price"], "atr": atr, "volume_ratio": ratio,
             "pullback_avg_volume": pullback_volume, "run_up_avg_volume": run_up_volume}
    return facts, _stop(low, atr, p)


def _range_breakout(s: Series, t: int) -> Hit | str:
    p = s.p
    atr, ratio = s.atr(t - 1), s.volume_ratio(t)         # the ATR of yesterday, before the breakout bar
    if t < p.breakout_sessions or atr is None or atr <= 0:
        return "history"
    window = range(t - p.breakout_sessions, t)
    top, bottom = max(s.h[i] for i in window), min(s.l[i] for i in window)
    if top - bottom > p.breakout_max_range_atr * atr:
        return "range_too_wide"
    if not s.c[t] > top:
        return "no_breakout"
    if ratio is None or ratio < p.breakout_volume_ratio:
        return "volume_ratio_low"
    middle = (top + bottom) / 2
    basis, stop = "low", _stop(bottom, atr, p)
    if s.c[t] - (bottom - p.stop_buffer_atr * atr) > p.breakout_far_stop_atr * atr:
        basis, stop = "middle", _stop(middle, atr, p)
    facts = {"range_high": top, "range_low": bottom, "range_middle": middle, "range_atr": (top - bottom) / atr,
             "atr": atr, "volume_ratio": ratio, "close": s.c[t], "stop_basis": basis}
    return facts, stop


def _oversold_base(s: Series, t: int) -> Hit | str:
    p = s.p
    atr = s.atr(t)
    ma20, ma20_before = s.ma(20, t), s.ma(20, t - 1)
    if t < 1 or atr is None or atr <= 0 or ma20 is None or ma20_before is None:
        return "history"
    first = max(0, t - p.oversold_lookback + 1)
    l1_index = min(range(first, t + 1), key=lambda i: (s.l[i], i))   # earliest session of the lowest low
    lows = s.lows_at(t)
    if l1_index not in {x["index"] for x in lows}:
        return "low_not_confirmed"
    l1 = s.l[l1_index]
    high_252 = max(s.h[max(0, l1_index - 251):l1_index + 1])         # as many sessions as exist, up to 252
    if high_252 <= 0:
        return "history"
    if high_252 - l1 < p.oversold_drawdown * high_252:
        return "drawdown_too_small"
    later = [x for x in lows if x["index"] > l1_index]
    if not later or not later[-1]["price"] > l1:
        return "no_higher_low"
    l2 = later[-1]
    if not (s.c[t] > ma20 and s.c[t - 1] <= ma20_before):
        return "no_cross_above_ma20"
    facts = {"low": l1, "low_date": s.dates[l1_index], "high_252": high_252, "drawdown": (high_252 - l1) / high_252,
             "higher_low": l2["price"], "higher_low_date": l2["date"], "ma20": ma20, "close": s.c[t], "atr": atr}
    return facts, _stop(l2["price"], atr, p)


# ---------------------------------------------------------------- holding signals (shown on the list only)

def _trend_break(s: Series, t: int) -> Hit | str:
    p = s.p
    if t < 1:
        return "history"
    ways: list[str] = []
    lows = s.lows_at(t)
    level = lows[-1]["price"] if lows else None
    if level is not None and s.c[t] < level and s.c[t - 1] >= level:
        ways.append("swing_low")
    ma50, ma50_before, ratio = s.ma(MA_SLOW, t), s.ma(MA_SLOW, t - 1), s.volume_ratio(t)
    if (ma50 is not None and ma50_before is not None and ratio is not None
            and s.c[t] < ma50 and s.c[t - 1] >= ma50_before and ratio >= p.trend_break_volume_ratio):
        ways.append("ma50")
    if not ways:
        return "no_break"
    return {"ways": ways, "close": s.c[t], "swing_low": level, "ma50": ma50, "volume_ratio": ratio}, None


def _weakening(s: Series, t: int) -> Hit | str:
    highs = s.highs_at(t)
    if len(highs) < 2 or highs[-1]["index"] != t - s.p.swing_k:
        return "no_new_swing_high"
    new, previous = highs[-1], highs[-2]
    if not new["price"] < previous["price"]:
        return "not_lower_high"
    lows = s.lows_at(t)
    if not any(previous["index"] < x["index"] < new["index"] for x in lows):
        return "no_swing_low_between"

    def run_up_volume(high: dict) -> Decimal | None:
        before = [x for x in lows if x["index"] < high["index"]]
        return _mean(s.v[before[-1]["index"] + 1:high["index"] + 1]) if before else None

    recent, earlier = run_up_volume(new), run_up_volume(previous)
    if recent is None or earlier is None or not recent < earlier:
        return "volume_not_lower"
    return {"new_high": new["price"], "new_high_date": new["date"], "previous_high": previous["price"],
            "previous_high_date": previous["date"], "run_up_avg_volume": recent,
            "previous_run_up_avg_volume": earlier}, None


_RAW = {"pullback_end": _pullback_end, "range_breakout": _range_breakout, "oversold_base": _oversold_base,
        "trend_break": _trend_break, "weakening": _weakening}


def _raw(s: Series, kind: str, t: int) -> Hit | str:
    return _RAW[kind](s, t) if t >= 0 else "history"


def signals_on(bars: list[dict], *, params: SignalParams = SignalParams(), repeat_since: date | None = None) -> list[dict]:
    """The signals that appear on the last bar's session, buy signals in ``BUY_KINDS`` order, then holding ones.

    A signal of any kind appears only if its raw condition holds today and held on none of the previous
    ``no_repeat_sessions`` sessions. This does not apply the trend-insufficient gate of the check-up (no signals
    when the history gives no trend): callers should use ``checkup()``.

    ``repeat_since`` (a holding's start session) limits the no-repeat look-back of the trend break to sessions on or
    after that date, so a raw break before the purchase cannot swallow the first one after it; the other kinds and
    the default (the watchlist check-up) keep the plain rule.
    """
    if not bars:
        return []
    return signals_at(Series(bars, params), len(bars) - 1, repeat_since=repeat_since)


def signals_at(s: Series, t: int, *, kinds: tuple[str, ...] | None = None,
               repeat_since: date | None = None) -> list[dict]:
    """The signals that appear on session ``t`` of an already built series, with the rules of ``signals_on``
    (which is this on the last bar). ``kinds`` limits which kinds are evaluated (default: all five)."""
    out: list[dict] = []
    for kind in (*BUY_KINDS, *HOLD_KINDS):
        if kinds is not None and kind not in kinds:
            continue
        today = _raw(s, kind, t)
        if isinstance(today, str):
            continue
        since = repeat_since if kind == "trend_break" else None
        if any(
            not isinstance(_raw(s, kind, t - back), str)
            for back in range(1, s.p.no_repeat_sessions + 1)
            if since is None or t - back < 0 or s.dates[t - back] >= since
        ):
            continue
        out.append({"kind": kind, "stop": today[1], "facts": today[0]})
    return out
