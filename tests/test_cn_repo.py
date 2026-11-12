"""v3.4 Task 2: announcements, suspensions, bar extras and confirmed stop quantity against migration 038 (v3_db)."""
from __future__ import annotations

from datetime import UTC, date, datetime, timedelta
from decimal import Decimal

import pytest
from psycopg.errors import CheckViolation

from investment_assistant.data import repo
from investment_assistant.facts import plan_repo
from tests.test_migration_038 import _plan_row

NOW = datetime(2026, 11, 4, 12, 0, tzinfo=UTC)
T0, T1, T2 = NOW, NOW + timedelta(days=1), NOW + timedelta(days=2)
FAR_FUTURE = datetime(2100, 1, 1, tzinfo=UTC)
LONG_AGO = datetime(2000, 1, 1, tzinfo=UTC)


def _bar(day, close="30.00"):
    price = Decimal(close)
    return {"price_date": day, "open": price, "high": price, "low": price, "close": price, "adj_close": price,
            "volume": 1000, "split_factor": Decimal("1")}


def _ann(key, day, **over):
    row = {"ticker": "600089.SH", "ann_key": key, "title": f"title {key}", "category": "年报",
           "announced_on": day, "url": f"http://pdf/{key}", "source": "cninfo"}
    return {**row, **over}


def test_announcements_are_append_only_by_source_and_key(v3_db):
    conn = v3_db
    first = [_ann("b", date(2026, 11, 3)), _ann("a", date(2026, 11, 1))]
    assert repo.store_announcements(conn, first, now=NOW) == {"inserted": 2, "existing": 0}
    again = [_ann("a", date(2026, 11, 1), title="edited"), _ann("c", date(2026, 11, 2)),
             _ann("a", date(2026, 11, 1), source="eastmoney")]  # same key from another source is a new row
    assert repo.store_announcements(conn, again, now=T1) == {"inserted": 2, "existing": 1}
    rows = repo.read_announcements(conn, "600089.SH", since=date(2026, 11, 1), cutoff_at=FAR_FUTURE)
    assert [(r["announced_on"], r["ann_key"], r["source"]) for r in rows] == [
        (date(2026, 11, 1), "a", "cninfo"), (date(2026, 11, 1), "a", "eastmoney"),
        (date(2026, 11, 2), "c", "cninfo"), (date(2026, 11, 3), "b", "cninfo")]
    assert rows[0]["title"] == "title a"  # the first copy is kept, never rewritten
    since = repo.read_announcements(conn, "600089.SH", since=date(2026, 11, 3), cutoff_at=FAR_FUTURE)
    assert [r["ann_key"] for r in since] == ["b"]
    assert repo.read_announcements(conn, "600089.SH", since=date(2026, 11, 1), cutoff_at=LONG_AGO) == []
    assert repo.read_announcements(conn, "000001.SZ", since=date(2026, 11, 1), cutoff_at=FAR_FUTURE) == []


def test_announcements_stored_after_the_cutoff_are_invisible(v3_db):
    conn = v3_db
    repo.store_announcements(conn, [_ann("a", date(2026, 11, 1))], now=NOW)
    between = conn.execute("SELECT clock_timestamp()").fetchone()[0]
    repo.store_announcements(conn, [_ann("b", date(2026, 11, 2))], now=NOW)
    rows = repo.read_announcements(conn, "600089.SH", since=date(2026, 11, 1), cutoff_at=between)
    assert [r["ann_key"] for r in rows] == ["a"]


def test_store_announcements_rejects_an_unknown_source(v3_db):
    with pytest.raises(CheckViolation):
        repo.store_announcements(v3_db, [_ann("a", date(2026, 11, 1), source="rss")], now=NOW)


def test_latest_announcement_dates(v3_db):
    conn = v3_db
    repo.store_announcements(conn, [
        _ann("a", date(2026, 11, 1)), _ann("b", date(2026, 11, 3)),
        _ann("c", date(2026, 10, 20), ticker="000001.SZ")], now=NOW)
    assert repo.latest_announcement_dates(conn, ["600089.SH", "000001.SZ", "600519.SH"], cutoff_at=FAR_FUTURE) == {
        "600089.SH": date(2026, 11, 3), "000001.SZ": date(2026, 10, 20)}
    assert repo.latest_announcement_dates(conn, ["600089.SH"], cutoff_at=LONG_AGO) == {}
    assert repo.latest_announcement_dates(conn, [], cutoff_at=FAR_FUTURE) == {}


def test_suspensions_round_trip_and_cutoff(v3_db):
    conn = v3_db
    days = [date(2026, 11, 2), date(2026, 11, 3), date(2026, 11, 4)]
    assert repo.store_suspensions(conn, "600089.SH", days, now=NOW, source="baostock") == {"inserted": 3, "existing": 0}
    again = [date(2026, 11, 4), date(2026, 11, 5)]
    assert repo.store_suspensions(conn, "600089.SH", again, now=T1, source="eastmoney") == {"inserted": 1, "existing": 1}
    got = repo.suspended_days(conn, "600089.SH", since=date(2026, 11, 3), until=date(2026, 11, 4), cutoff_at=FAR_FUTURE)
    assert got == {date(2026, 11, 3), date(2026, 11, 4)}
    assert repo.suspended_days(conn, "600089.SH", since=date(2026, 11, 1), until=date(2026, 11, 30),
                               cutoff_at=FAR_FUTURE) == {*days, date(2026, 11, 5)}
    assert repo.suspended_days(conn, "600089.SH", since=date(2026, 11, 1), until=date(2026, 11, 30),
                               cutoff_at=LONG_AGO) == set()
    assert repo.suspended_days(conn, "000001.SZ", since=date(2026, 11, 1), until=date(2026, 11, 30),
                               cutoff_at=FAR_FUTURE) == set()
    assert repo.store_suspensions(conn, "600089.SH", [], now=T2, source="baostock") == {"inserted": 0, "existing": 0}


