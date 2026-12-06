"""The GET snapshots and the seeded proxy database. Not part of the default test paths (see test_common.py)."""

from __future__ import annotations

import json
import uuid
from datetime import UTC, datetime

import psycopg
import pytest
from psycopg import sql

from scripts.contracts import common, export_http, seed_disposable
from scripts.contracts.test_common import REAL_ENV, contract_schemas, db_url  # noqa: F401 - fixture

EXPECTED = {
    "GET_today", "GET_briefs", "GET_briefs_latest", "GET_plans", "GET_plans_1", "GET_watchlist",
    "GET_watchlist_MSFT", "GET_signals_stats", "GET_market", "GET_account", "GET_ledger", "GET_retrospect",
    "GET_backtest", "GET_backtest_reference", "GET_backtest_history", "GET_runs", "GET_settings",
    "GET_settings_options", "GET_chats", "GET_plans_999999", "GET_nope",
}  # fmt: skip


def test_normalize_masks_only_volatile_values():
    identifier = "550e8400-e29b-41d4-a716-446655440000"
    raw = {
        "cutoff_at": "2026-11-05T03:30:00+00:00",
        "generated_at": "x",
        "now": "y",
        "pushed_at": None,
        "stopped_at": 3,
        "chat_id": identifier,
        "text": f"call {identifier}",
        "session": "2026-11-04",
        "rows": [{"created_at": "t", "ids": [identifier.upper()]}],
    }
    assert export_http.normalize(raw) == {
        "cutoff_at": "<ts>",
        "generated_at": "<ts>",
        "now": "<ts>",
        "pushed_at": None,
        "stopped_at": 3,
        "chat_id": "<uuid>",
        "text": f"call {identifier}",
        "session": "2026-11-04",
        "rows": [{"created_at": "<ts>", "ids": ["<uuid>"]}],
    }


@pytest.mark.parametrize(
    ("path", "name"),
    [
        ("/api/today", "GET_today.json"),
        ("/api/signals/stats", "GET_signals_stats.json"),
        ("/api/plans/999999", "GET_plans_999999.json"),
        ("/api/watchlist/MSFT", "GET_watchlist_MSFT.json"),
    ],
)
def test_file_name(path, name):
    assert export_http.file_name("GET", path) == name


def test_refuses_a_database_that_is_not_disposable(monkeypatch, tmp_path):
    monkeypatch.setenv(common.TEST_URL_ENV, "postgresql://test@127.0.0.1:5432/workbench_test")
    with pytest.raises(SystemExit):
        export_http.main(["--output", str(tmp_path / "http")])
    assert not (tmp_path / "http").exists()


def test_export_writes_21_stable_snapshots(db_url, monkeypatch, tmp_path):  # noqa: F811
    # Neither the real database variable nor the page password of this shell may reach the export.
    monkeypatch.setenv(REAL_ENV, "postgresql://nobody@127.0.0.1:1/real")
    monkeypatch.setenv("SERVER_PWD", "secret")
    before = contract_schemas(db_url)
    output = tmp_path / "http"
    output.mkdir()
    (output / "GET_removed.json").write_text("{}", encoding="utf-8")

    export_http.main(["--output", str(output)])
    first = {path.name: path.read_bytes() for path in output.iterdir()}
    monkeypatch.setenv(common.TEST_URL_ENV, db_url)
    export_http.main(["--output", str(output)])

    assert {path.name: path.read_bytes() for path in output.iterdir()} == first
    assert contract_schemas(db_url) == before
    assert {name.removesuffix(".json") for name in first} == EXPECTED
    snapshots = {name.removesuffix(".json"): json.loads(content) for name, content in first.items()}
    missing = {"GET_plans_999999", "GET_nope"}
    assert {name: s["status"] for name, s in snapshots.items()} == {
        name: 404 if name in missing else 200 for name in EXPECTED
    }
    assert snapshots["GET_nope"]["body"] == {"error": "not found"}
    assert snapshots["GET_today"]["request"] == {"method": "GET", "path": "/api/today", "query": {}}
    assert snapshots["GET_today"]["body"]["cutoff_at"] == "<ts>"
    assert snapshots["GET_backtest_reference"]["request"]["query"] == {"kind": "pullback_end", "ticker": "T0"}
    assert snapshots["GET_backtest_history"]["request"]["query"] == {"ticker": "T0"}
    # the seed is rich enough for the pages of phase 1 to have something to show
    assert snapshots["GET_plans_1"]["body"]["ticker"] == "AAA"
    assert snapshots["GET_briefs"]["body"]["briefs"]
    assert snapshots["GET_chats"]["body"]["chats"]
    assert snapshots["GET_market"]["body"]["breadth"]["tickers"] == 100
    assert snapshots["GET_settings"]["body"]["runtime"] == "fake"
    assert snapshots["GET_settings_options"]["body"]["providers"] == ["example"]
    assert snapshots["GET_backtest"]["body"]
    today = datetime.now(UTC).date().isoformat()
    assert not [name for name, content in first.items() if today.encode() in content], "wall clock in a snapshot"


@pytest.fixture()
def empty_database(db_url):  # noqa: F811
    name = f"contract_seed_{uuid.uuid4().hex[:12]}"
    with psycopg.connect(db_url, autocommit=True) as admin:
        admin.execute(sql.SQL("CREATE DATABASE {}").format(sql.Identifier(name)))
        try:
            yield f"postgresql://test@127.0.0.1:55433/{name}"
        finally:
            admin.execute(sql.SQL("DROP DATABASE {} WITH (FORCE)").format(sql.Identifier(name)))


def test_seed_disposable_fills_an_empty_database_once(empty_database):
    seed_disposable.main(["--database-url", empty_database])
    with psycopg.connect(empty_database) as conn:
        assert conn.execute("SELECT count(*) FROM schema_migrations").fetchone()[0] == 41
        assert conn.execute("SELECT count(*) FROM v3_plans").fetchone()[0] >= 3
    with pytest.raises(SystemExit, match="empty"):
        seed_disposable.main(["--database-url", empty_database])


def test_seed_disposable_refuses_other_servers():
    with pytest.raises(SystemExit, match="55433"):
        seed_disposable.main(["--database-url", "postgresql://test@127.0.0.1:5432/workbench_proxy"])
