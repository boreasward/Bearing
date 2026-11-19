"""The five daily signals: each fires on the shortest series that meets the spec, and fails when one condition is removed.

Every "needs each condition" case starts from the firing series and changes exactly one thing; ``failure`` reports
which condition stopped it, so a case cannot pass because something else broke.
"""

import copy
from decimal import ROUND_HALF_UP
from decimal import Decimal as D

import pytest
from bars_support import (
    UPTREND_HEAD, breakout_bars, lower_high_bars, make_bars, oversold_bars, pullback_bars, ramp,
)

from investment_assistant.analysis.signals import (
    BUY_KINDS, HOLD_KINDS, SIGNAL_TEXT, Series, SignalParams, _raw, signals_on,
)
from investment_assistant.analysis.swings import swing_points
from investment_assistant.derivation.indicators._price_math import atr14


def kinds(bars, **kw):
    return [s["kind"] for s in signals_on(bars, **kw)]


def signal(bars, kind):
    return next(s for s in signals_on(bars) if s["kind"] == kind)


def failure(bars, kind, *, t=None, params=SignalParams()):
    """None when the raw condition holds on session ``t`` (default: the last), else the code of the first failed one."""
    result = _raw(Series(bars, params), kind, len(bars) - 1 if t is None else t)
    return result if isinstance(result, str) else None


def cents(x):
    return x.quantize(D("0.01"), ROUND_HALF_UP)


def test_constants():
    assert BUY_KINDS == ("pullback_end", "range_breakout", "oversold_base")
    assert HOLD_KINDS == ("trend_break", "weakening")
    assert SIGNAL_TEXT == {"pullback_end": "回调结束", "range_breakout": "整理突破", "oversold_base": "超跌企稳",
                           "trend_break": "趋势破坏", "weakening": "形态走弱"}


def test_pullback_end_fires():
    bars = pullback_bars()
    found = signal(bars, "pullback_end")
    assert found["stop"] == cents(D("146.5") - D("0.25") * atr14(bars))   # P - 0.25 ATR, to the cent
    assert found["stop"] == D("145.91")
    assert found["facts"]["pullback_low"] == D("146.5")
    assert found["facts"]["high"] == D("155.5")


def _with(mutate):
    bars = copy.deepcopy(pullback_bars())
    mutate(bars)
    return bars


def _today_volume_ratio_1_1(bars):
    bars[-1]["volume"] = (sum(b["volume"] for b in bars[-20:-1]) * 11 / 189).quantize(D("0.001"))  # ratio 1.1000


def _close_below_swing_low(bars):
    bars[77]["close"], bars[77]["low"] = D("138"), D("137.5")   # a pullback close under the 138.5 swing low


@pytest.mark.parametrize("mutate, why", [
    (lambda b: b[-1].update(low=D("146.0")), "new_low_today"),                     # today's low under P = 146.5
    (lambda b: [b[i].update(volume=D(1400)) for i in range(75, 79)], "volume_not_dry"),   # 1400 >= 0.8 * 1500
    (_today_volume_ratio_1_1, "volume_ratio_low"),
    (lambda b: b[64].update(low=D("127")), "trend_not_up"),                        # a lower swing low: yesterday is flat
    (_close_below_swing_low, "closed_below_swing_low"),
], ids=["new_low_today", "dry_volume", "volume_ratio_1_1", "yesterday_not_up", "closed_below_swing_low"])
def test_pullback_end_needs_each_condition(mutate, why):
    assert failure(pullback_bars(), "pullback_end") is None
    bars = _with(mutate)
    assert failure(bars, "pullback_end") == why
    assert "pullback_end" not in kinds(bars)


def test_pullback_low_must_be_within_the_five_sessions_before_today():
    # P (session 78) is wait + 1 sessions before today: t-5 still counts, t-6 does not.
    assert failure(pullback_bars(wait=1), "pullback_end") is None
    at_five = pullback_bars(wait=4)
    assert failure(at_five, "pullback_end") is None and "pullback_end" in kinds(at_five)
    assert len(at_five) - 1 - 78 == 5
    at_six = pullback_bars(wait=5)
    assert failure(at_six, "pullback_end") == "low_too_old" and "pullback_end" not in kinds(at_six)


def test_range_breakout_fires_and_picks_midpoint_stop_when_far():
    bars = breakout_bars()                       # 15 sessions 99.5 to 103.0 = 3.5 ATR, today 106 on volume ratio 1.9
    found = signal(bars, "range_breakout")
    assert found["facts"]["range_atr"] == D("3.5")
    assert found["facts"]["stop_basis"] == "middle"
    # the lower edge less 0.25 ATR is 6.75 ATR from the close, more than 3: stop at the midpoint less 0.25 ATR
    assert found["stop"] == cents((D("99.5") + D("103")) / 2 - D("0.25") * D("1"))
    assert found["stop"] == D("101.00")


