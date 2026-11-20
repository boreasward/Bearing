"""v3.6 backtest storage (migration 041) over the disposable DB."""

from datetime import date, datetime, timezone
from decimal import Decimal

import pytest

from investment_assistant.facts import backtest_repo

FETCHED = datetime(2026, 11, 20, 3, 0, tzinfo=timezone.utc)


def _bar(day, close="10.5"):
    close = Decimal(close)
    return {
        "price_date": day, "open": close - 1, "high": close + 1, "low": close - 2, "close": close, "adj_close": close - Decimal("0.25"), "volume": 1000,
    }  # fmt: skip


def _bars(days, close="10.5"):
    return [_bar(date(2026, 11, d), close) for d in days]


# the sample trade row of the plan's 接口契约, with prices as Decimal and sessions as dates
def _trade(**extra):
    row = {
        "ticker": "AAAA", "session": date(2019, 3, 12), "control": False, "kinds": ["pullback_end"],
        "close": Decimal("115.00"), "atr": Decimal("2.40"),
        "levels": {
            "entry_low": Decimal("113.80"), "entry_high": Decimal("116.20"), "stop": Decimal("109.60"),
            "target1": Decimal("121.00"), "target2": Decimal("124.50"), "target3": Decimal("129.00"),
        },
        "status": "exited", "reason": None,
        "fill_session": date(2019, 3, 13), "fill_price": Decimal("115.40"),
        "sells": [{"session": date(2019, 3, 20), "price": Decimal("121.30"), "shares": 1, "reason": "target1"}],
        "exit_session": date(2019, 4, 22), "exit_reason": "trailing_stop", "sessions_held": 28, "stage": 2,
        "r_gross": Decimal("1.42"), "r_net": Decimal("1.38"),
        "ret5": Decimal("0.021"), "ret10": Decimal("0.034"), "ret20": Decimal("0.051"),
        "regime": "risk_on", "industry": "电子", "industry_tier": "favorable",
        "atr_pct": Decimal("0.0209"), "off_high": Decimal("-0.043"), "trend": "up",
    }  # fmt: skip
    row.update(extra)
    return row


def _run(conn, status="done", through=date(2026, 11, 19), **extra):
    run_id = backtest_repo.start_run(conn, params={"slippage": "0.0005"})
    backtest_repo.finish_run(
        conn, run_id, status=status, through=through, summary={"cells": {}}, report={"failed": []}, **extra
    )
    return run_id


def test_replace_bars_swaps_the_whole_ticker(v3_db):
    conn = v3_db
    assert backtest_repo.replace_bars(conn, "AAA", _bars([2, 3, 4, 5, 6]), fetched_at=FETCHED) == 5
    backtest_repo.replace_bars(conn, "BBB", _bars([2, 3]), fetched_at=FETCHED)
    assert backtest_repo.replace_bars(conn, "AAA", _bars([9, 10, 11], "20"), fetched_at=FETCHED) == 3
    rows = backtest_repo.read_bars(conn, "AAA")
    assert [row["price_date"] for row in rows] == [date(2026, 11, 9), date(2026, 11, 10), date(2026, 11, 11)]
    assert len(backtest_repo.read_bars(conn, "BBB")) == 2


def test_replace_bars_refuses_empty_rows(v3_db):
    conn = v3_db
    backtest_repo.replace_bars(conn, "AAA", _bars([2, 3, 4, 5, 6]), fetched_at=FETCHED)
    with pytest.raises(ValueError):
        backtest_repo.replace_bars(conn, "AAA", [], fetched_at=FETCHED)
    assert len(backtest_repo.read_bars(conn, "AAA")) == 5


