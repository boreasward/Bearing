"""Group statistics of the backtest trades and the level-by-level fallback (v3.6 spec §5.6)."""

import json
from datetime import date, timedelta
from decimal import Decimal

from bars_support import walk_bars

from investment_assistant.analysis.backtest import BacktestParams, ticker_trades
from investment_assistant.analysis.signals import SignalParams

from investment_assistant.analysis.backtest_stats import group_stats, pick, summarize

# net R of the 40 fills of the hand-worked group, in fill order: 13 wins, 2 break-evens, 25 losses
R = ["-1.00", "-1.00", "2.00", "-1.00", "-1.00", "-1.00", "3.00", "-0.50", "1.50", "-1.00",
     "-1.00", "0.00", "2.50", "-1.00", "-1.00", "-1.00", "-1.00", "4.00", "0.50", "-1.00",
     "1.00", "-1.00", "-1.00", "2.00", "-0.80", "0.00", "-1.00", "3.50", "-1.00", "-1.00",
     "1.20", "-1.00", "-1.00", "-1.00", "5.00", "-1.00", "0.70", "-1.00", "2.30", "-1.00"]


def _trade(*, kinds=("pullback_end",), regime="risk_on", industry="电子", r="1.00", i=0, status="exited",
           ticker=None, held=5, exit_reason="trailing_stop", stage=0, fill=None, **over):
    """One trade row: only the keys the statistics read are filled in."""
    fill = fill or date(2020, 1, 1) + timedelta(days=10 * i)
    row = {
        "ticker": ticker or f"T{i % 7}", "session": fill.isoformat(), "control": False,
        "kinds": list(kinds), "regime": regime, "industry": industry, "status": status,
        "fill_session": fill.isoformat() if status in ("exited", "unfinished") else None,
        "r_net": r if status == "exited" else None, "sessions_held": held if status != "not_filled" else None,
        "exit_reason": exit_reason if status == "exited" else None, "stage": stage,
        "ret5": None, "ret10": None, "ret20": None,
    }
    row.update(over)
    return row


def _group():
    """40 fills (R above; holding days 1 to 40; the 23 full losses stop out, then 10 trailing stops, 5 trend breaks and
    2 caps; stage by R) and 10 plans that never filled."""
    others = iter(["trailing_stop"] * 10 + ["trend_broken"] * 5 + ["cap"] * 2)
    rows = []
    for i, r in enumerate(R):
        value = float(r)
        rows.append(_trade(
            i=i, r=r, held=i + 1, exit_reason="initial_stop" if r == "-1.00" else next(others),
            stage=3 if value >= 4 else 2 if value >= 2 else 1 if value >= 0.5 else 0,
            ret5=f"{(i % 5 - 2) / 100:.3f}", ret10="0.010", ret20="0.030" if i % 2 == 0 else "0.010"))
    for j in range(40, 50):
        rows.append(_trade(i=j, status="not_filled", ret5=f"{(j % 5 - 2) / 100:.3f}", ret10=None,
                           ret20=("0.030" if j % 2 == 0 else "0.010") if j < 45 else None))
    return rows


def test_group_stats_numbers():
    stats = group_stats(_group(), min_sample=30)
    assert stats == {
        "signals": 50, "filled": 40, "fill_rate": "0.800",  # the plans that never filled are in the denominator
        "tickers": 7, "months": 13,  # fills every 10 days from 2020-01-01 to 2021-01-25
        "win_rate": "0.325",  # 13 of 40
        "avg_r": "0.12",  # 4.9 / 40 = 0.1225
        "median_r": "-1.00", "q1_r": "-1.00", "q3_r": "1.05",  # inclusive quartiles of the sorted R
        "payoff": "2.50",  # average win 29.2 / 13 = 2.246 over |average loss| 24.3 / 27 = 0.9
        "max_losing_streak": 4,  # fills 13 to 16
        "hold_median": 21, "hold_q1": 11, "hold_q3": 30,  # 20.5, 10.75 and 30.25 of 1 to 40, half up
        "exits": {"initial_stop": "0.58", "trailing_stop": "0.25", "trend_broken": "0.13", "cap": "0.05"},
        "targets": {"t1": "0.33", "t2": "0.20", "t3": "0.05"},  # 13, 8 and 2 of 40
        # the mean returns are over the signals that have one: 50, 40 and 45 of them
        "ret": {"5": "0.000", "10": "0.010", "20": "0.020"},
    }


