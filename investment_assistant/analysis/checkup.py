"""The daily check-up of one stock (v3.5 spec §5.2): trend state, key price levels, and the day's signals.

A pure function of the daily bars: the same bars always give the same result. Values stay ``Decimal`` and ``date``;
turning them into JSON text is the caller's job. ``reasons`` are fixed sentences filled with the numbers behind
the trend and each signal, so the page and the brief can show *why* without asking a model.
"""
from __future__ import annotations

from decimal import ROUND_HALF_UP, Decimal
from typing import Any

from investment_assistant.analysis.signals import (
    MA_SLOW, SIGNAL_TEXT, Series, SignalParams, signals_on, trend_label,
)
from investment_assistant.analysis.swings import swing_points
from investment_assistant.core.texts import price_text
from investment_assistant.derivation.indicators._price_math import atr14

TREND_TEXT: dict[str, str] = {"up": "上升", "down": "下降", "flat": "横盘", "insufficient": "数据不足"}
LEVEL_TEXT: dict[str, str] = {
    "swing_high": "波段高点", "swing_low": "波段低点", "ma20": "20 日线", "ma50": "50 日线", "ma200": "200 日线",
    "high_252": "52 周高点", "low_252": "52 周低点", "gap_top": "缺口上沿", "gap_bottom": "缺口下沿",
    "big_bar_high": "放量 K 线高点", "big_bar_low": "放量 K 线低点",
}

MIN_BARS = 60   # 50-session average plus the 10-session look-back for its slope

# Fixed sentences (module constants so the wording lives in one place).
REASON_INSUFFICIENT = "数据不足：日线 {bars} 根，已确认的波段高点 {highs} 个、波段低点 {lows} 个"
REASON_AVERAGE = "{close}，{slope}"
REASON_SWINGS = "最近两个波段高点{high}，最近两个波段低点{low}"
CLOSE_VS_MA50 = {1: "收盘在 50 日线上方", -1: "收盘在 50 日线下方", 0: "收盘与 50 日线持平"}
MA50_SLOPE = {1: "50 日线向上", -1: "50 日线向下", 0: "50 日线走平"}
SWING_MOVE = {1: "抬高", -1: "降低", 0: "持平"}
SIGNAL_REASON = {
    "pullback_end": "回调结束：{high_date} 波段高点 {high} 之后缩量回调，{pullback_date} 最低 {pullback_low}，"
                    "靠近 {support} {support_price}；今日放量阳线收在昨日最高之上，量比 {volume_ratio}",
    "range_breakout": "整理突破：前 15 个交易日区间 {range_low} 至 {range_high}（{range_atr} 倍 ATR），"
                      "今日收盘 {close} 突破上沿，量比 {volume_ratio}",
    "oversold_base": "超跌企稳：最低价 {low}（{low_date}）比 252 日高点 {high_252} 低 {drawdown}，"
                     "之后低点抬高到 {higher_low}（{higher_low_date}），今日收盘 {close} 站上 20 日线 {ma20}",
    "weakening": "形态走弱：新确认的波段高点 {new_high}（{new_high_date}）低于前一个 {previous_high}"
                 "（{previous_high_date}），这段上涨日均量 {run_up_avg_volume} 小于前一段 {previous_run_up_avg_volume}",
}
TREND_BREAK_REASON = {
    "swing_low": "收盘 {close} 跌破最近波段低点 {swing_low}",
    "ma50": "放量收盘 {close} 跌破 50 日线 {ma50}，量比 {volume_ratio}",
}


def _sign(a: Decimal, b: Decimal) -> int:
    return (a > b) - (a < b)


def _ratio(x: Decimal) -> str:
    return f"{x.quantize(Decimal('0.01'), ROUND_HALF_UP):f}"