def test_store_bars_without_extras_is_the_old_statement(v3_db):
    conn = v3_db
    day = date(2026, 11, 4)
    assert repo.store_bars(conn, "AAPL", [_bar(day)], now=NOW) == {"inserted": 1, "unchanged": 0}
    assert repo.read_bar_extras(conn, "AAPL", day, cutoff_at=NOW)[day] == {"prev_close": None, "cash_dividend": None}
    assert repo.store_bars(conn, "AAPL", [_bar(day)], now=T1) == {"inserted": 0, "unchanged": 1}
    bars = repo.read_bars(conn, "AAPL", day, cutoff_at=T1)
    assert set(bars[0]) == {"id", "price_date", "revision", "fetched_at", "open", "high", "low", "close",
                            "adj_close", "volume", "split_factor"}  # the read shape is unchanged


def test_store_bars_writes_extras_and_fills_missing_prev_close_with_a_revision(v3_db):
    conn = v3_db
    day = date(2026, 11, 4)
    repo.store_bars(conn, "600089.SH", [_bar(day)], now=T0, source="tencent")
    out = repo.store_bars(conn, "600089.SH", [{**_bar(day), "prev_close": Decimal("29.80"),
                                               "cash_dividend": Decimal("0.10")}], now=T1, source="baostock")
    assert out == {"inserted": 1, "unchanged": 0}
    assert repo.read_bar_extras(conn, "600089.SH", day, cutoff_at=T1)[day] == {"prev_close": 29.8, "cash_dividend": 0.1}
    again = repo.store_bars(conn, "600089.SH", [{**_bar(day), "prev_close": Decimal("29.80")}], now=T2,
                            source="baostock")
    assert again == {"inserted": 0, "unchanged": 1}


def test_read_bar_extras_takes_the_latest_revision_known_at_the_cutoff(v3_db):
    conn = v3_db
    day, nxt = date(2026, 11, 4), date(2026, 11, 5)
    repo.store_bars(conn, "600089.SH", [_bar(day), _bar(nxt)], now=T0, source="tencent")
    repo.store_bars(conn, "600089.SH", [{**_bar(day), "prev_close": Decimal("29.80")}], now=T1, source="baostock")
    assert repo.read_bar_extras(conn, "600089.SH", nxt, cutoff_at=T0) == {
        day: {"prev_close": None, "cash_dividend": None}, nxt: {"prev_close": None, "cash_dividend": None}}
    late = repo.read_bar_extras(conn, "600089.SH", nxt, cutoff_at=T2)
    assert late[day]["prev_close"] == 29.8 and late[nxt]["prev_close"] is None
    assert list(repo.read_bar_extras(conn, "600089.SH", day, cutoff_at=T2)) == [day]  # end_date bounds the window
    assert list(repo.read_bar_extras(conn, "600089.SH", nxt, cutoff_at=T2, limit=1)) == [nxt]


def test_a_prev_close_changing_value_alone_is_not_a_revision(v3_db):
    conn = v3_db
    day = date(2026, 11, 4)
    repo.store_bars(conn, "600089.SH", [{**_bar(day), "prev_close": Decimal("29.80")}], now=T0, source="baostock")
    out = repo.store_bars(conn, "600089.SH", [{**_bar(day), "prev_close": Decimal("29.90")}], now=T1,
                          source="baostock")
    assert out == {"inserted": 0, "unchanged": 1}  # only a missing prev_close counts as a change


def test_confirmed_stop_quantity_helpers(v3_db):
    conn = v3_db
    plan_id = plan_repo.insert_plan(conn, _plan_row())["id"]
    other = plan_repo.insert_plan(conn, {**_plan_row(), "ticker": "MSFT"})["id"]
    assert plan_repo.confirmed_quantities(conn, [plan_id, other, 999]) == {plan_id: None, other: None, 999: None}
    plan_repo.set_confirmed_quantity(conn, plan_id, Decimal("300"))
    plan_repo.scale_confirmed_quantity(conn, plan_id, Decimal("3"))
    plan_repo.scale_confirmed_quantity(conn, other, Decimal("3"))  # nothing confirmed: stays empty
    assert plan_repo.confirmed_quantities(conn, [plan_id, other]) == {plan_id: Decimal("900"), other: None}
    assert plan_repo.confirmed_quantities(conn, []) == {}
    assert "confirmed_stop_quantity" not in plan_repo.plan(conn, plan_id)
    assert all("confirmed_stop_quantity" not in p for p in plan_repo.plans_by_status(conn, plan_repo.ACTIVE))
    plan_repo.set_confirmed_quantity(conn, plan_id, None)
    assert plan_repo.confirmed_quantities(conn, [plan_id]) == {plan_id: None}


def test_confirmed_stop_quantity_helpers_tolerate_a_schema_without_the_column(v3_db):
    conn = v3_db
    plan_id = plan_repo.insert_plan(conn, _plan_row())["id"]
    assert plan_repo.confirmed_quantity_supported(conn)
    conn.execute("ALTER TABLE v3_plans DROP COLUMN confirmed_stop_quantity")
    assert not plan_repo.confirmed_quantity_supported(conn)
    plan_repo.set_confirmed_quantity(conn, plan_id, Decimal("300"))
    plan_repo.scale_confirmed_quantity(conn, plan_id, Decimal("3"))
    assert plan_repo.confirmed_quantities(conn, [plan_id, 999]) == {plan_id: None, 999: None}
    assert plan_repo.confirmed_quantities(conn, []) == {}