def test_range_breakout_keeps_the_lower_edge_stop_when_near():
    near = breakout_bars(drift=1.0, close=102.0)  # range 99.5 to 101.5; 102.0 - 99.25 = 2.75 ATR, not over 3
    found = signal(near, "range_breakout")
    assert found["facts"]["stop_basis"] == "low" and found["stop"] == D("99.25")   # lower edge less 0.25 ATR


def test_range_breakout_needs_volume_and_tight_range():
    assert failure(breakout_bars(), "range_breakout") is None
    low_volume = breakout_bars(volume=1400)      # volume ratio 1.37
    assert failure(low_volume, "range_breakout") == "volume_ratio_low" and "range_breakout" not in kinds(low_volume)
    wide = breakout_bars(drift=3.5, close=108)   # range 4.5 ATR
    assert failure(wide, "range_breakout") == "range_too_wide" and "range_breakout" not in kinds(wide)


def test_oversold_base_fires():
    bars = oversold_bars()
    found = signal(bars, "oversold_base")
    assert found["facts"]["low"] == D("69.5") and found["facts"]["high_252"] == D("100.5")
    assert found["facts"]["higher_low"] == D("72.5")
    assert found["stop"] == cents(D("72.5") - D("0.25") * atr14(bars))   # L2 - 0.25 ATR
    assert found["stop"] == D("72.17")


def test_oversold_base_needs_drawdown_and_higher_low():
    assert failure(oversold_bars(), "oversold_base") is None
    shallow = oversold_bars(low_close=80.5, higher_close=83.5, today=89)    # low 80 against 100.5: 20% down
    assert failure(shallow, "oversold_base") == "drawdown_too_small" and "oversold_base" not in kinds(shallow)
    assert failure(shallow, "oversold_base", params=SignalParams(oversold_drawdown=D("0.15"))) is None  # only that
    lower = oversold_bars(higher_close=68)       # the second low is under the first: no higher low after it
    assert failure(lower, "oversold_base") == "no_higher_low" and "oversold_base" not in kinds(lower)
    already_above = copy.deepcopy(oversold_bars())
    already_above[-2]["close"] = D("78")         # yesterday already over the 20-day average
    assert failure(already_above, "oversold_base") == "no_cross_above_ma20"
    assert "oversold_base" not in kinds(already_above)


def _two_breakouts(inside: int):
    """20 quiet sessions, a mild breakout on session 20 (close 102.8 over the 102.0 top, 3000 shares), ``inside``
    sessions closing at 102.5 on normal volume, then a close at 104.0 on 3000 shares."""
    closes = [*ramp((0, 100), (5, 100), (19, 101.5)), 102.8, *([102.5] * inside), 104.0]
    volumes = [1000] * 20 + [3000] + [1000] * inside + [3000]
    return make_bars(closes, volumes=volumes)


def test_buy_signal_does_not_repeat_within_ten_sessions():
    # Day 2 after the breakout: the raw condition still holds (a higher close, volume again), but it is no first.
    bars = _two_breakouts(0)
    assert failure(bars, "range_breakout", t=20) is None and failure(bars, "range_breakout", t=21) is None
    assert "range_breakout" in kinds(bars[:21])
    assert "range_breakout" not in kinds(bars)
    # Raw condition false for ten sessions, then true again on session 12: it appears.
    bars = _two_breakouts(10)
    assert failure(bars, "range_breakout", t=20) is None
    assert all(failure(bars, "range_breakout", t=i) is not None for i in range(21, 31))
    assert failure(bars, "range_breakout", t=31) is None
    assert "range_breakout" in kinds(bars[:21]) and "range_breakout" in kinds(bars)
    # One session sooner (raw true again on session 11 after the breakout) it is still inside the ten.
    early = _two_breakouts(9)
    assert failure(early, "range_breakout", t=30) is None and "range_breakout" not in kinds(early)


def _break_below_swing_low():
    """Uptrend whose last swing low is 138.5 (session 64) and last high 155.5 (session 74), then 4 points lower a day;
    session 79 closes at 135 after 139 (over 138.5): the first close under the swing low. Volume ratio 1."""
    return make_bars(ramp(*UPTREND_HEAD, (74, 155), (84, 115)))


def _break_below_ma50(volume):
    """A straight climb from 100 (swing low 99.5 at session 4, none after) to 160 at session 64, then 4 points lower
    a day: session 70 closes at 136 under the 50-day average 139.4 after 140 over 139.0, on ``volume`` shares
    (the 19 sessions before it average 1947.4 shares)."""
    closes = ramp((0, 106), (4, 100), (64, 160), (74, 120))
    volumes = [2000] * 75
    volumes[51] = 1000
    volumes[70] = volume
    return make_bars(closes, volumes=volumes)


