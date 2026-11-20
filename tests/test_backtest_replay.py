"""The replay of the buy signals into hypothetical trades (v3.6 spec §5.2–§5.5): equality with the daily check-up,
no look-ahead, the skip rule, costs, the seeded control group and the historical market and industry readings."""

import random
from datetime import date
from decimal import Decimal as D

import pytest
from bars_support import make_bars, walk_bars

from investment_assistant.analysis import backtest
from investment_assistant.analysis.backtest import (
    BacktestParams, control_trades, day_context, hypothetical_plan, industry_tiers_by_day, net_r, regime_by_day,
    replay_signals, ticker_trades, trade_row,
)
from investment_assistant.analysis.checkup import LEVEL_TEXT, checkup
from investment_assistant.analysis.regime import label
from investment_assistant.analysis.signals import BUY_KINDS, Series, SignalParams
from investment_assistant.config import V3Config
from investment_assistant.derivation.indicators.breadth import breadth
from investment_assistant.facts.factors import industry_strength
from investment_assistant.facts.retrospect import _signal_context

SIGNAL = SignalParams()
PARAMS = BacktestParams()
SEEDS = (6, 14, 20)  # walk_bars(seed): all three buy signals show up after the first 320 sessions


def _trades(bars, **over):
    return ticker_trades(bars, ticker="AAAA", signal_params=SIGNAL, params=PARAMS, level_text=LEVEL_TEXT, **over)


def _scaled_after(bars, index, factor=3):
    """The bars with every price after ``index`` multiplied by ``factor``."""
    out = [dict(bar) for bar in bars]
    for bar in out[index + 1:]:
        for key in ("open", "high", "low", "close"):
            bar[key] = bar[key] * factor
    return out


@pytest.mark.parametrize("seed", SEEDS)
def test_replay_equals_checkup_day_by_day(seed):
    bars = walk_bars(seed)
    replayed = {day["session"]: day for day in replay_signals(bars, start=None, signal_params=SIGNAL)}
    seen = set()
    expected_sessions = set()
    for t in range(319, len(bars)):
        result = checkup(bars[t - 319:t + 1], params=SIGNAL)
        buys = [s for s in result["signals"] if s["kind"] in BUY_KINDS] if result["status"] == "ok" else []
        session = bars[t]["price_date"]
        if not buys:
            assert session not in replayed, f"replay has a signal on {session} that the check-up does not"
            continue
        expected_sessions.add(session)
        got = replayed[session]
        assert got["index"] == t
        assert got["kinds"] == [s["kind"] for s in buys]
        assert got["stop"] == buys[0]["stop"]
        assert (got["close"], got["atr"], got["levels"], got["trend"]) == (
            result["close"], result["atr"], result["levels"], result["trend"])
        seen.update(got["kinds"])
    assert set(replayed) == expected_sessions
    assert seen == set(BUY_KINDS)


def test_short_history_gives_no_signals():
    assert replay_signals(walk_bars(6, n=300), start=None, signal_params=SIGNAL) == []


def test_start_drops_the_earlier_signals_only():
    bars = walk_bars(6)
    everything = replay_signals(bars, start=None, signal_params=SIGNAL)
    later = replay_signals(bars, start=date(2020, 12, 1), signal_params=SIGNAL)
    assert later == [day for day in everything if day["session"] >= date(2020, 12, 1)]
    assert 0 < len(later) < len(everything)


