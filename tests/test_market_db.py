"""v3.4 Task 3: connections, advisory locks, migrations and the tool environment follow the market."""
from __future__ import annotations

import os
import threading
import uuid
from datetime import date

import pytest
from psycopg.conninfo import conninfo_to_dict

import investment_assistant.core.market as market
from investment_assistant import migrate
from investment_assistant.core import locks
from investment_assistant.core import tx
from investment_assistant.data import collect as data_collect
from investment_assistant.facts import repo as facts_repo
from investment_assistant.toolsurface.env import make_env
from tests._rotation_seed import run_row


def _run(run_id):
    return run_row(run_id)


def test_us_url_is_passed_through_unchanged():
    url = "postgresql://u@h:5432/db"
    assert tx.database_url(url, market.US) is url


def test_cn_url_sets_search_path_only_to_cn():
    assert conninfo_to_dict(tx.database_url("postgresql://u@h:5432/db", market.CN))["options"] == "-c search_path=cn"


def test_market_schema_defaults_to_the_profile():
    assert tx.market_schema(market.US) is None
    assert tx.market_schema(market.CN) == "cn"


def test_writes_stay_in_their_market(two_markets_db):  # M2
    with market.use("cn"), tx._tx() as conn:
        facts_repo.insert_run(conn, _run("cn-run"))
    with tx.read_only_tx() as conn:
        assert facts_repo.latest_run(conn, None) is None
    with market.use("cn"), tx.read_only_tx() as conn:
        assert facts_repo.latest_run(conn, None)["run_id"] == "cn-run"


def _drop_table(schema, table):
    import psycopg
    from psycopg import sql

    with psycopg.connect(os.environ["INVESTMENT_ASSISTANT_DATABASE_URL"], autocommit=True) as conn:
        conn.execute(sql.SQL("DROP TABLE {}.{} CASCADE").format(sql.Identifier(schema), sql.Identifier(table)))


def test_cn_connection_never_sees_us_tables(two_markets_db):
    _drop_table(two_markets_db["cn"], "v3_runs")
    with market.use("cn"), pytest.raises(Exception) as err, tx.read_only_tx() as conn:
        conn.execute("SELECT 1 FROM v3_runs")
    assert "v3_runs" in str(err.value)  # the table is not found, rather than the US one being read


def test_family_locks_do_not_block_across_markets(two_markets_db):  # M20
    assert locks.family_lock_key("bars") == "data_family:bars"
    with market.use("cn"):
        assert locks.family_lock_key("bars") == "cn:data_family:bars"
    got_it = threading.Event()

    def other_market():
        with market.use("cn"), data_collect.family_locks(["bars"]):
            got_it.set()

    with data_collect.family_locks(["bars"]):
        worker = threading.Thread(target=other_market, daemon=True)
        worker.start()
        assert got_it.wait(5), "the cn family lock must not wait for the us one"
    worker.join(5)


@pytest.fixture
def empty_test_db():
    """A throwaway database on the explicit test server (not a schema: migrations 001-037 run on the default one)."""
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


def _columns(db, schema):
    import psycopg

    with psycopg.connect(db.url) as conn:
        return conn.execute(
            "SELECT table_name, column_name, data_type, is_nullable FROM information_schema.columns "
            "WHERE table_schema = %s ORDER BY 1, 2", (schema,)).fetchall()


def _forget_last_migration(db, schema):
    import psycopg
    from psycopg import sql

    with psycopg.connect(db.url, autocommit=True) as conn:
        conn.execute(sql.SQL("DELETE FROM {}.schema_migrations WHERE filename = '037_v3_3_rotation.sql'")
                     .format(sql.Identifier(schema)))


def test_migrate_builds_an_identical_market_schema(empty_test_db):
    migrate.run(empty_test_db.url, market="us")
    migrate.run(empty_test_db.url, market="cn")
    assert _columns(empty_test_db, "public") == _columns(empty_test_db, "cn")
    assert migrate.status(empty_test_db.url)["cn"]["ready"] is True


def test_status_reports_missing_and_lagging_market(empty_test_db):  # M4
    migrate.run(empty_test_db.url, market="us")
    assert migrate.status(empty_test_db.url)["cn"] == {
        "applied": 0, "latest": None, "ready": False, "reason": "A 股的表还没建"}
    migrate.run(empty_test_db.url, market="cn")
    _forget_last_migration(empty_test_db, "cn")
    assert migrate.status(empty_test_db.url)["cn"]["reason"] == "A 股的表落后于美股：缺 037_v3_3_rotation.sql"