def test_trend_break_two_ways():
    by_low = _break_below_swing_low()
    assert signal(by_low[:80], "trend_break")["facts"]["ways"] == ["swing_low"]
    assert signal(by_low[:80], "trend_break")["stop"] is None
    assert "trend_break" not in kinds(by_low[:79]) and "trend_break" not in kinds(by_low[:81])   # next day: no repeat

    by_average = _break_below_ma50(3000)                   # volume ratio 1.5 exactly: 3000 over a 2000 average
    assert signal(by_average[:71], "trend_break")["facts"]["ways"] == ["ma50"]
    assert "trend_break" not in kinds(by_average[:70]) and "trend_break" not in kinds(by_average[:72])
    thin = _break_below_ma50(2990)                         # ratio 1.495: under the line, but not on volume
    assert "trend_break" not in kinds(thin[:71])


def test_weakening_on_lower_high_with_less_volume():
    bars = lower_high_bars()
    assert "weakening" not in kinds(bars[:29])             # the high at session 26 is not yet confirmed
    assert kinds(bars[:30]) == ["weakening"]               # confirmed on session 29
    assert signal(bars[:30], "weakening")["stop"] is None
    assert "weakening" not in kinds(bars[:31])             # the next day: not new
    heavy = lower_high_bars(run_up_volume=1600)            # lower high, but the run-up was not quieter
    assert failure(heavy[:30], "weakening") == "volume_not_lower" and "weakening" not in kinds(heavy[:30])


def test_holding_signals_do_not_repeat_within_ten_sessions():
    # First close under the 138.5 swing low on session 79, back above it, then under the newer swing low (134.5, the
    # session-79 low, confirmed on 82) on session 83: the raw condition holds again, 4 sessions later.
    bars = make_bars(ramp(*UPTREND_HEAD, (74, 155), (79, 135), (80, 140), (82, 142), (83, 133)))
    assert "trend_break" in kinds(bars[:80])
    assert failure(bars, "trend_break") is None                    # raw condition on session 83 holds ...
    assert "trend_break" not in kinds(bars)                        # ... but it is no first within ten sessions
    # Raw condition false on the ten sessions before it: it appears again.
    later = make_bars(ramp(*UPTREND_HEAD, (74, 155), (79, 135), (80, 140), (91, 142), (92, 133)))
    assert failure(later, "trend_break") is None and "trend_break" in kinds(later)


def test_repeat_since_ignores_raw_breaks_before_the_purchase():
    """A holding's trend break must not be swallowed by a raw break before the plan started: with ``repeat_since`` set
    to the first session after that break, the look-back counts only sessions on or after it. Only the trend break
    takes it; the default (the watchlist check-up) is unchanged."""
    bars = make_bars(ramp(*UPTREND_HEAD, (74, 155), (79, 135), (80, 140), (82, 142), (83, 133)))
    assert "trend_break" not in kinds(bars)                                   # raw break on session 79: swallowed
    since = bars[80]["price_date"]
    assert "trend_break" in kinds(bars, repeat_since=since)                   # bought after it: a first break
    assert "trend_break" not in kinds(bars, repeat_since=bars[79]["price_date"])   # bought on the break day: swallowed
    assert "trend_break" not in kinds(bars, repeat_since=None)
    # a break after the purchase still blocks the repeat: since = session 78 sees the session-79 break
    assert "trend_break" not in kinds(bars, repeat_since=bars[78]["price_date"])


def test_weakening_needs_a_swing_low_between_the_two_highs():
    assert kinds(lower_high_bars()[:30]) == ["weakening"]
    bars = copy.deepcopy(lower_high_bars()[:30])
    for i in range(11, 30):                                        # lows only ever slide: no swing low after session 10
        bars[i]["low"] = D("110") - D("0.1") * (i - 11)
    assert [p["index"] for p in swing_points(bars)["lows"]] == [4]
    assert failure(bars, "weakening") == "no_swing_low_between" and "weakening" not in kinds(bars)


def test_short_history_gives_no_signal_and_no_error():
    bars = make_bars(list(range(100, 110)))
    assert signals_on(bars) == [] and signals_on([]) == []
    for kind in (*BUY_KINDS, *HOLD_KINDS):
        assert failure(bars, kind) is not None


def test_params_default_to_the_spec_and_accept_overrides():
    p = SignalParams()
    assert (p.swing_k, p.level_lookback, p.gap_lookback, p.big_bar_lookback) == (3, 120, 120, 60)
    assert (p.pullback_high_sessions, p.pullback_low_sessions, p.pullback_min_sessions) == (20, 5, 3)
    assert (p.breakout_sessions, p.oversold_lookback, p.no_repeat_sessions) == (15, 60, 10)
    assert (p.stop_buffer_atr, p.oversold_drawdown, p.breakout_max_range_atr) == (D("0.25"), D("0.25"), D(4))
    assert SignalParams(oversold_drawdown=0.3).oversold_drawdown == D("0.3")   # config overrides arrive as floats
