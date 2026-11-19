"""The check-up of one stock: trend state, key levels, nearest levels, fixed-sentence reasons, determinism."""

import copy
from decimal import Decimal as D

from bars_support import (
    UPTREND_HEAD, breakout_bars, lower_high_bars, make_bars, oversold_bars, pullback_bars, ramp, uptrend_closes,
)

from investment_assistant.analysis.checkup import (
    LEVEL_TEXT, TREND_TEXT, _signal_reason, checkup, key_levels, nearest, trend_state,
)
from investment_assistant.analysis.signals import Series, SignalParams, signals_on
from investment_assistant.analysis.swings import swing_points
from investment_assistant.derivation.indicators._price_math import atr14

P = SignalParams()


def trend_of(closes):
    bars = make_bars(closes)
    return trend_state(bars, swing_points(bars), params=P)


def test_texts():
    assert TREND_TEXT == {"up": "上升", "down": "下降", "flat": "横盘", "insufficient": "数据不足"}
    assert LEVEL_TEXT == {
        "swing_high": "波段高点", "swing_low": "波段低点", "ma20": "20 日线", "ma50": "50 日线", "ma200": "200 日线",
        "high_252": "52 周高点", "low_252": "52 周低点", "gap_top": "缺口上沿", "gap_bottom": "缺口下沿",
        "big_bar_high": "放量 K 线高点", "big_bar_low": "放量 K 线低点",
    }


def test_trend_up_down_flat():
    up = uptrend_closes((74, 155), (80, 149))                    # highs 115.5 .. 155.5 and lows 108.5 .. 138.5 climb
    assert trend_of(up) == "up"
    assert trend_of([400 - x for x in up]) == "down"             # the mirror image
    # The 50-day line is still rising and the close is above it, but the last swing high (143.5) is under the one
    # before (145.5).
    assert trend_of(uptrend_closes((74, 143), (80, 138))) == "flat"


def test_short_history_is_insufficient_not_an_error():
    bars = make_bars(uptrend_closes()[:30])
    result = checkup(bars)
    assert result["status"] == "insufficient" and result["trend"] == "insufficient"
    assert result["signals"] == []
    assert result["session"] == bars[-1]["price_date"] and result["close"] == bars[-1]["close"]
    assert result["reasons"] and "数据不足" in result["reasons"][0]
    kinds = {x["kind"] for x in result["levels"]}
    assert {"swing_high", "swing_low", "ma20"} <= kinds                  # what 30 bars can give
    assert not kinds & {"ma50", "ma200", "high_252", "low_252"}          # what they cannot
    empty = checkup([])
    assert empty["status"] == "insufficient" and empty["session"] is None and empty["levels"] == []


def test_enough_bars_but_fewer_than_two_swing_pairs_is_insufficient():
    bars = make_bars(ramp((0, 100), (70, 170)))                  # a straight climb: no swing point at all
    result = checkup(bars)
    assert len(bars) >= 60 and result["status"] == "insufficient" and result["signals"] == []
    assert any(x["kind"] == "ma50" for x in result["levels"])


def test_same_bars_same_checkup():
    bars = pullback_bars()
    first, second = checkup(bars), checkup(copy.deepcopy(bars))
    assert first == second
    assert first["signals"][0]["kind"] == "pullback_end"


def test_checkup_fields_and_previous_trend():
    bars = pullback_bars()
    result = checkup(bars)
    assert result["status"] == "ok" and result["trend"] == "up" and result["prev_trend"] == "up"
    assert result["session"] == bars[-1]["price_date"] and result["close"] == D("150.5")
    assert result["atr"] == atr14(bars)
    flat_day = checkup(make_bars(uptrend_closes((74, 143), (80, 138))))
    assert flat_day["trend"] == "flat"


def test_trend_on_each_day_is_the_trend_of_the_truncated_bars():
    # The signals read the trend of "yesterday" off one precomputed series; truncating must give the same answer.
    bars = pullback_bars()
    series = Series(bars, P)
    for t in range(len(bars)):
        head = bars[:t + 1]
        assert series.trend(t) == trend_state(head, swing_points(head), params=P), t


