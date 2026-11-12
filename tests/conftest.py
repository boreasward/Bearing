import os
import uuid
from pathlib import Path

import pytest
from fastapi.testclient import TestClient

from investment_assistant.api.app import create_app


@pytest.fixture(autouse=True)
def isolate_unit_tests_from_local_database(monkeypatch):
    """Individual DB tests opt in explicitly; a local .env must not make mocks use production."""
    monkeypatch.delenv("INVESTMENT_ASSISTANT_DATABASE_URL", raising=False)
    # A test-triggered load_dotenv() can still import keys from .env mid-session; the FRED key must never reach it.
    monkeypatch.delenv("FRED_API_KEY", raising=False)


@pytest.fixture(autouse=True)
def _drop_process_market_after_each_test():
    """A command-line ``main`` under test sets the process market; it must not leak into the next test."""
    yield
    from investment_assistant.core import market

    market._reset()


# 离线套件里的假服务都绑在回环地址上；macOS 系统代理的例外名单可能不含 127.0.0.1，
# 会让本应打到假服务的请求被代理拦截（ProxyError）。测试进程永远不应经代理访问回环地址。
for _name in ("no_proxy", "NO_PROXY"):
    _current = os.environ.get(_name, "")
    _hosts = {host.strip() for host in _current.split(",") if host.strip()}
    if not {"127.0.0.1", "localhost"} <= _hosts:
        os.environ[_name] = ",".join(sorted({*_hosts, "127.0.0.1", "localhost"}))


@pytest.fixture()
def client():
    return TestClient(create_app())


WORKBENCH_MIGRATIONS = (
    "002_watchlist_items.sql",
    "006_job_reports.sql",
    "007_scheduled_jobs.sql",
    "010_job_reports_target_dates.sql",
    "011_filings.sql",
    "016_us_workbench.sql",
    "017_trade_plans.sql",
    "018_pool_and_market_context.sql",
    "019_agent_track.sql",
    "020_review_expansion.sql",
    "023_screen_and_beijing_jobs.sql",
    "024_data_fetch_runs.sql",
    "025_stage_runs.sql",
    "026_plan_timeline.sql",
    "027_growth_loop.sql",
    "028_daily_workflow.sql",
    "029_executable_plans.sql",
    "030_accounts.sql",
    "031_five_layers.sql",
    "032_v3_agent_first.sql",
    "033_drop_v2_tables.sql",
    "034_v3_1_plan_line.sql",
    "035_v3_2_research_and_retro.sql",
    "036_v3_2_1_tool_results.sql",
    "037_v3_3_rotation.sql",
    "038_v3_4_a_share.sql",
)


def _workbench_schema(migrations):
    """Workbench schema in a throwaway Postgres schema, dropped afterwards; explicit test URL only."""
    url = os.environ.get("INVESTMENT_ASSISTANT_TEST_DATABASE_URL")
    if not url:
        pytest.skip("explicit test database URL required; disposable schema only")
    import psycopg
    from psycopg import sql

    schema = f"wb_test_{uuid.uuid4().hex[:12]}"
    with psycopg.connect(url) as conn:
        # Identifier composition is psycopg's parameterized form for schema names; the migration
        # files are trusted repo sources (multi-statement, plain-string simple protocol).
        # pi-lens-ignore: python-sql-injection -- Identifier() IS psycopg's parameterized form for DDL schema names
        conn.execute(sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(schema)))
        conn.execute(
            sql.SQL("SET search_path TO {}").format(sql.Identifier(schema))
        )  # pi-lens-ignore: python-sql-injection -- Identifier() composition
        for name in migrations:
            conn.execute(Path("migrations", name).read_text(encoding="utf-8"))  # type: ignore[call-overload, arg-type]  # pi-lens-ignore: python-sql-injection -- trusted repo migration files from the constant tuples above
        conn.commit()
        try:
            yield conn
        finally:
            conn.rollback()
            conn.execute(
                sql.SQL("DROP SCHEMA {} CASCADE").format(sql.Identifier(schema))
            )  # pi-lens-ignore: python-sql-injection -- Identifier() composition
            conn.commit()


@pytest.fixture
def workbench_db():
    """The schema through migration 038: the fact tables and the v3_ tables, the v2 tables dropped."""
    yield from _workbench_schema(WORKBENCH_MIGRATIONS)


@pytest.fixture
def v3_db():
    """The schema after migration 038: A-share sources, announcements and suspensions, v3.3 rotation records on top of v3.2 research/weekly briefs and tool results."""
    yield from _workbench_schema(WORKBENCH_MIGRATIONS)


@pytest.fixture
def v3_tx(v3_db, monkeypatch):
    """v3_db with core.tx.connection swapped to it."""
    from contextlib import contextmanager

    from investment_assistant.core import tx as core_tx

    @contextmanager
    def connection():
        yield v3_db

    monkeypatch.setattr(core_tx, "connection", connection)
    return v3_db


@pytest.fixture()
def restore_market():
    """One-shot CLIs set the process market; drop it (and strict mode) after the test."""
    from investment_assistant.core import market

    market._reset()
    yield
    market._reset()