def trend_state(bars: list[dict], swings: dict[str, list[dict]], *, params: SignalParams) -> str:
    """Trend as of the last bar, from the confirmed swing points passed in. ``up`` / ``down`` / ``flat`` /
    ``insufficient`` (fewer bars than the 50-session average and its slope need, or fewer than two of each swing)."""
    n, before = len(bars), params.ma_slope_sessions
    if n < MA_SLOW + before:
        return "insufficient"
    s = Series(bars, params)
    return trend_label(s.c[-1], s.ma(MA_SLOW, n - 1), s.ma(MA_SLOW, n - 1 - before), swings["highs"], swings["lows"])


def key_levels(bars: list[dict], swings: dict[str, list[dict]], *, atr: Decimal | None,
               params: SignalParams) -> list[dict]:
    """Price levels around the last close, each ``{"price", "kind", "date"}``, highest price first.

    ``atr`` (today's) is the distance unit of the swing-point merge; without one (fewer than 15 bars, or zero) the
    points are not merged. A big bar is judged against the ATR of its own day, and skipped when that is unknown or zero.
    """
    s, n = Series(bars, params), len(bars)
    out: list[dict] = []

    for kind, points in (("swing_high", swings["highs"]), ("swing_low", swings["lows"])):
        kept: list[dict] = []
        for point in sorted((p for p in points if p["index"] >= n - params.level_lookback),
                            key=lambda p: -p["index"]):     # newest first: of two close points the newer stays
            if atr is None or atr <= 0 or all(
                    abs(point["price"] - q["price"]) >= params.level_merge_atr * atr for q in kept):
                kept.append(point)
        out += [{"price": p["price"], "kind": kind, "date": p["date"]} for p in kept]

    for size in (20, 50, 200):
        average = s.ma(size, n - 1)
        if average is not None:
            out.append({"price": average, "kind": f"ma{size}", "date": None})

    if n >= 252:
        top, bottom = max(s.h[-252:]), min(s.l[-252:])
        out.append({"price": top, "kind": "high_252",
                    "date": s.dates[max(i for i in range(n - 252, n) if s.h[i] == top)]})
        out.append({"price": bottom, "kind": "low_252",
                    "date": s.dates[max(i for i in range(n - 252, n) if s.l[i] == bottom)]})

    for i in range(max(1, n - params.gap_lookback), n):
        if s.l[i] > s.h[i - 1] and all(s.l[j] >= s.h[i - 1] for j in range(i + 1, n)):       # open up-gap
            out.append({"price": s.l[i], "kind": "gap_top", "date": s.dates[i]})
            out.append({"price": s.h[i - 1], "kind": "gap_bottom", "date": s.dates[i]})
        elif s.h[i] < s.l[i - 1] and all(s.h[j] <= s.l[i - 1] for j in range(i + 1, n)):     # open down-gap
            out.append({"price": s.l[i - 1], "kind": "gap_top", "date": s.dates[i]})
            out.append({"price": s.h[i], "kind": "gap_bottom", "date": s.dates[i]})

    for i in range(max(0, n - params.big_bar_lookback), n):
        day_atr, ratio = s.atr(i), s.volume_ratio(i)
        if day_atr is not None and day_atr > 0 and ratio is not None \
                and s.h[i] - s.l[i] >= params.big_bar_range_atr * day_atr and ratio >= params.big_bar_volume_ratio:
            out.append({"price": s.h[i], "kind": "big_bar_high", "date": s.dates[i]})
            out.append({"price": s.l[i], "kind": "big_bar_low", "date": s.dates[i]})

    return sorted(out, key=lambda x: (-x["price"], x["kind"], x["date"].toordinal() if x["date"] else 0))


def nearest(levels: list[dict], close: Decimal, *, n: int = 4) -> dict:
    """The ``n`` closest levels above and below ``close``, nearest first. A level at the close is on neither side."""
    key = lambda x: (x["kind"], x["date"].toordinal() if x["date"] else 0)  # noqa: E731 - tie-break, deterministic
    above = sorted((x for x in levels if x["price"] > close), key=lambda x: (x["price"], *key(x)))
    below = sorted((x for x in levels if x["price"] < close), key=lambda x: (-x["price"], *key(x)))
    return {"above": above[:n], "below": below[:n]}


