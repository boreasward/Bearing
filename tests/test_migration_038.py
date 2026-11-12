"""v3.4 Task 2: migration 038 on a throwaway database holding both market schemas."""
from __future__ import annotations

from datetime import UTC, date, datetime

import psycopg
import pytest
from psycopg import errors, sql

from investment_assistant import migrate
from investment_assistant.facts import plan_repo

NOW = datetime(2026, 11, 4, 12, 0, tzinfo=UTC)
DAY = date(2026, 11, 4)
LAST = "038_v3_4_a_share.sql"


def _columns(db, schema):
    with psycopg.connect(db.url) as conn:
        return conn.execute(
            "SELECT table_name, column_name, data_type, is_nullable FROM information_schema.columns "
            "WHERE table_schema = %s ORDER BY 1, 2", (schema,)).fetchall()


def _plan_row():
    return {
        "session": DAY, "ticker": "AAPL", "origin": "brief", "entry_type": "pullback", "entry_low": 100.0,
        "entry_high": 101.0, "stop": 99.0, "target1": 110.0, "levels_source": "host", "max_hold_sessions": 20,
        "valid_from": DAY, "valid_until": date(2026, 11, 16), "shares": 100, "sizing": {"risk_pct": 0.01},
        "warnings": [], "thesis": "t", "invalidation": "i", "counter": "", "refs": [], "agent_session": "as-1"}


def _seed_us_rows(db):
    with psycopg.connect(db.url) as conn:
        conn.execute(
            "INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, revision, "
            "fetched_at, source) VALUES ('AAPL', %s, 1, 2, 1, 2, 10, 2, 1, %s, 'yfinance')", (DAY, NOW))
        conn.execute(
            "INSERT INTO news_items (source, title, url, fetched_at, content_hash) "
            "VALUES ('yfinance', 't', 'http://x', %s, 'h')", (NOW,))
        conn.execute(
            "INSERT INTO earnings_dates (ticker, earnings_date, status, source, fetched_at) "
            "VALUES ('AAPL', %s, 'known', 'yfinance', %s)", (DAY, NOW))
        plan_repo.insert_plan(conn, _plan_row())
        conn.commit()


def _snapshot_rows(db, schema):
    out = {}
    with psycopg.connect(db.url) as conn:
        for table in ("price_bars", "news_items", "earnings_dates", "v3_plans"):
            query = sql.SQL("SELECT t::text FROM {}.{} t ORDER BY 1").format(
                sql.Identifier(schema), sql.Identifier(table))
            out[table] = conn.execute(query).fetchall()
    return out


def _rerun_last_migration(db, code):
    schema = "public" if code == "us" else code
    with psycopg.connect(db.url, autocommit=True) as conn:
        conn.execute(sql.SQL("DELETE FROM {}.schema_migrations WHERE filename = %s")
                     .format(sql.Identifier(schema)), (LAST,))
    assert migrate.run(db.url, market=code) == [LAST]


def test_038_runs_on_both_markets_and_schemas_stay_identical(empty_test_db):
    for code in ("us", "cn"):
        migrate.run(empty_test_db.url, market=code)
    assert _columns(empty_test_db, "public") == _columns(empty_test_db, "cn")
    status = migrate.status(empty_test_db.url)
    assert status["us"]["latest"] == status["cn"]["latest"] == "038_v3_4_a_share.sql"


def test_038_is_rerunnable_and_leaves_us_rows_untouched(empty_test_db):
    migrate.run(empty_test_db.url, market="us")
    _seed_us_rows(empty_test_db)
    before = _snapshot_rows(empty_test_db, "public")
    assert all(len(rows) == 1 for rows in before.values())
    _rerun_last_migration(empty_test_db, "us")
    assert _snapshot_rows(empty_test_db, "public") == before


_BARE = {
    "price_bars": ("INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, revision, "
                   "fetched_at, source) VALUES ('600089.SH', %(day)s, 1, 2, 1, 2, 10, 2, %(rev)s, %(now)s, %(v)s)"),
    "news_items": ("INSERT INTO news_items (source, title, url, fetched_at, content_hash) "
                   "VALUES (%(v)s, 't', 'http://x', %(now)s, 'h')"),
    "earnings_dates": ("INSERT INTO earnings_dates (ticker, earnings_date, status, source, fetched_at) "
                       "VALUES ('600089.SH', %(day)s, 'known', %(v)s, %(now)s)"),
    "data_fetch_runs": ("INSERT INTO data_fetch_runs (family, job, trigger, scope, status, target_count, ok_count, "
                        "started_at, finished_at) VALUES (%(v)s, 'j', 'scheduled', 'family', 'success', 1, 1, "
                        "%(now)s, %(now)s)"),
}


@pytest.mark.parametrize("table, column, good, bad", [
    ("price_bars", "source", "tencent", "yahoo"),
    ("news_items", "source", "eastmoney", "rss"),
    ("earnings_dates", "source", "cninfo", "bloomberg"),
    ("data_fetch_runs", "family", "announcements", "futures"),
])
def test_source_constraints_accept_a_share_sources_only_from_the_list(empty_test_db, table, column, good, bad):
    migrate.run(empty_test_db.url, market="us")
    with psycopg.connect(empty_test_db.url) as conn:
        params = {"day": DAY, "now": NOW}
        conn.execute(_BARE[table], {**params, "v": good, "rev": 1})
        conn.commit()
        with pytest.raises(errors.CheckViolation):
            conn.execute(_BARE[table], {**params, "v": bad, "rev": 2})
        conn.rollback()
        # the old values stay valid; 'macro' joins 'announcements' as a fetch family
        extra = {"price_bars": "csindex", "news_items": "sec_8k", "earnings_dates": "nasdaq",
                 "data_fetch_runs": "macro"}[table]
        conn.execute(_BARE[table], {**params, "v": extra, "rev": 3})
        conn.commit()


def test_new_tables_and_columns_exist_with_uniqueness(empty_test_db):
    migrate.run(empty_test_db.url, market="cn")
    with psycopg.connect(empty_test_db.url) as conn:
        conn.execute("SET search_path TO cn")
        ann = ("INSERT INTO announcements (ticker, ann_key, title, announced_on, source, fetched_at) "
               "VALUES ('600089.SH', 'k1', 't', %s, 'cninfo', %s)")
        conn.execute(ann, (DAY, NOW))
        with pytest.raises(errors.UniqueViolation):
            conn.execute(ann, (DAY, NOW))
        conn.rollback()
        conn.execute("SET search_path TO cn")
        sus = "INSERT INTO suspensions (ticker, price_date, source, fetched_at) VALUES ('600089.SH', %s, 'baostock', %s)"
        conn.execute(sus, (DAY, NOW))
        with pytest.raises(errors.UniqueViolation):
            conn.execute(sus, (DAY, NOW))
        conn.rollback()
        conn.execute("SET search_path TO cn")
        with pytest.raises(errors.CheckViolation):
            conn.execute("INSERT INTO suspensions (ticker, price_date, source, fetched_at) "
                         "VALUES ('600089.SH', %s, 'yfinance', %s)", (DAY, NOW))
        conn.rollback()
        nullable = dict(conn.execute(
            "SELECT table_name || '.' || column_name, is_nullable FROM information_schema.columns "
            "WHERE table_schema = 'cn' AND column_name IN ('prev_close', 'cash_dividend', 'confirmed_stop_quantity')"
        ).fetchall())
        assert nullable == {"price_bars.prev_close": "YES", "price_bars.cash_dividend": "YES",
                            "v3_plans.confirmed_stop_quantity": "YES"}