def _record_migration_ledger(conn):
    """The ledger table the migration runner keeps, listing WORKBENCH_MIGRATIONS (what market readiness reads)."""
    conn.execute(
        "CREATE TABLE IF NOT EXISTS schema_migrations "
        "(filename TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())"
    )
    for name in WORKBENCH_MIGRATIONS:
        conn.execute("INSERT INTO schema_migrations (filename) VALUES (%s) ON CONFLICT DO NOTHING", (name,))


@pytest.fixture
def two_markets_db(monkeypatch):
    """Two throwaway schemas (both built from WORKBENCH_MIGRATIONS) standing in for the US and the A-share table sets.

    ``core.tx.market_schema`` is swapped so that us -> first schema, cn -> second; the database URL is the explicit test
    URL. Returns ``{"us": schema, "cn": schema}``. Both schemas are dropped afterwards."""
    url = os.environ.get("INVESTMENT_ASSISTANT_TEST_DATABASE_URL")
    if not url:
        pytest.skip("explicit test database URL required; disposable schema only")
    import psycopg
    from psycopg import sql

    from investment_assistant.core import tx as core_tx
    from investment_assistant.db import close_pools

    schemas = {code: f"wb_test_{code}_{uuid.uuid4().hex[:10]}" for code in ("us", "cn")}
    with psycopg.connect(url, autocommit=True) as conn:
        for schema in schemas.values():
            conn.execute(sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(schema)))
            conn.execute(sql.SQL("SET search_path TO {}").format(sql.Identifier(schema)))
            for name in WORKBENCH_MIGRATIONS:
                conn.execute(Path("migrations", name).read_text(encoding="utf-8"))  # type: ignore[call-overload, arg-type]
            _record_migration_ledger(conn)
    monkeypatch.setenv("INVESTMENT_ASSISTANT_DATABASE_URL", url)
    monkeypatch.setattr(core_tx, "market_schema", lambda market: schemas[market.code])
    try:
        yield schemas
    finally:
        close_pools()
        with psycopg.connect(url, autocommit=True) as conn:
            for schema in schemas.values():
                conn.execute(sql.SQL("DROP SCHEMA IF EXISTS {} CASCADE").format(sql.Identifier(schema)))


@pytest.fixture
def us_only_db(monkeypatch):
    """One throwaway schema standing in for the US table set; the A-share schema name points at nothing.

    ``core.tx.market_schema`` is swapped so that us -> the built schema and cn -> a schema that does not exist (the
    state of a service whose ``migrate --market cn`` has not run yet). Returns ``{"us": schema, "cn": missing}``."""
    url = os.environ.get("INVESTMENT_ASSISTANT_TEST_DATABASE_URL")
    if not url:
        pytest.skip("explicit test database URL required; disposable schema only")
    import psycopg
    from psycopg import sql

    from investment_assistant.core import tx as core_tx
    from investment_assistant.db import close_pools

    schemas = {"us": f"wb_test_us_{uuid.uuid4().hex[:10]}", "cn": f"wb_test_missing_{uuid.uuid4().hex[:10]}"}
    with psycopg.connect(url, autocommit=True) as conn:
        conn.execute(sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(schemas["us"])))
        conn.execute(sql.SQL("SET search_path TO {}").format(sql.Identifier(schemas["us"])))
        for name in WORKBENCH_MIGRATIONS:
            conn.execute(Path("migrations", name).read_text(encoding="utf-8"))  # type: ignore[call-overload, arg-type]
        _record_migration_ledger(conn)
    monkeypatch.setenv("INVESTMENT_ASSISTANT_DATABASE_URL", url)
    monkeypatch.setattr(core_tx, "market_schema", lambda market: schemas[market.code])
    try:
        yield schemas
    finally:
        close_pools()
        with psycopg.connect(url, autocommit=True) as conn:
            conn.execute(sql.SQL("DROP SCHEMA IF EXISTS {} CASCADE").format(sql.Identifier(schemas["us"])))


@pytest.fixture
def empty_test_db():
    """A throwaway database on the explicit test server (not a schema: migrations 001-038 run on the default one)."""
    base = os.environ.get("INVESTMENT_ASSISTANT_TEST_DATABASE_URL")
    if not base:
        pytest.skip("explicit test database URL required; disposable database only")
    import psycopg
    from psycopg import sql
    from psycopg.conninfo import make_conninfo

    from investment_assistant.db import close_pools

    name = f"wb_empty_{uuid.uuid4().hex[:12]}"
    with psycopg.connect(base, autocommit=True) as conn:
        conn.execute(sql.SQL("CREATE DATABASE {}").format(sql.Identifier(name)))

    class Db:
        url = make_conninfo(base, dbname=name)

    try:
        yield Db
    finally:
        close_pools()
        with psycopg.connect(base, autocommit=True) as conn:
            conn.execute(sql.SQL("DROP DATABASE IF EXISTS {} WITH (FORCE)").format(sql.Identifier(name)))
