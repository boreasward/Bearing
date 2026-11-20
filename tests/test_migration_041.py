"""Migration 041: the three v3.6 backtest tables and nothing else. Disposable schemas only."""

from pathlib import Path

import conftest
import pytest
from psycopg import errors

MIGRATION_041 = (Path(__file__).resolve().parents[1] / "migrations" / "041_v3_6_backtest.sql").read_text(
    encoding="utf-8"
)
THROUGH_040 = tuple(name for name in conftest.WORKBENCH_MIGRATIONS if name < "041")
NEW_TABLES = ("v3_backtest_bars", "v3_backtest_runs", "v3_backtest_trades")


@pytest.fixture
def at_040():
    yield from conftest._workbench_schema(THROUGH_040)


def _run_041(conn):
    conn.execute(MIGRATION_041)  # pi-lens-ignore: python-sql-injection -- trusted repo migration file
    conn.commit()


def _shape(conn):
    """Columns, constraint definitions and indexes of every table but the new ones; constraint names left out."""
    schema = conn.execute("SELECT current_schema()").fetchone()[0]
    columns = conn.execute(
        "SELECT table_name, column_name, data_type, is_nullable, column_default "
        "FROM information_schema.columns WHERE table_schema = %s AND table_name NOT LIKE 'v3_backtest_%%' "
        "ORDER BY table_name, column_name",
        (schema,),
    ).fetchall()
    constraints = conn.execute(
        "SELECT conrelid::regclass::text, contype, pg_get_constraintdef(oid) FROM pg_constraint "
        "WHERE connamespace = %s::regnamespace AND conrelid::regclass::text NOT LIKE 'v3_backtest_%%' ORDER BY 1, 2, 3",
        (schema,),
    ).fetchall()
    indexes = conn.execute(
        "SELECT tablename, indexdef FROM pg_indexes WHERE schemaname = %s AND tablename NOT LIKE 'v3_backtest_%%' "
        "ORDER BY 1, 2",
        (schema,),
    ).fetchall()
    return columns, constraints, indexes


def _tables(conn):
    return {
        name
        for (name,) in conn.execute(
            "SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema()"
        )
    }


def test_041_creates_three_tables_and_touches_nothing_else(at_040):
    conn = at_040
    conn.execute(
        "INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, revision, fetched_at) "
        "VALUES ('AAA', '2026-11-18', 1, 2, 1, 2, 10, 2, 1, now())"
    )
    conn.commit()
    tables_before = _tables(conn)
    shape_before = _shape(conn)
    bars_before = conn.execute("SELECT count(*) FROM price_bars").fetchone()
    assert not set(NEW_TABLES) & tables_before

    _run_041(conn)

    assert _tables(conn) - tables_before == set(NEW_TABLES)
    assert _shape(conn) == shape_before
    assert conn.execute("SELECT count(*) FROM price_bars").fetchone() == bars_before == (1,)
    trade_columns = {
        name
        for (name,) in conn.execute(
            "SELECT column_name FROM information_schema.columns "
            "WHERE table_schema = current_schema() AND table_name = 'v3_backtest_trades'"
        )
    }
    assert trade_columns >= {
        "run_id", "ticker", "session", "control", "kinds", "close", "atr", "levels", "status", "reason",
        "fill_session", "fill_price", "sells", "exit_session", "exit_reason", "sessions_held", "stage",
        "r_gross", "r_net", "ret5", "ret10", "ret20", "regime", "industry", "industry_tier", "atr_pct",
        "off_high", "trend",
    }  # fmt: skip


def test_041_bars_table_has_adj_close(at_040):
    conn = at_040
    _run_041(conn)
    row = conn.execute(
        "SELECT is_nullable, data_type FROM information_schema.columns "
        "WHERE table_schema = current_schema() AND table_name = 'v3_backtest_bars' AND column_name = 'adj_close'"
    ).fetchone()
    assert row == ("NO", "numeric")


def test_041_is_reentrant(at_040):
    conn = at_040
    _run_041(conn)
    conn.execute("INSERT INTO v3_backtest_runs (status, params) VALUES ('running', '{}'::jsonb)")
    conn.commit()
    _run_041(conn)
    assert conn.execute("SELECT count(*) FROM v3_backtest_runs").fetchone() == (1,)


def test_run_status_is_constrained(at_040):
    conn = at_040
    _run_041(conn)
    for status in ("running", "done", "failed"):
        conn.execute("INSERT INTO v3_backtest_runs (status, params) VALUES (%s, '{}'::jsonb)", (status,))
    conn.commit()
    with pytest.raises(errors.CheckViolation):
        conn.execute("INSERT INTO v3_backtest_runs (status, params) VALUES ('paused', '{}'::jsonb)")
    conn.rollback()
