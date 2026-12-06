"""Guards shared by the contract exporters, and the schema snapshot.

Not part of the default test paths. Run from the repository root with
``python -m pytest -q scripts/contracts``; the database cases need
INVESTMENT_ASSISTANT_TEST_DATABASE_URL (the disposable cluster on localhost:55433).
"""

from __future__ import annotations

import json
import os
import socket

import psycopg
import pytest

from scripts.contracts import common, export_schema

URL = "postgresql://test@127.0.0.1:55433/workbench_test"
REAL_ENV = "INVESTMENT_ASSISTANT_DATABASE_URL"


@pytest.fixture()
def db_url(monkeypatch):
    url = os.environ.get(common.TEST_URL_ENV)
    if not url:
        pytest.skip("explicit disposable test database URL required")
    monkeypatch.delenv(REAL_ENV, raising=False)
    return url


def contract_schemas(url: str) -> int:
    with psycopg.connect(url) as conn:
        row = conn.execute(r"SELECT count(*) FROM pg_namespace WHERE nspname LIKE 'contract\_%'").fetchone()
    assert row is not None
    return row[0]


@pytest.mark.parametrize("url", [URL, "postgresql://test@localhost:55433/workbench_test"])
def test_disposable_url_accepts_the_local_disposable_port(monkeypatch, url):
    monkeypatch.setenv(common.TEST_URL_ENV, url)
    assert common.disposable_url() == url


@pytest.mark.parametrize(
    "url",
    [
        "",
        "not a url",
        "postgresql://test@127.0.0.1:5432/workbench_test",
        "postgresql://test@db.example.invalid:55433/workbench_test",
        "postgresql://test@127.0.0.1:55433/workbench_test?hostaddr=10.0.0.1",
        "postgresql://test@127.0.0.1,10.0.0.1:55433,55433/workbench_test",
        "postgresql://test@127.0.0.1:55433",
    ],
)
def test_disposable_url_refuses_everything_else(monkeypatch, url):
    monkeypatch.setenv(common.TEST_URL_ENV, url)
    with pytest.raises(SystemExit) as refused:
        common.disposable_url()
    assert "55433" in str(refused.value)


def test_disposable_url_never_uses_the_real_database_variable(monkeypatch):
    monkeypatch.setenv(REAL_ENV, URL)
    monkeypatch.delenv(common.TEST_URL_ENV, raising=False)
    with pytest.raises(SystemExit):
        common.disposable_url()
    assert REAL_ENV not in os.environ


def test_disposable_url_drops_libpq_overrides(monkeypatch):
    monkeypatch.setenv(common.TEST_URL_ENV, URL)
    monkeypatch.setenv("PGHOSTADDR", "10.0.0.1")
    monkeypatch.setenv("PGSERVICE", "production")
    common.disposable_url()
    assert "PGHOSTADDR" not in os.environ
    assert "PGSERVICE" not in os.environ


def test_deny_external_network_refuses_non_loopback_connections():
    with common.deny_external_network(), socket.socket() as sock:
        sock.settimeout(1)
        with pytest.raises(common.ExternalNetworkBlocked):
            sock.connect(("192.0.2.1", 80))
        with pytest.raises(common.ExternalNetworkBlocked):
            sock.connect_ex(("example.invalid", 80))


def test_deny_external_network_allows_loopback_and_restores():
    original = socket.socket.connect
    with socket.socket() as server:
        server.bind(("127.0.0.1", 0))
        server.listen()
        with common.deny_external_network(), socket.socket() as client:
            client.connect(server.getsockname())
    assert socket.socket.connect is original


def test_temp_schema_is_used_and_removed(db_url):
    with common.temp_schema(db_url) as (conn, schema):
        assert schema.startswith("contract_")
        assert conn.execute("SELECT current_schema()").fetchone()[0] == schema
        conn.execute("CREATE TABLE probe (id int)")
        conn.commit()
    with psycopg.connect(db_url) as conn:
        assert conn.execute("SELECT count(*) FROM pg_namespace WHERE nspname = %s", (schema,)).fetchone()[0] == 0


def test_temp_schema_is_removed_after_a_failure(db_url):
    with pytest.raises(RuntimeError, match="boom"), common.temp_schema(db_url) as (conn, schema):
        conn.execute("CREATE TABLE probe (id int)")
        raise RuntimeError("boom")
    with psycopg.connect(db_url) as conn:
        assert conn.execute("SELECT count(*) FROM pg_namespace WHERE nspname = %s", (schema,)).fetchone()[0] == 0


def test_export_schema_writes_a_stable_snapshot(db_url, tmp_path):
    before = contract_schemas(db_url)
    output = tmp_path / "schema.json"
    export_schema.main(["--output", str(output)])
    first = output.read_text(encoding="utf-8")
    export_schema.main(["--output", str(output)])
    assert output.read_text(encoding="utf-8") == first
    assert contract_schemas(db_url) == before
    assert "contract_" not in first
    ledger = json.loads(first)["tables"]["schema_migrations"]
    assert ledger["columns"] == [
        ["filename", "text", False, None],
        ["applied_at", "timestamp with time zone", False, "now()"],
    ]
    assert ledger["constraints"] == [["schema_migrations_pkey", "p", "PRIMARY KEY (filename)"]]
    assert ledger["indexes"] == [
        [
            "schema_migrations_pkey",
            "CREATE UNIQUE INDEX schema_migrations_pkey ON {schema}.schema_migrations USING btree (filename)",
        ]
    ]