def _levels_bars():
    """43 sessions, true range 2 (ATR passed as 1): swing highs 20 (session 9) and 20.3 (17) 0.3 ATR apart; an up-gap
    on session 26 (low 23 over the previous high 16) never filled; a big bar on 35 (24 to 30, 5000 shares)."""
    highs = ramp((0, 10), (9, 20), (13, 17), (17, 20.3), (21, 16), (25, 16)) + [D(24)] * 9 + [D(25)] * 8
    lows = [h - 2 for h in highs]
    for i in range(26, 43):
        lows[i] = highs[i] - 1
    highs[35], lows[35] = D(30), D(24)
    volumes = [1000] * 43
    volumes[35] = 5000
    return make_bars(highs=highs, lows=lows, volumes=volumes)


def _levels(bars):
    return key_levels(bars, swing_points(bars), atr=D(1), params=P)


def test_key_levels_sources_and_merge():
    levels = _levels(_levels_bars())
    swing_highs = [x["price"] for x in levels if x["kind"] == "swing_high"]
    assert D("20.3") in swing_highs and D("20") not in swing_highs        # 0.3 ATR apart: only the newer stays
    assert {x["price"] for x in levels if x["kind"] == "gap_top"} == {D(23)}
    assert {x["price"] for x in levels if x["kind"] == "gap_bottom"} == {D(16)}
    assert {x["price"] for x in levels if x["kind"] == "big_bar_high"} == {D(30)}
    assert {x["price"] for x in levels if x["kind"] == "big_bar_low"} == {D(24)}
    assert any(x["kind"] == "ma20" and x["date"] is None for x in levels)
    assert all({"price", "kind", "date"} == set(x) and x["kind"] in LEVEL_TEXT for x in levels)
    assert all(x["date"] is not None for x in levels if x["kind"] in ("swing_high", "gap_top", "big_bar_high"))
    assert [x["price"] for x in levels] == sorted((x["price"] for x in levels), reverse=True)
    gap_date = _levels_bars()[26]["price_date"]
    assert {x["date"] for x in levels if x["kind"].startswith("gap")} == {gap_date}


def test_swing_points_at_least_half_an_atr_apart_both_stay():
    bars = _levels_bars()
    bars[17]["high"] = D("20.6")                       # 20.6 - 20 = 0.6 ATR: no longer merged
    swing_highs = [x["price"] for x in _levels(bars) if x["kind"] == "swing_high"]
    assert D("20.6") in swing_highs and D("20") in swing_highs


def test_filled_gap_is_not_a_level():
    bars = _levels_bars()
    assert any(x["kind"].startswith("gap") for x in _levels(bars))
    bars[30]["low"] = D("15.5")                        # a later low back under the previous high (16)
    assert not any(x["kind"].startswith("gap") for x in _levels(bars))


def test_levels_with_a_year_of_history():
    bars = make_bars(ramp((0, 100), (259, 230)))
    levels = {x["kind"]: x for x in key_levels(bars, swing_points(bars), atr=D(1), params=P)}
    assert {"ma20", "ma50", "ma200", "high_252", "low_252"} <= set(levels)
    assert levels["high_252"]["price"] == max(b["high"] for b in bars[-252:])
    assert levels["low_252"]["price"] == min(b["low"] for b in bars[-252:])
    assert levels["low_252"]["date"] == bars[-252]["price_date"] and levels["ma200"]["date"] is None
    assert levels["ma20"]["price"] == sum(b["close"] for b in bars[-20:]) / 20


def _bars_from(rows):
    """``(high, low, close, volume)`` per session."""
    highs, lows, closes, volumes = (list(x) for x in zip(*rows))
    return make_bars(closes, highs=highs, lows=lows, volumes=volumes)


CALM = (D("100.5"), D("99.5"), D(100), D(1000))        # range 1
WILD = (D(110), D(98), D(104), D(1000))                # range 12
BAR = (D(102), D(100), D(101), D(5000))                # range 2, five times the volume
BIG_KINDS = {"big_bar_high", "big_bar_low"}


def _big_bar_levels(bars):
    return {x["kind"]: x for x in key_levels(bars, swing_points(bars), atr=atr14(bars), params=P)
            if x["kind"] in BIG_KINDS}