def test_replace_bars_failing_midway_keeps_the_old_rows(v3_db):
    conn = v3_db
    backtest_repo.replace_bars(conn, "AAA", _bars([2, 3, 4, 5, 6]), fetched_at=FETCHED)
    conn.commit()
    broken = [*_bars([9, 10]), {**_bar(date(2026, 11, 11)), "close": None}]  # the NULL fails the NOT NULL check
    with pytest.raises(Exception):
        backtest_repo.replace_bars(conn, "AAA", broken, fetched_at=FETCHED)
    conn.rollback()
    assert [row["price_date"].day for row in backtest_repo.read_bars(conn, "AAA")] == [2, 3, 4, 5, 6]


def test_replace_bars_failing_midway_keeps_the_old_rows_inside_the_callers_transaction(v3_db):
    conn = v3_db
    backtest_repo.replace_bars(conn, "AAA", _bars([2, 3]), fetched_at=FETCHED)
    broken = [_bar(date(2026, 11, 9)), {**_bar(date(2026, 11, 10)), "close": None}]
    with pytest.raises(Exception):
        backtest_repo.replace_bars(conn, "AAA", broken, fetched_at=FETCHED)
    # no rollback: the failed swap undid itself, the caller's transaction is still usable
    assert [row["price_date"].day for row in backtest_repo.read_bars(conn, "AAA")] == [2, 3]


@pytest.mark.parametrize("missing", ["close", "adj_close"])
def test_replace_bars_with_a_missing_key_keeps_the_old_rows(v3_db, missing):
    conn = v3_db
    backtest_repo.replace_bars(conn, "AAA", _bars([2, 3]), fetched_at=FETCHED)
    broken = [_bar(date(2026, 11, 9)), {k: v for k, v in _bar(date(2026, 11, 10)).items() if k != missing}]
    with pytest.raises(KeyError):
        backtest_repo.replace_bars(conn, "AAA", broken, fetched_at=FETCHED)
    assert [row["price_date"].day for row in backtest_repo.read_bars(conn, "AAA")] == [2, 3]


def test_replace_bars_does_not_touch_price_bars(v3_db):
    conn = v3_db
    backtest_repo.replace_bars(conn, "AAA", _bars([2, 3]), fetched_at=FETCHED)
    assert conn.execute("SELECT count(*) FROM price_bars").fetchone() == (0,)


def test_read_bars_ascending_decimal(v3_db):
    conn = v3_db
    backtest_repo.replace_bars(conn, "AAA", _bars([6, 2, 4]), fetched_at=FETCHED)
    rows = backtest_repo.read_bars(conn, "AAA")
    assert [row["price_date"] for row in rows] == [date(2026, 11, 2), date(2026, 11, 4), date(2026, 11, 6)]
    assert set(rows[0]) == {"price_date", "open", "high", "low", "close", "adj_close", "volume"}
    assert rows[0]["close"] == Decimal("10.5") and isinstance(rows[0]["close"], Decimal)
    assert isinstance(rows[0]["open"], Decimal) and rows[0]["volume"] == 1000
    assert rows[0]["adj_close"] == Decimal("10.25") and isinstance(rows[0]["adj_close"], Decimal)
    assert backtest_repo.read_bars(conn, "ZZZ") == []


def test_bar_tickers_gives_the_fetch_time(v3_db):
    conn = v3_db
    backtest_repo.replace_bars(conn, "AAA", _bars([2]), fetched_at=FETCHED)
    backtest_repo.replace_bars(conn, "BBB", _bars([2]), fetched_at=FETCHED.replace(hour=5))
    assert backtest_repo.bar_tickers(conn) == {"AAA": FETCHED, "BBB": FETCHED.replace(hour=5)}


def test_unfinished_run_is_not_the_latest_done_run(v3_db):
    conn = v3_db
    assert backtest_repo.latest_done_run(conn) is None
    backtest_repo.start_run(conn, params={})
    _run(conn, status="failed", through=None)
    assert backtest_repo.latest_done_run(conn) is None