def test_below_min_sample_is_none():
    rows = [_trade(i=i) for i in range(29)]
    assert group_stats(rows, min_sample=30) is None
    assert group_stats(rows + [_trade(i=29)], min_sample=30) is not None
    # the plans that never filled do not help the threshold; the threshold is on the fills
    assert group_stats(rows + [_trade(i=i, status="not_filled") for i in range(30, 40)], min_sample=30) is None
    assert group_stats([], min_sample=0) is None


def test_the_gate_counts_the_fills_that_have_an_r():
    rows = [_trade(i=i) for i in range(30)]
    assert group_stats(rows, min_sample=30) is not None
    with_gaps = [_trade(i=i, r=None if i < 2 else "1.00") for i in range(30)]  # 30 exited, 2 without a net R
    assert group_stats(with_gaps, min_sample=30) is None
    assert group_stats(with_gaps, min_sample=28)["filled"] == 30  # filled stays the number of exited trades
    assert group_stats(with_gaps, min_sample=28)["win_rate"] == "1.000"
    summary = summarize(with_gaps, [], min_sample=30)
    assert summary["cells"] == {} and summary["tables"]["by_year"][0]["avg_r"] is None


def _as_the_repository_returns_it(row):
    """Dates as ``date``, prices, R and ratios as ``Decimal``, nested ones too."""
    out = dict(row)
    for key in ("session", "fill_session", "exit_session"):
        out[key] = date.fromisoformat(row[key]) if row.get(key) else None
    for key in ("r_net", "ret5", "ret10", "ret20"):
        out[key] = Decimal(row[key]) if row.get(key) is not None else None
    return out


def test_rows_shaped_like_the_repository_give_the_same_numbers():
    rows, controls = _group(), _control_rows(35, regime="risk_on", industry="电子")
    shaped = [_as_the_repository_returns_it(row) for row in rows]
    shaped_controls = [_as_the_repository_returns_it(row) for row in controls]
    assert shaped[0]["session"] == date(2020, 1, 1) and shaped[0]["r_net"] == Decimal("-1.00")
    assert group_stats(shaped, min_sample=30) == group_stats(rows, min_sample=30)
    summary = summarize(shaped, shaped_controls, min_sample=30)
    assert summary == summarize(rows, controls, min_sample=30)
    assert json.loads(json.dumps(summary)) == summary


def test_the_rows_of_a_replay_go_straight_into_the_summary():
    rows = ticker_trades(walk_bars(6), ticker="AAAA", signal_params=SignalParams(), params=BacktestParams())
    assert isinstance(rows[0]["session"], date) and isinstance(rows[0]["close"], Decimal)
    for row in rows:
        row["regime"], row["industry"] = "risk_on", "电子"
    summary = summarize(rows, [], min_sample=1)
    assert summary["cells"]["pullback_end||"]["filled"] >= 1
    assert json.loads(json.dumps(summary)) == summary


def test_payoff_is_none_without_losses():
    assert group_stats([_trade(i=i, r="1.50") for i in range(30)], min_sample=30)["payoff"] is None
    assert group_stats([_trade(i=i, r="-1.00") for i in range(30)], min_sample=30)["payoff"] is None
    # break-evens count as losses of nothing: a zero average loss gives no payoff either
    breakeven = [_trade(i=i, r="2.00" if i % 2 else "0.00") for i in range(30)]
    assert group_stats(breakeven, min_sample=30)["payoff"] is None
    stats = group_stats([_trade(i=i, r="1.00" if i % 2 else "-0.50") for i in range(30)], min_sample=30)
    assert stats["payoff"] == "2.00"


def test_unfinished_and_skipped_do_not_enter_the_numbers():
    rows = _group()
    extra = [
        _trade(i=60, status="unfinished", r="9.00", held=200, ret5="0.500", ret10="0.500", ret20="0.500", stage=3),
        _trade(i=61, status="skipped", fill_session=None, r="9.00", ret5="0.500", ret10="0.500", ret20="0.500"),
    ]
    assert group_stats(rows + extra, min_sample=30) == group_stats(rows, min_sample=30)