def test_status_creates_nothing(empty_test_db):
    migrate.run(empty_test_db.url, market="us")
    migrate.status(empty_test_db.url)
    import psycopg

    with psycopg.connect(empty_test_db.url) as conn:
        assert conn.execute("SELECT 1 FROM information_schema.schemata WHERE schema_name = 'cn'").fetchone() is None


def test_us_status_is_always_ready(empty_test_db):
    status = migrate.status(empty_test_db.url)
    assert status["us"]["ready"] is True and status["us"]["reason"] is None


def test_tool_env_pins_its_market(two_markets_db):
    with market.use("cn"):
        env = make_env(session=date(2026, 11, 12), mode="chat", agent_session="t")
    assert env.market == "cn"
    assert env.read(lambda conn: conn.execute("SHOW search_path").fetchone()[0]) == two_markets_db["cn"]
    assert env.market == "cn"


def test_adapter_worker_threads_run_in_the_callers_market(restore_market):  # Review Focus 1
    from test_data_registry import DAY, NOW, adapter, memory_tx
    from investment_assistant.data import registry
    from investment_assistant.data.adapter_types import AdapterDeps

    seen = []

    def fetch(target, *args, **kwargs):
        seen.append(market.current().code)
        return [{"price_date": DAY}]

    market.require_explicit()  # a pool thread that was not given the market raises instead of falling back to us
    with market.use("cn"):
        registry.run_adapter(adapter(fetch), ["A", "B", "C", "D"], scope="manual", trigger="manual_family",
                             run_id=None, session=DAY, now=NOW,
                             deps=AdapterDeps(transaction=memory_tx, sleep=lambda _: None),
                             features={"backup_sources": True}, workers=3)
    assert seen == ["cn"] * 4


def test_cn_url_keeps_existing_options_and_adds_search_path():
    url = "postgresql://u@h:5432/db?options=-c%20statement_timeout%3D5000"
    options = conninfo_to_dict(tx.database_url(url, market.CN))["options"]
    assert options == "-c statement_timeout=5000 -c search_path=cn"


def test_cn_url_without_options_is_unchanged_in_other_parts():
    parts = conninfo_to_dict(tx.database_url("postgresql://u@h:5432/db", market.CN))
    assert (parts["host"], parts["port"], parts["dbname"], parts["user"]) == ("h", "5432", "db", "u")


def test_us_relative_strength_benchmark_missing_still_raises(v3_tx):
    """US keeps ``etf_bars.get(QQQ, [])``: QQQ outside sector_etfs is a BenchmarkMissing, no silent fallback read."""
    from investment_assistant.analysis import screen_rules
    from investment_assistant.config import AssistantConfig, V3Config
    from investment_assistant.facts import job
    from tests.test_v3_job import NOW, SESSION, seed_bars

    cfg = AssistantConfig(v3=V3Config(sector_etfs=("XLK",)))
    seed_bars(v3_tx, ["SPY", "QQQ", "XLK"])  # QQQ has bars, but it is not a sector ETF here
    v3_tx.commit()
    inputs = job.load_inputs(v3_tx, session=SESSION, now=NOW, cfg=cfg)
    assert inputs["benchmark_bars"] == []
    with pytest.raises(screen_rules.BenchmarkMissing):
        job.compute(inputs, session=SESSION, cfg=cfg)


def test_cn_relative_strength_benchmark_is_read_separately(v3_tx):
    from investment_assistant.config import AssistantConfig, V3Config
    from investment_assistant.facts import job
    from tests.test_v3_job import NOW, SESSION, seed_bars

    cfg = AssistantConfig(v3=V3Config(sector_etfs=("510300.SH",)))
    seed_bars(v3_tx, ["000300.SH", "510300.SH"])  # the benchmark is not among the sector ETFs
    v3_tx.commit()
    with market.use("cn"):
        inputs = job.load_inputs(v3_tx, session=SESSION, now=NOW, cfg=cfg)
    assert len(inputs["benchmark_bars"]) > 0 and "000300.SH" not in inputs["etf_bars"]
    assert inputs["benchmark_bars"] == inputs["spy_bars"]  # both are 000300.SH in the A-share profile