def test_no_lookahead_in_signals_and_levels():
    bars = walk_bars(6)
    full = replay_signals(bars, start=None, signal_params=SIGNAL)
    cut = full[len(full) // 2]["index"]  # a signal day with signals after it
    assert full[-1]["index"] > cut
    changed = replay_signals(_scaled_after(bars, cut), start=None, signal_params=SIGNAL)
    assert [day for day in changed if day["index"] <= cut] == [day for day in full if day["index"] <= cut]


def test_no_lookahead_in_the_outcome():
    bars = walk_bars(6)
    rows = _trades(bars)
    dates = [bar["price_date"] for bar in bars]

    def held(row):
        return dates.index(row["exit_session"]) - dates.index(row["session"])

    # every trade that was over before the bars are changed, and long enough that its 20-session return is before
    # the exit too
    long_ones = [row for row in rows if row["status"] == "exited" and held(row) >= 20]
    assert long_ones
    for row in long_ones:
        exit_index = dates.index(row["exit_session"])
        if exit_index == len(bars) - 1:
            continue
        changed = _trades(_scaled_after(bars, exit_index))
        assert next(other for other in changed if other["session"] == row["session"]) == row


def test_day_context_equals_the_retrospect_context():
    bars = walk_bars(6)
    expected = _signal_context(SIGNAL)
    context = day_context(bars, SIGNAL)
    exited = [row for row in _trades(bars) if row["status"] == "exited"]
    assert any(row["sessions_held"] >= 30 for row in exited)
    # every trade held 30 sessions or more, and those ended by a trend break (whose last day reads one)
    held = [row for row in exited if row["sessions_held"] >= 30 or row["exit_reason"] == "trend_broken"]
    breaks = lows = 0
    for row in held:
        signal_index = next(i for i, bar in enumerate(bars) if bar["price_date"] == row["session"])
        walked = bars[max(0, signal_index - 399):]
        fill, end = row["fill_session"], row["exit_session"]
        for i, bar in enumerate(walked):
            if not fill <= bar["price_date"] <= end:
                continue
            history = walked[:i + 1]
            since = walked[max(0, i - 8)]["price_date"]  # some day shortly before: a swing low confirmed after it
            for given in (None, since):
                got, want = context(history, given, fill), expected(history, given, fill)
                assert got == want
                breaks += got["trend_break"] is not None
                lows += got["swing_low"] is not None
    assert breaks and lows  # the comparison saw both a trend break and a swing low


def test_day_context_equals_the_retrospect_context_on_every_day():
    bars = walk_bars(14)
    expected, context = _signal_context(SIGNAL), day_context(bars, SIGNAL)
    breaks = differs = 0
    for t in range(399, len(bars)):
        history = bars[t - 399:t + 1]
        start, since = bars[t - 4]["price_date"], bars[t - 6]["price_date"]  # a "fill day" 4 sessions back
        got = context(history, since, start)
        assert got == expected(history, since, start)
        breaks += got["trend_break"] is not None
        differs += got["trend_break"] != _signal_context(SIGNAL)(history, since, None)["trend_break"]
    assert breaks and differs  # the fill day changed at least one reading: the comparison is not vacuous


def test_the_window_series_sees_the_swing_points_of_its_window():
    """On one long series, the confirmed swing points and the trend of day ``t`` are those of the 320 bars ending at
    ``t`` — also at the old end of the window, where a point of the long series has no ``k`` bars before it."""
    bars = walk_bars(14)
    series = backtest._WindowSeries(bars, SIGNAL, 320)
    for t in range(319, len(bars), 5):
        window = Series(bars[t - 319:t + 1], SIGNAL)
        series.at(t)
        shift = t - 319
        for kind in ("highs_at", "lows_at"):
            assert [(p["index"] - shift, p["price"]) for p in getattr(series, kind)(t)] == [
                (p["index"], p["price"]) for p in getattr(window, kind)(319)]
        assert series.trend(t) == window.trend(319)
    series.at(400)
    assert [p["index"] for p in series.lows_at(400)][0] >= 400 - 319 + 3  # nothing older than the window


def test_second_signal_while_a_trade_is_open_is_skipped():
    rows = _trades(walk_bars(6))
    skipped = [row for row in rows if row["status"] == "skipped"]
    assert [row["session"] for row in skipped] == [date(2020, 6, 24), date(2020, 7, 6), date(2021, 5, 11)]
    first = rows[0]
    assert first["status"] == "exited" and first["session"] == date(2020, 6, 16)
    assert first["exit_session"] == date(2020, 7, 15)
    for row in skipped:
        assert row["reason"] == "active_plan"
        assert row["fill_session"] is None and row["fill_price"] is None and row["sells"] == []
        assert row["r_gross"] is None and row["r_net"] is None
    # the signal after the trade ended is walked again
    assert rows[3]["session"] == date(2020, 10, 26) and rows[3]["status"] == "exited"
    # a skipped row still carries the plan's levels and the day's features
    assert skipped[0]["levels"]["entry_high"] and skipped[0]["ret5"] is not None


def test_a_signal_on_the_exit_day_is_still_skipped_and_the_day_after_is_not(monkeypatch):
    bars = make_bars([100 + i % 3 for i in range(60)])
    days = [
        {"index": 40 + n, "session": bars[40 + n]["price_date"], "kinds": ["range_breakout"], "stop": D("98"),
         "close": D("101"), "atr": D("2"), "levels": [], "trend": "up"}
        for n in range(5)
    ]
    monkeypatch.setattr(backtest, "replay_signals", lambda *args, **kwargs: days)
    ends = iter([("exited", bars[42]["price_date"]), ("exited", bars[50]["price_date"])])

    def walk(bars_, day, plan, context, params):
        status, end = next(ends)
        return {"status": status, "reason": None, "fill_session": day["session"], "fill_price": D("101"),
                "exit_session": end, "exit_price": D("99"), "exit_reason": "initial_stop", "sessions_held": 1,
                "r_multiple": D("-1"), "sells": [{"session": end, "price": D("99"), "shares": 3,
                                                  "reason": "initial_stop"}], "stage": 0}

    monkeypatch.setattr(backtest, "_walk", walk)
    rows = _trades(bars)
    # signals on days 40, 41, 42, 43, 44: the first trade ends on day 42, so 41 and 42 are skipped, 43 is walked
    assert [row["status"] for row in rows] == ["exited", "skipped", "skipped", "exited", "skipped"]


def test_an_unfilled_plan_blocks_until_its_expiry_and_an_unfinished_one_for_good(monkeypatch):
    bars = make_bars([100 + i % 3 for i in range(60)])
    days = [
        {"index": 40 + n, "session": bars[40 + n]["price_date"], "kinds": ["range_breakout"], "stop": D("98"),
         "close": D("101"), "atr": D("2"), "levels": [], "trend": "up"}
        for n in range(0, 12, 2)
    ]
    monkeypatch.setattr(backtest, "replay_signals", lambda *args, **kwargs: days)
    outcomes = iter(["not_filled", "unfinished"])

    def walk(bars_, day, plan, context, params):
        if next(outcomes) == "not_filled":
            return {"status": "not_filled", "reason": "never_in_zone", "fill_session": None, "fill_price": None,
                    "exit_session": None, "exit_price": None, "exit_reason": None, "sessions_held": None,
                    "r_multiple": None, "sells": [], "stage": 0}
        last = bars[-1]["price_date"]
        return {"status": "unfinished", "reason": None, "fill_session": day["session"], "fill_price": D("101"),
                "exit_session": last, "exit_price": D("101"), "exit_reason": None, "sessions_held": 5,
                "r_multiple": None, "stage": 0,
                "sells": [{"session": last, "price": D("101"), "shares": 3, "reason": None}]}

    monkeypatch.setattr(backtest, "_walk", walk)
    rows = _trades(bars)
    # day 40 never filled, valid through day 45: signals on 42 and 44 are skipped, 46 is walked (unfinished) and every
    # later one is skipped
    assert [row["status"] for row in rows] == ["not_filled", "skipped", "skipped", "unfinished", "skipped", "skipped"]
    assert rows[3]["exit_session"] is None and rows[3]["sells"] == []  # an unfinished trade has no exit and no sale yet


def _never_in_zone():
    return {"status": "not_filled", "reason": "never_in_zone", "fill_session": None, "fill_price": None,
            "exit_session": None, "exit_price": None, "exit_reason": None, "sessions_held": None,
            "r_multiple": None, "sells": [], "stage": 0}


def _fake_days(bars, indices):
    return [
        {"index": index, "session": bars[index]["price_date"], "kinds": ["range_breakout"], "stop": D("98"),
         "close": D("101"), "atr": D("2"), "levels": [], "trend": "up"}
        for index in indices
    ]


def test_a_plan_voided_before_it_filled_blocks_only_until_the_void_day(monkeypatch):
    bars = make_bars([100 + i % 3 for i in range(60)])
    monkeypatch.setattr(backtest, "replay_signals", lambda *args, **kwargs: _fake_days(bars, range(40, 45)))
    walked = []

    def walk(bars_, day, plan, context, params):
        walked.append(day["index"])
        # the close broke the stop the day after the signal, long before the plan's five sessions are up
        return {**_never_in_zone(), "reason": "close_below_stop", "void_session": bars[day["index"] + 1]["price_date"]}

    monkeypatch.setattr(backtest, "_walk", walk)
    rows = _trades(bars)
    # signals on 40..44: the plan of 40 is void on day 41 (that day's signal is still skipped), 42 gets its own plan
    assert [row["status"] for row in rows] == ["not_filled", "skipped", "not_filled", "skipped", "not_filled"]
    assert [row["reason"] for row in rows] == [
        "close_below_stop", "active_plan", "close_below_stop", "active_plan", "close_below_stop"]  # fmt: skip
    assert walked == [40, 42, 44]


def test_a_void_day_that_is_not_given_falls_back_to_the_expiry(monkeypatch):
    bars = make_bars([100 + i % 3 for i in range(60)])
    monkeypatch.setattr(backtest, "replay_signals", lambda *args, **kwargs: _fake_days(bars, (40, 42, 46)))
    monkeypatch.setattr(backtest, "_walk", lambda *args: {**_never_in_zone(), "reason": "close_below_stop"})
    rows = _trades(bars)
    assert [row["status"] for row in rows] == ["not_filled", "skipped", "not_filled"]  # valid through day 45


def test_a_signal_whose_window_runs_past_the_last_bar_is_unfinished_not_unfilled(monkeypatch):
    bars = make_bars([100 + i % 3 for i in range(60)])
    monkeypatch.setattr(backtest, "_walk", lambda *args: _never_in_zone())
    monkeypatch.setattr(backtest, "replay_signals", lambda *args, **kwargs: _fake_days(bars, (40, 56, 59)))
    rows = _trades(bars)
    # 40: its window (to day 45) is inside the data, a real "never in the zone"; 56: valid through day 61, the data
    # ends at 59, so nothing is known yet; 59: the unfinished plan still holds the stock
    assert [(row["status"], row["reason"]) for row in rows] == [
        ("not_filled", "never_in_zone"), ("unfinished", None), ("skipped", "active_plan")]  # fmt: skip
    assert rows[1]["fill_session"] is None and rows[1]["exit_session"] is None and rows[1]["r_net"] is None
    # the window of day 54 ends exactly on the last bar: complete
    monkeypatch.setattr(backtest, "replay_signals", lambda *args, **kwargs: _fake_days(bars, (54,)))
    assert [(row["status"], row["reason"]) for row in _trades(bars)] == [("not_filled", "never_in_zone")]


def _hand_row(**over):
    bars = make_bars([100 + i for i in range(40)])
    day = {"index": 10, "session": bars[10]["price_date"], "kinds": ["pullback_end"], "stop": D("95"),
           "close": D("110"), "atr": D("2.40"), "levels": [], "trend": "up"}
    plan = {"session": day["session"], "valid_until": bars[15]["price_date"], "entry_low": D("98.80"),
            "entry_high": D("101.20"), "stop": D("95.00"), "initial_stop": D("95.00"), "target1": D("105.00"),
            "target2": D("110.00"), "target3": D("115.00")}
    result = {"status": "exited", "reason": None, "fill_session": bars[11]["price_date"], "fill_price": D("100"),
              "exit_session": bars[14]["price_date"], "exit_price": D("110"), "exit_reason": "trailing_stop",
              "sessions_held": 3, "r_multiple": D("2.00"), "stage": 3,
              "sells": [{"session": bars[14]["price_date"], "price": D("110"), "shares": 3, "reason": "trailing_stop"}]}
    result.update(over)
    return bars, day, plan, result


def test_net_r_charges_both_sides():
    bars, day, plan, result = _hand_row()
    row = trade_row(ticker="AAAA", day=day, plan=plan, result=result, bars=bars, control=False, params=PARAMS)
    assert row["r_gross"] == D("2.00") and row["r_net"] == D("1.98")
    assert net_r({**result, "initial_stop": plan["initial_stop"]}, slippage=D("0.0005")) == D("1.98")
    # a stop-out at the open, partial sales: every leg pays its own slippage; no slippage is the plain R
    legs = [{"session": date(2020, 1, 2), "price": D("110"), "shares": 1, "reason": "target1"},
            {"session": date(2020, 1, 3), "price": D("90"), "shares": 2, "reason": "initial_stop"}]
    walked = {"fill_price": D("100"), "initial_stop": D("95"), "sells": legs}
    assert net_r(walked, slippage=D(0)) == D("-0.67")  # (10 - 20) / (3 × 5)
    assert net_r(walked, slippage=D("0.0005")) == D("-0.69")  # (9.895 - 2 × 10.095) / 15


def test_zero_risk_trade_has_no_r():
    bars, day, plan, result = _hand_row(fill_price=D("95"))
    row = trade_row(ticker="AAAA", day=day, plan=plan, result=result, bars=bars, control=False, params=PARAMS)
    assert row["r_gross"] is None and row["r_net"] is None
    assert net_r({**result, "initial_stop": D("95")}, slippage=D(0)) is None
    below = {**result, "fill_price": D("94"), "initial_stop": D("95")}  # filled under the stop: no positive risk
    assert net_r(below, slippage=D(0)) is None


def test_features():
    bars = make_bars([100 + i for i in range(36)])  # high = close + 0.5
    day = {"index": 20, "session": bars[20]["price_date"], "kinds": ["pullback_end"], "stop": D("95"),
           "close": D("120"), "atr": D("2.40"), "levels": [], "trend": "up"}
    _, _, plan, result = _hand_row()
    row = trade_row(ticker="AAAA", day=day, plan=plan, result=result, bars=bars, control=False, params=PARAMS)
    assert row["atr_pct"] == D("0.0200")  # 2.40 / 120
    assert row["off_high"] == D("-0.004")  # 120 / 120.5 - 1
    # 125 / 120 and 130 / 120; the bars end at 135, 20 sessions after day 20 is beyond them
    assert (row["ret5"], row["ret10"], row["ret20"]) == (D("0.042"), D("0.083"), None)
    assert row["trend"] == "up" and row["kinds"] == ["pullback_end"] and row["control"] is False
    assert row["close"] == D("120.00") and row["atr"] == D("2.40") and row["session"] == bars[20]["price_date"]
    assert str(row["close"]) == "120.00" and str(row["atr"]) == "2.40"  # quantized, not just equal
    # the high is the highest of the last 252 bars up to the day, not later ones
    spike = make_bars([100 + i for i in range(36)], highs=[100.5 + i + (50 if i == 30 else 0) for i in range(36)])
    assert trade_row(ticker="A", day=day, plan=plan, result=result, bars=spike, control=False,
                     params=PARAMS)["off_high"] == D("-0.004")
    ranged = make_bars([100 + i for i in range(300)])
    far = {**day, "index": 299, "close": D("399")}
    assert trade_row(ticker="A", day=far, plan=plan, result=result, bars=ranged, control=False,
                     params=PARAMS)["off_high"] == D("-0.001")  # 399 / 399.5 - 1
    peak = make_bars([100 + i for i in range(300)], highs=[1000 if i == 10 else 100.5 + i for i in range(300)])
    assert trade_row(ticker="A", day=far, plan=plan, result=result, bars=peak, control=False,
                     params=PARAMS)["off_high"] == D("-0.001")  # the spike at 10 is more than 252 bars back


def test_a_signal_plan_has_no_shares_and_the_daily_levels():
    bars = walk_bars(6)
    day = replay_signals(bars, start=None, signal_params=SIGNAL)[0]
    plan = hypothetical_plan(day, valid_sessions=5, level_text=LEVEL_TEXT)
    assert "shares" not in plan
    assert plan["session"] == day["session"] and plan["initial_stop"] == plan["stop"]
    assert plan["entry_low"] < plan["entry_high"] and plan["stop"] < plan["entry_low"]
    assert plan["target1"] < plan["target2"] < plan["target3"]
    assert plan["valid_until"] == bars[day["index"] + 5]["price_date"]


def test_every_filled_trade_fills_inside_its_zone_with_positive_risk():
    checked = 0
    for seed in SEEDS:
        bars = walk_bars(seed)
        for row in _trades(bars) + _controls(bars):
            if row["fill_price"] is None:
                continue
            levels = row["levels"]
            assert levels["entry_low"] <= row["fill_price"] <= levels["entry_high"], row["session"]
            assert row["fill_price"] - levels["stop"] > 0, row["session"]
            checked += 1
    assert checked > 10


def _gap_walk(*, high):
    """Signal bar 40 (zone 99–101, stop 85), then a gap down to ~90 for the whole window; ``high`` is the high of the
    first bar after the signal."""
    closes = [100] * 41 + [90] * 19
    highs = [101] * 41 + [high] + [91] * 18
    lows = [99] * 41 + [89] * 19
    bars = make_bars(closes, highs=highs, lows=lows, opens=[100] * 41 + [90] * 19)
    plan = {"session": bars[40]["price_date"], "valid_until": bars[45]["price_date"], "entry_low": D("99"),
            "entry_high": D("101"), "stop": D("85"), "initial_stop": D("85"), "target1": D("110"),
            "target2": D("120"), "target3": D("130")}
    context = day_context(bars, SIGNAL)
    return bars, backtest._walk(bars, {"index": 40}, plan, context, PARAMS)


def test_a_gap_down_below_the_zone_is_not_filled_at_the_open():
    _, result = _gap_walk(high=91)
    assert (result["status"], result["reason"]) == ("not_filled", "never_in_zone")
    assert result["fill_price"] is None


def test_a_gap_down_whose_high_reaches_the_zone_fills_at_entry_low():
    bars, result = _gap_walk(high=99.5)
    assert result["fill_session"] == bars[41]["price_date"] and result["fill_price"] == D("99")


# ---------------------------------------------------------------- the control group

def _signal_days(bars):
    return {day["session"] for day in replay_signals(bars, start=None, signal_params=SIGNAL)}


def _controls(bars, *, params=PARAMS, signal_days=None):
    return control_trades(
        bars, ticker="AAAA", signal_days=_signal_days(bars) if signal_days is None else signal_days,
        signal_params=SIGNAL, params=params, level_text=LEVEL_TEXT)


def test_control_days_are_fixed_by_the_seed():
    bars = walk_bars(6)
    first, second = _controls(bars), _controls(bars)
    assert first == second and first
    sessions = [row["session"] for row in first]
    assert sessions == sorted(sessions)
    for year in {session.year for session in sessions}:
        assert sum(session.year == year for session in sessions) <= 4
    assert not set(sessions) & _signal_days(bars)
    assert all(row["control"] is True and row["kinds"] == [] for row in first)
    other = _controls(bars, params=BacktestParams(control_seed=7))
    assert [row["session"] for row in other] != sessions
    # a different ticker draws different days, the same ticker the same
    renamed = control_trades(bars, ticker="BBBB", signal_days=_signal_days(bars), signal_params=SIGNAL,
                             params=PARAMS, level_text=LEVEL_TEXT)
    assert [row["session"] for row in renamed] != sessions


def test_control_days_are_drawn_from_the_eligible_days_of_each_year():
    bars = walk_bars(6)
    rows = _controls(bars)
    years = {row["session"].year for row in rows}
    assert years == {2020, 2021}  # the first full window ends in 2020; the data ends in 2021
    assert sum(row["session"].year == 2020 for row in rows) == 4
    last = bars[-1]["price_date"]
    assert last not in {row["session"] for row in rows}  # a drawn day has a later bar
    # with every candidate a signal day nothing is drawn; with few candidates all of them are
    assert _controls(bars, signal_days={bar["price_date"] for bar in bars}) == []
    late = {bar["price_date"] for bar in bars[:-3]}
    kept = _controls(bars, signal_days=late)
    assert [row["session"] for row in kept] == [bars[-3]["price_date"], bars[-2]["price_date"]]


def test_control_stop_is_two_atr_below_the_close():
    for row in _controls(walk_bars(6)):
        close, atr = row["close"], row["atr"]
        assert abs(row["levels"]["stop"] - (close - 2 * atr)) <= D("0.02")  # close and ATR are shown to the cent
        assert abs(row["levels"]["entry_low"] - (close - atr / 2)) <= D("0.02")
    wide = _controls(walk_bars(6), params=BacktestParams(control_stop_atr=3))
    assert wide and all(
        abs(row["levels"]["stop"] - (row["close"] - 3 * row["atr"])) <= D("0.03") for row in wide)


# ---------------------------------------------------------------- the market and the industries on each day

def _pool(count=30, *, seed0=100, n=720):
    pool = {}
    for i in range(count):
        bars = walk_bars(seed0 + i, n)
        factor = 0.5 + (i % 7) / 10  # a different price level each, so adj_close is not the close
        pool[f"T{i:02d}"] = [{**bar, "adj_close": float(bar["close"]) * factor} for bar in bars]
    return pool


def test_regime_by_day_equals_label_of_breadth():
    pool = _pool()
    dates = [bar["price_date"] for bar in next(iter(pool.values()))]
    days = random.Random(1).sample(dates[150:], 20) + [dates[0], dates[100], dates[199], dates[200], dates[-1]]
    got = regime_by_day(pool, days)
    assert got == {day: label(breadth(pool, day)) for day in days}
    assert len(set(got.values())) >= 2  # the sample is not one label throughout
    # a pool member missing a bar on a day is left out of that day, as breadth leaves it out
    pool["T00"] = [bar for bar in pool["T00"] if bar["price_date"] != days[0]]
    assert regime_by_day(pool, days) == {day: label(breadth(pool, day)) for day in days}


def test_industry_tiers_equal_industry_strength():
    pool = _pool()
    spy = [{**bar, "adj_close": float(bar["close"])} for bar in walk_bars(999)]
    names = ["电子", "软件", "医药", "能源", None, "金融"]
    groups = {ticker: names[i % len(names)] for i, ticker in enumerate(pool)}
    groups["ZZZZ"] = "电子"  # a member without bars counts as a member and never as eligible
    dates = [bar["price_date"] for bar in spy]
    days = random.Random(2).sample(dates[20:], 20) + [dates[0], dates[19], dates[20], dates[49], dates[50], dates[-1]]
    got = industry_tiers_by_day(pool, spy, groups, days, min_group=3)
    seen = set()
    for day in days:
        strength = industry_strength(pool, spy, groups, session=day, cfg=V3Config(min_group=3))
        assert got[day] == {group: row["tier"] for group, row in strength.items()}
        seen.update(got[day].values())
    assert {"favorable", "unfavorable", "neutral"} <= seen
    assert "insufficient" in seen
    assert None not in got[days[0]]
    # a bigger floor leaves more groups without a tier
    strict = industry_tiers_by_day(pool, spy, groups, days[:5], min_group=7)
    for day in days[:5]:
        strength = industry_strength(pool, spy, groups, session=day, cfg=V3Config(min_group=7))
        assert strict[day] == {group: row["tier"] for group, row in strength.items()}
