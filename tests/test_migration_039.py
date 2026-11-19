"""Migration 039 drops the A-share schema and undoes 038 on the US tables; disposable schemas."""

from decimal import Decimal
from pathlib import Path

import conftest
import psycopg
import pytest

MIGRATION_039 = (Path(__file__).resolve().parents[1] / "migrations" / "039_drop_a_share.sql").read_text(
    encoding="utf-8"
)
BEFORE_038 = tuple(name for name in conftest.WORKBENCH_MIGRATIONS if name < "038")
THROUGH_038 = tuple(name for name in conftest.WORKBENCH_MIGRATIONS if name < "039")


@pytest.fixture
def at_037():
    yield from conftest._workbench_schema(BEFORE_038)


@pytest.fixture
def at_038():
    yield from conftest._workbench_schema(THROUGH_038)


def _insert_plan(conn, ticker="AAA", **extra):
    """Raw insert of a v3_plans row; extra columns (rotation columns) go in by name."""
    columns = [
        "session", "ticker", "origin", "entry_type", "levels_source", "max_hold_sessions",
        "valid_from", "valid_until", "thesis", "invalidation", "agent_session",
    ]  # fmt: skip
    values = [
        "2026-11-09", ticker, "brief", "pullback", "host", 20, "2026-11-09", "2026-11-16", "论点", "失效", "as-1",
    ]  # fmt: skip
    for name, value in extra.items():
        columns.append(name)
        values.append(value)
    placeholders = ", ".join(["%s"] * len(columns))
    sql = f"INSERT INTO v3_plans ({', '.join(columns)}) VALUES ({placeholders}) RETURNING id"
    # pi-lens-ignore: python-sql-injection -- column names are literals in this test, values are %s parameters
    return conn.execute(sql, values).fetchone()[0]


def _shape(conn):
    """Columns and check-constraint definitions of the connection's schema; constraint names left out."""
    schema = conn.execute("SELECT current_schema()").fetchone()[0]
    columns = conn.execute(
        "SELECT table_name, column_name, data_type, is_nullable, column_default "
        "FROM information_schema.columns WHERE table_schema = %s ORDER BY table_name, column_name",
        (schema,),
    ).fetchall()
    checks = conn.execute(
        "SELECT conrelid::regclass::text, pg_get_constraintdef(oid) FROM pg_constraint "
        "WHERE connamespace = %s::regnamespace AND contype = 'c' ORDER BY 1, 2",
        (schema,),
    ).fetchall()
    return columns, checks


def test_us_tables_end_up_as_after_037(at_037, at_038):
    at_038.execute(MIGRATION_039)
    assert _shape(at_038) == _shape(at_037)


def test_rerun_changes_nothing(at_038):
    at_038.execute(MIGRATION_039)
    once = _shape(at_038)
    at_038.execute(MIGRATION_039)
    assert _shape(at_038) == once


def test_drops_the_cn_schema(at_038):
    at_038.execute("CREATE SCHEMA IF NOT EXISTS cn")
    at_038.execute("CREATE TABLE IF NOT EXISTS cn.price_bars (id int)")
    at_038.execute(MIGRATION_039)
    assert at_038.execute("SELECT to_regnamespace('cn') IS NULL").fetchone()[0]


_BAR = (
    "INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, source, revision, "
    "fetched_at{extra_columns}) VALUES ('AAA', '2026-11-12', 10, 11, 9, 10.5, 1000, 10.5, {source}, 1, now()"
    "{extra_values})"
)

GUARD_CASES = {
    "announcements": (
        "INSERT INTO announcements (ticker, ann_key, title, announced_on, source, fetched_at) "
        "VALUES ('600000.SH', 'k1', '公告', '2026-11-12', 'cninfo', now())"
    ),
    "suspensions": (
        "INSERT INTO suspensions (ticker, price_date, source, fetched_at) "
        "VALUES ('600000.SH', '2026-11-12', 'baostock', now())"
    ),
    "prev_close": _BAR.format(extra_columns=", prev_close", source="'yfinance'", extra_values=", 10.2"),
    "cash_dividend": _BAR.format(extra_columns=", cash_dividend", source="'yfinance'", extra_values=", 0.3"),
    "bars_source": _BAR.format(extra_columns="", source="'tencent'", extra_values=""),
    "news_source": (
        "INSERT INTO news_items (source, title, url, fetched_at, content_hash) "
        "VALUES ('eastmoney', '新闻', 'https://example.com/n1', now(), 'h1')"
    ),
    "earnings_source": (
        "INSERT INTO earnings_dates (ticker, earnings_date, status, source, fetched_at) "
        "VALUES ('AAA', '2026-11-20', 'known', 'cninfo', now())"
    ),
    "fetch_family": (
        "INSERT INTO data_fetch_runs (family, job, trigger, scope, status, target_count, ok_count, "
        "started_at, finished_at) VALUES ('macro', 'j', 'scheduled', 'family', 'success', 1, 1, now(), now())"
    ),
}
# 每个用例须撞上自己那一条保护，而不是更早的一条。
GUARD_MESSAGES = {
    "announcements": "announcements 有",
    "suspensions": "suspensions 有",
    "prev_close": "price_bars.prev_close 有",
    "cash_dividend": "price_bars.cash_dividend 有",
    "bars_source": "price_bars 有 1 行的来源",
    "news_source": "news_items 有",
    "earnings_source": "earnings_dates 有",
    "fetch_family": "data_fetch_runs 有",
}


@pytest.mark.parametrize("case", sorted(GUARD_CASES))
def test_guard_aborts_when_us_tables_use_038_objects(at_038, case):
    at_038.execute(GUARD_CASES[case])
    with pytest.raises(psycopg.errors.RaiseException, match=f"039 中止：{GUARD_MESSAGES[case]}"):
        at_038.execute(MIGRATION_039)
    at_038.rollback()
    kept = at_038.execute(
        "SELECT to_regclass('announcements') IS NOT NULL, to_regclass('suspensions') IS NOT NULL"
    ).fetchone()
    assert kept == (True, True)


def test_us_rows_keep_their_other_columns(at_038):
    plan_id = _insert_plan(at_038, confirmed_stop_order="155.85", confirmed_stop_quantity="20")
    at_038.execute(MIGRATION_039)
    row = at_038.execute("SELECT ticker, confirmed_stop_order FROM v3_plans WHERE id = %s", (plan_id,)).fetchone()
    assert row == ("AAA", Decimal("155.85"))
    columns = {
        name
        for (name,) in at_038.execute(
            "SELECT column_name FROM information_schema.columns "
            "WHERE table_schema = current_schema() AND table_name = 'v3_plans'"
        )
    }
    assert "confirmed_stop_quantity" not in columns
    assert "confirmed_stop_order" in columns