def _trend_reasons(bars: list[dict], swings: dict[str, list[dict]], trend: str, params: SignalParams) -> list[str]:
    if trend == "insufficient":
        return [REASON_INSUFFICIENT.format(bars=len(bars), highs=len(swings["highs"]), lows=len(swings["lows"]))]
    s, n = Series(bars, params), len(bars)
    ma50, ma50_before = s.ma(MA_SLOW, n - 1), s.ma(MA_SLOW, n - 1 - params.ma_slope_sessions)
    highs, lows = swings["highs"], swings["lows"]
    return [
        REASON_AVERAGE.format(close=CLOSE_VS_MA50[_sign(s.c[-1], ma50)], slope=MA50_SLOPE[_sign(ma50, ma50_before)]),
        REASON_SWINGS.format(high=SWING_MOVE[_sign(highs[-1]["price"], highs[-2]["price"])],
                             low=SWING_MOVE[_sign(lows[-1]["price"], lows[-2]["price"])]),
    ]


def _signal_reason(signal: dict) -> str:
    kind, facts = signal["kind"], signal["facts"]
    if kind == "trend_break":
        values = {"close": price_text(facts["close"]), "swing_low": price_text(facts["swing_low"]),
                  "ma50": price_text(facts["ma50"]), "volume_ratio": _ratio(facts["volume_ratio"])
                  if facts["volume_ratio"] is not None else "—"}
        return f"{SIGNAL_TEXT[kind]}：" + "；".join(TREND_BREAK_REASON[w].format(**values) for w in facts["ways"])
    shown: dict[str, Any] = {}
    for key, value in facts.items():
        if key in ("high", "pullback_low", "support_price", "range_low", "range_high", "close", "low", "high_252",
                   "higher_low", "ma20", "new_high", "previous_high"):
            shown[key] = price_text(value)
        elif isinstance(value, Decimal):
            shown[key] = _ratio(value)
        elif hasattr(value, "isoformat"):
            shown[key] = value.isoformat()
        else:
            shown[key] = value
    if "drawdown" in facts:
        shown["drawdown"] = f"{(facts['drawdown'] * 100).quantize(Decimal('0.1'), ROUND_HALF_UP):f}%"
    if "support" in facts:
        shown["support"] = LEVEL_TEXT[facts["support"]]
    for key in ("run_up_avg_volume", "previous_run_up_avg_volume"):
        if key in facts:
            shown[key] = f"{facts[key].quantize(Decimal('1'), ROUND_HALF_UP):f}"
    return SIGNAL_REASON[kind].format(**shown)


def checkup(bars: list[dict], *, params: SignalParams = SignalParams()) -> dict:
    """``{"status", "session", "close", "atr", "trend", "prev_trend", "reasons", "levels", "signals"}``.

    ``status`` is ``insufficient`` when the history cannot give a trend (fewer than 60 bars, or fewer than two
    confirmed swing highs or lows): then no signals are computed, but the levels that can be computed are still given.
    """
    k = params.swing_k
    swings = swing_points(bars, k=k)
    trend = trend_state(bars, swings, params=params)
    previous = bars[:-1]
    prev_trend = trend_state(previous, swing_points(previous, k=k), params=params)
    atr = atr14(bars)
    ok = trend != "insufficient"
    signals = signals_on(bars, params=params) if ok else []
    reasons = _trend_reasons(bars, swings, trend, params) + [_signal_reason(sig) for sig in signals]
    return {
        "status": "ok" if ok else "insufficient",
        "session": bars[-1]["price_date"] if bars else None,
        "close": Decimal(str(bars[-1]["close"])) if bars else None,
        "atr": atr, "trend": trend, "prev_trend": prev_trend, "reasons": reasons,
        "levels": key_levels(bars, swings, atr=atr, params=params) if bars else [],
        "signals": signals,
    }