def test_latest_done_run_is_the_newest_done(v3_db):
    conn = v3_db
    _run(conn, through=date(2026, 10, 1))
    newest = _run(conn, through=date(2026, 11, 19))
    backtest_repo.start_run(conn, params={"later": "running"})
    _run(conn, status="failed", through=None)
    run = backtest_repo.latest_done_run(conn)
    assert run["id"] == newest and run["through"] == date(2026, 11, 19)
    assert run["params"] == {"slippage": "0.0005"} and run["summary"] == {"cells": {}}
    assert run["report"] == {"failed": []} and run["finished_at"] is not None
    assert set(run) == {"id", "through", "params", "summary", "report", "finished_at"}


def test_finish_run_rejects_a_status_that_is_not_an_end_state(v3_db):
    conn = v3_db
    run_id = backtest_repo.start_run(conn, params={})
    with pytest.raises(ValueError):
        backtest_repo.finish_run(conn, run_id, status="running", through=None, summary=None, report={})
    with pytest.raises(ValueError):
        backtest_repo.finish_run(conn, run_id, status="paused", through=None, summary=None, report={})


def test_trade_roundtrip(v3_db):
    conn = v3_db
    run_id = _run(conn)
    sample = _trade()
    assert backtest_repo.add_trades(conn, run_id, [sample]) == 1
    rows, total = backtest_repo.ticker_trades(conn, run_id, "AAAA")
    assert total == 1
    stored = rows[0]
    assert {key: stored[key] for key in sample} == sample
    assert isinstance(stored["levels"]["stop"], Decimal) and isinstance(stored["sells"][0]["session"], date)
    assert isinstance(stored["close"], Decimal) and isinstance(stored["session"], date)


def test_trade_roundtrip_of_a_plan_that_never_filled(v3_db):
    conn = v3_db
    run_id = _run(conn)
    sample = _trade(
        status="not_filled", reason="never_in_zone", fill_session=None, fill_price=None, sells=[],
        exit_session=None, exit_reason=None, sessions_held=None, stage=None, r_gross=None, r_net=None,
        ret20=None, industry=None, industry_tier=None,
    )  # fmt: skip
    backtest_repo.add_trades(conn, run_id, [sample])
    rows, _ = backtest_repo.ticker_trades(conn, run_id, "AAAA")
    assert {key: rows[0][key] for key in sample} == sample


def test_a_sell_leg_with_null_price_or_session_reads_back(v3_db):
    conn = v3_db
    run_id = _run(conn)
    sells = [
        {"session": None, "price": Decimal("1.5"), "shares": 1, "reason": "cap"},
        {"session": date(2019, 3, 20), "price": None, "shares": 1, "reason": "cap"},
    ]
    backtest_repo.add_trades(conn, run_id, [_trade(sells=sells)])
    rows, _ = backtest_repo.ticker_trades(conn, run_id, "AAAA")
    assert rows[0]["sells"] == sells


def test_ticker_trades_excludes_controls_and_counts_all(v3_db):
    conn = v3_db
    run_id = _run(conn)
    other_run = _run(conn)
    signals = [_trade(session=date(2019, 1, day)) for day in range(1, 13)]
    controls = [_trade(session=date(2019, 2, day), control=True, kinds=[]) for day in (1, 2)]
    backtest_repo.add_trades(conn, run_id, signals + controls + [_trade(ticker="BBBB")])
    backtest_repo.add_trades(conn, other_run, [_trade(session=date(2020, 1, 1))])
    rows, total = backtest_repo.ticker_trades(conn, run_id, "AAAA")
    assert total == 12 and len(rows) == 10
    assert [row["session"] for row in rows] == [date(2019, 1, day) for day in range(12, 2, -1)]
    assert not any(row["control"] for row in rows)
    few, total = backtest_repo.ticker_trades(conn, run_id, "AAAA", limit=3)
    assert total == 12 and len(few) == 3
    assert backtest_repo.ticker_trades(conn, run_id, "NONE") == ([], 0)


def test_tables_ready_is_true_after_041(v3_db):
    assert backtest_repo.tables_ready(v3_db) is True


def test_tables_ready_is_false_before_041(v3_tx_before_041):
    assert backtest_repo.tables_ready(v3_tx_before_041) is False