def test_big_bar_uses_its_own_days_atr():
    # Calm sessions, a 2-point bar on 5000 shares (ATR of its day about 1.07: a big bar), then wild sessions that
    # push today's ATR to 12: against today's ATR it would be too small, against its own day's it qualifies.
    wild_after = _bars_from([CALM] * 25 + [BAR] + [WILD] * 14)
    assert atr14(wild_after) == D(12)
    found = _big_bar_levels(wild_after)
    assert found["big_bar_high"]["price"] == D(102) and found["big_bar_low"]["price"] == D(100)
    assert found["big_bar_high"]["date"] == wild_after[25]["price_date"]

    # The mirror image: wild sessions, a 6-point bar (against an ATR of about 11.6 of its day: not big), then calm
    # sessions that bring today's ATR down to 1, against which 6 points would look big.
    big_range = (D(106), D(100), D(103), D(5000))
    calm_after = _bars_from([WILD] * 25 + [big_range] + [CALM] * 20)
    assert atr14(calm_after) == D(1)
    assert _big_bar_levels(calm_after) == {}


def test_zero_atr_does_not_raise():
    # A series that ends in 15 flat bars (high = low = close), then a breakout bar: yesterday's ATR is 0.
    base = uptrend_closes((74, 155), (80, 149))
    rows = [(c + D("0.5"), c - D("0.5"), c, D(1000)) for c in base] + [(D(149), D(149), D(149), D(1000))] * 15
    rows.append((D("155.5"), D("154.5"), D(155), D(3000)))
    bars = _bars_from(rows)
    assert atr14(bars[:-1]) == 0
    result = checkup(bars)                                           # no division by zero
    assert result["status"] == "ok" and "range_breakout" not in [x["kind"] for x in result["signals"]]
    flat = _bars_from([(D(100), D(100), D(100), D(1000))] * 80)      # today's ATR is 0 too
    assert checkup(flat)["atr"] == 0 and signals_on(flat) == []
    assert key_levels(flat, swing_points(flat), atr=D(0), params=P)  # levels still computed without an ATR unit


def test_nearest_gives_four_each_side():
    day = make_bars([1])[0]["price_date"]
    levels = [{"price": D(p), "kind": "swing_high", "date": day} for p in (101, 102, 103, 104, 105, 106)]
    levels += [{"price": D(p), "kind": "swing_low", "date": day} for p in (99, 95)]
    got = nearest(levels, D(100))
    assert [x["price"] for x in got["above"]] == [D(101), D(102), D(103), D(104)]
    assert [x["price"] for x in got["below"]] == [D(99), D(95)]
    assert [x["price"] for x in nearest(levels, D(100), n=2)["above"]] == [D(101), D(102)]
    assert nearest([], D(100)) == {"above": [], "below": []}


def test_reasons_are_fixed_sentences():
    reasons = checkup(pullback_bars())["reasons"]
    assert "收盘在 50 日线上方，50 日线向上" in reasons
    assert "最近两个波段高点抬高，最近两个波段低点抬高" in reasons
    assert reasons[-1] == ("回调结束：2026-04-17 波段高点 155.50 之后缩量回调，2026-04-23 最低 146.50，"
                           "靠近 20 日线 146.35；今日放量阳线收在昨日最高之上，量比 2.36")
    assert len(reasons) == 3                              # the trend, the swings, and the one signal


def test_every_signal_has_a_reason_sentence():
    sentences = {}
    for bars in (pullback_bars(), breakout_bars(), oversold_bars(), lower_high_bars()[:30]):
        for sig in signals_on(bars):
            sentences[sig["kind"]] = _signal_reason(sig)
    assert sentences["range_breakout"] == "整理突破：前 15 个交易日区间 99.50 至 103.00（3.50 倍 ATR），今日收盘 106.00 突破上沿，量比 1.90"
    assert sentences["oversold_base"].startswith("超跌企稳：最低价 69.50（2026-03-09）比 252 日高点 100.50 低 30.8%")
    high_bars = lower_high_bars()
    assert sentences["weakening"] == (
        f"形态走弱：新确认的波段高点 116.50（{high_bars[26]['price_date']}）低于前一个 120.50"
        f"（{high_bars[10]['price_date']}），这段上涨日均量 800 小于前一段 1500")
    assert set(sentences) == {"pullback_end", "range_breakout", "oversold_base", "weakening"}
    by_low = make_bars(ramp(*UPTREND_HEAD, (74, 155), (84, 115)))[:80]
    assert _signal_reason(signals_on(by_low)[0]) == "趋势破坏：收盘 135.00 跌破最近波段低点 138.50"