def test_a_trade_with_two_kinds_counts_under_each():
    trades = [_trade(i=i, kinds=("pullback_end", "range_breakout")) for i in range(3)]
    trades += [_trade(i=i + 3, kinds=("range_breakout",)) for i in range(2)]
    summary = summarize(trades, [], min_sample=2)
    assert summary["cells"]["pullback_end||"]["filled"] == 3
    assert summary["cells"]["range_breakout||"]["filled"] == 5
    assert summary["cells"]["range_breakout|risk_on|电子"]["filled"] == 5
    assert [(row["kind"], row["signals"]) for row in summary["tables"]["by_kind"]] == [
        ("pullback_end", 3), ("range_breakout", 5)]


def _fills(count, *, kind="pullback_end", regime="risk_on", industry="电子", r="1.00", offset=0):
    return [_trade(kinds=(kind,), regime=regime, industry=industry, r=r, i=offset + i) for i in range(count)]


def _cells():
    """(kind, risk_on, 电子) 25 fills, (kind, neutral, 电子) 6 (31 for kind × 电子), (kind, 医药) 29: kind has 60."""
    return (_fills(25, regime="risk_on", industry="电子") + _fills(6, regime="neutral", industry="电子", offset=25)
            + _fills(29, regime="risk_on", industry="医药", offset=31))


def test_pick_falls_back_level_by_level():
    summary = summarize(_cells(), [], min_sample=30)
    first = pick(summary, kind="pullback_end", regime="risk_on", industry="电子")
    assert (first["level"], first["regime"], first["industry"]) == ("kind_industry", None, "电子")
    assert first["stats"]["filled"] == 31 and first["control"] is None
    second = pick(summary, kind="pullback_end", regime="risk_on", industry="医药")
    assert (second["level"], second["regime"], second["industry"]) == ("kind", None, None)
    assert second["stats"]["filled"] == 60
    assert pick(summarize(_cells(), [], min_sample=61), kind="pullback_end", regime="risk_on", industry="电子") is None
    assert pick(summary, kind="range_breakout", regime="risk_on", industry="电子") is None
    # enough fills at the finest level: it is taken
    fine = summarize(_fills(30), [], min_sample=30)
    assert pick(fine, kind="pullback_end", regime="risk_on", industry="电子")["level"] == "kind_regime_industry"
    assert pick(fine, kind="pullback_end", regime="risk_on", industry="电子")["regime"] == "risk_on"


def test_pick_starts_from_the_usable_level():
    summary = summarize(_fills(30), [], min_sample=30)  # every level has the numbers
    assert set(summary["cells"]) == {"pullback_end|risk_on|电子", "pullback_end||电子", "pullback_end||"}
    for regime in (None, "insufficient"):
        got = pick(summary, kind="pullback_end", regime=regime, industry="电子")
        assert (got["level"], got["regime"], got["industry"]) == ("kind_industry", None, "电子")
    got = pick(summary, kind="pullback_end", regime="risk_on", industry=None)
    assert (got["level"], got["regime"], got["industry"]) == ("kind", None, None)
    # trades with no usable regime or no industry count under the levels they can key, and no finer
    rows = _fills(30, regime="insufficient") + _fills(30, regime=None, industry=None, offset=30)
    cells = summarize(rows, [], min_sample=30)["cells"]
    assert set(cells) == {"pullback_end||电子", "pullback_end||"} and cells["pullback_end||"]["filled"] == 60


def _control_rows(count, *, regime, industry, r="0.50", ret20="0.010", offset=0):
    return [_trade(kinds=(), control=True, regime=regime, industry=industry, r=r, ret20=ret20, i=offset + i)
            for i in range(count)]


def test_control_falls_back_on_its_own():
    signals = _fills(30)
    controls = (_control_rows(20, regime="risk_on", industry="电子") + _control_rows(15, regime="neutral", industry="电子")
                + _control_rows(40, regime="risk_on", industry="医药"))
    summary = summarize(signals, controls, min_sample=30)
    # (risk_on, 电子) has 20 and is missing; 电子 has 35, 医药 40 (all of it risk_on) and everything 75
    assert set(summary["controls"]) == {"|电子", "|医药", "risk_on|医药", "|"}
    got = pick(summary, kind="pullback_end", regime="risk_on", industry="电子")
    assert got["level"] == "kind_regime_industry"
    assert (got["control"]["regime"], got["control"]["industry"], got["control"]["filled"]) == (None, "电子", 35)
    assert got["control"]["avg_r"] == "0.50" and got["control"]["ret20"] == "0.010"
    assert got["control"]["edge_r"] == "0.50" and got["control"]["edge_ret20"] is None  # the signals have no returns
    # the industry is too small as well: all the control trades, named as such
    sparse = summarize(signals, _control_rows(10, regime="risk_on", industry="电子")
                       + _control_rows(40, regime="neutral", industry="医药"), min_sample=30)
    got = pick(sparse, kind="pullback_end", regime="risk_on", industry="电子")
    assert (got["control"]["regime"], got["control"]["industry"], got["control"]["filled"]) == (None, None, 50)
    assert pick(summarize(signals, controls[:10], min_sample=30), kind="pullback_end", regime="risk_on",
                industry="电子")["control"] is None
    # the control of a level with no regime starts at the industry
    kind_level = pick(summary, kind="pullback_end", regime=None, industry=None)
    assert (kind_level["control"]["regime"], kind_level["control"]["industry"]) == (None, None)


def test_edge_over_the_control():
    signals = [_trade(i=i, r="1.00", ret20="0.050") for i in range(30)]
    controls = _control_rows(30, regime="risk_on", industry="电子", r="0.25", ret20="0.020")
    got = pick(summarize(signals, controls, min_sample=30), kind="pullback_end", regime="risk_on", industry="电子")
    assert got["control"] == {"regime": "risk_on", "industry": "电子", "filled": 30, "avg_r": "0.25", "ret20": "0.020",
                              "edge_r": "0.75", "edge_ret20": "0.030"}


def test_the_tables():
    rows = (_fills(30, regime="risk_on", industry="电子") + _fills(30, regime="neutral", industry="医药", offset=30)
            + [_trade(kinds=("range_breakout",), i=i) for i in range(5)])
    summary = summarize(rows, [], min_sample=30)
    by_kind = {row["kind"]: row for row in summary["tables"]["by_kind"]}
    assert by_kind["pullback_end"]["stats"]["filled"] == 60
    assert by_kind["range_breakout"]["stats"] is None and by_kind["range_breakout"]["signals"] == 5
    regimes = {(row["kind"], row["regime"]): row["stats"] for row in summary["tables"]["by_kind_regime"]}
    assert regimes[("pullback_end", "risk_on")]["filled"] == 30 and regimes[("pullback_end", "neutral")]["filled"] == 30
    assert regimes[("pullback_end", "risk_off")] is None and regimes[("range_breakout", "risk_on")] is None
    industries = {(row["kind"], row["industry"]): row["stats"] for row in summary["tables"]["by_kind_industry"]}
    assert industries[("pullback_end", "电子")]["filled"] == 30 and industries[("range_breakout", "电子")] is None
    assert ("range_breakout", "医药") not in industries  # no trade, no row
    years = {(row["year"], row["kind"]): row for row in summary["tables"]["by_year"]}
    # the 60 pullback fills run from 2020-01-01 to 2021-08 in 10-day steps (the signal day is the fill day here)
    assert years[(2020, "pullback_end")]["signals"] + years[(2021, "pullback_end")]["signals"] == 60
    assert years[(2020, "pullback_end")]["avg_r"] == "1.00"  # 37 fills in 2020
    assert years[(2021, "pullback_end")]["avg_r"] is None  # 23 fills: below the threshold
    assert years[(2020, "range_breakout")]["avg_r"] is None and years[(2020, "range_breakout")]["filled"] == 5


def test_summary_roundtrips_through_json():
    rows = _cells() + _fills(30, kind="range_breakout") + [_trade(i=99, status="not_filled", ret5="0.010")]
    controls = _control_rows(35, regime="risk_on", industry="电子") + _control_rows(40, regime="neutral", industry=None)
    summary = summarize(rows, controls, min_sample=30)
    assert json.loads(json.dumps(summary)) == summary
    again = json.loads(json.dumps(summary))
    for kind in ("pullback_end", "range_breakout", "weakening"):
        for regime in ("risk_on", "neutral", None):
            for industry in ("电子", "医药", None):
                assert pick(again, kind=kind, regime=regime, industry=industry) == pick(
                    summary, kind=kind, regime=regime, industry=industry)
