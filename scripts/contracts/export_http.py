"""Snapshot the GET interfaces of the Python service over one fixed seed, as the answer the Go services and the React
tests are compared with.

Run from the repository root:

    INVESTMENT_ASSISTANT_TEST_DATABASE_URL=postgresql://test@127.0.0.1:55433/workbench_test \\
        python -m scripts.contracts.export_http

The schema is a throwaway one in the disposable database, the clock of the page routes is frozen, configuration and the
Pi directory are temporary files, and no connection may leave the machine. The seeds are those of the Python tests.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import sys
import tempfile
from collections.abc import Iterator
from contextlib import contextmanager
from datetime import datetime, timedelta, tzinfo
from importlib import import_module
from pathlib import Path
from typing import Any
from unittest.mock import patch

import psycopg
from fastapi.testclient import TestClient

from investment_assistant.api import auth
from investment_assistant.api.app import create_app
from investment_assistant.api.routes import market as market_route
from investment_assistant.api.routes import runs as runs_route
from investment_assistant.api.routes import today as today_route
from investment_assistant.config import AssistantConfig
from investment_assistant.core import tx as core_tx
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts import checkups as facts_checkups
from investment_assistant.facts import repo as facts_repo
from investment_assistant.runtime import settings as runtime_settings
from investment_assistant.runtime.base import RuntimeSpec
from investment_assistant.toolsurface import env as tool_env
from scripts.contracts import common

VOLATILE_KEYS = ("generated_at", "now")
UUID = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}", re.IGNORECASE)
WATCHED = "MSFT"
BACKTESTED = "T0"  # a ticker of the seeded backtest run
CHAT_ID = "00000000-0000-4000-8000-000000000001"


def from_tests(name: str):
    """A module of tests/: the exporter reuses the seeds the Python tests are written against."""
    tests = str(common.ROOT / "tests")
    if tests not in sys.path:
        sys.path.insert(0, tests)
    return import_module(name)


def seed(conn: psycopg.Connection) -> dict[str, int]:
    """The reference account of ``seed_support.seed_c4`` (holdings AAA and CCC with reviews) plus what the other pages
    show: a market run, a watched stock with a signal today and its check-up, a pending plan, two briefs, the runtime
    settings, one chat and a finished backtest run. Returns the ids of the holding AAA and of the pending plan."""
    support = from_tests("seed_support")
    checkup_support = from_tests("checkup_support")
    holdings = support.seed_c4(conn)
    facts_repo.insert_run(
        conn, {**support.run_row("run-market"), "market": from_tests("test_api_market").MARKET}
    )  # inserted last, so it is the run the pages read
    checkup_support.watch(conn, WATCHED, industry="软件", chain_note="办公与云平台", thesis="云业务扩张")
    checkup_support.store(conn, WATCHED, checkup_support.signal_shape())
    checkup_support.store(conn, "SPY", checkup_support.flat())
    cfg = AssistantConfig()
    rows = facts_checkups.build(conn, session=support.SESSION, cutoff_at=support.NOW, cfg=cfg, industry={})
    checkup_repo.insert_checkups(
        conn,
        "run-market",
        [{"ticker": r["ticker"], "role": r["role"], "status": r["status"], "trend": r["trend"], "body": r} for r in rows],
    )
    facts_checkups.record_signals(conn, session=support.SESSION, cutoff_at=support.NOW, cfg=cfg, rows=rows)
    pending = plan_repo.insert_plan(conn, checkup_support.plan_row("NVDA", session=support.SESSION - timedelta(days=1)))
    from_tests("test_api_briefs").seed(conn)
    spec = RuntimeSpec(runtime="fake", provider="example", model="example-model")
    runtime_settings.save(conn, spec, pi_dir=Path(os.devnull))  # the fake runtime never reads the Pi directory
    plan_repo.insert_chat(
        conn,
        {"chat_id": CHAT_ID, "title": "示例对话", "runtime": spec.runtime, "provider": spec.provider, "model": spec.model},
    )
    from_tests("backtest_view_support").seed_run(conn)
    conn.commit()
    return {"holding": holdings["a"]["id"], "pending": pending["id"]}


def targets(ids: dict[str, int]) -> list[tuple[str, dict[str, str], int]]:
    """(path, query, expected status). The two 404 shapes are part of the contract."""
    found: list[tuple[str, dict[str, str]]] = [
        ("/api/today", {}),
        ("/api/briefs", {}),
        ("/api/briefs/latest", {}),
        ("/api/plans", {}),
        (f"/api/plans/{ids['holding']}", {}),
        ("/api/watchlist", {}),
        (f"/api/watchlist/{WATCHED}", {}),
        ("/api/signals/stats", {}),
        ("/api/market", {}),
        ("/api/account", {}),
        ("/api/ledger", {}),
        ("/api/retrospect", {}),
        ("/api/backtest", {}),
        ("/api/backtest/reference", {"kind": "pullback_end", "ticker": BACKTESTED}),
        ("/api/backtest/history", {"ticker": BACKTESTED}),
        ("/api/runs", {}),
        ("/api/settings", {}),
        ("/api/settings/options", {}),
        ("/api/chats", {}),
    ]
    missing: list[tuple[str, dict[str, str]]] = [("/api/plans/999999", {}), ("/api/nope", {})]
    return [(path, query, 200) for path, query in found] + [(path, query, 404) for path, query in missing]


def normalize(value: Any, key: str = "") -> Any:
    """Blank the values that differ between two exports: string timestamps by key name, and UUIDs by shape."""
    if isinstance(value, dict):
        return {name: normalize(item, name) for name, item in value.items()}
    if isinstance(value, list):
        return [normalize(item, key) for item in value]
    if isinstance(value, str):
        if key.endswith("_at") or key in VOLATILE_KEYS:
            return "<ts>"
        if UUID.fullmatch(value):
            return "<uuid>"
    return value


def file_name(method: str, path: str) -> str:
    return f"{method}_{path.removeprefix('/api/').strip('/').replace('/', '_')}.json"


@contextmanager
def isolated_environment() -> Iterator[Path]:
    """An environment with nothing inherited: no database or API credentials, no .env, a default configuration and a
    made-up Pi directory."""
    with tempfile.TemporaryDirectory(prefix="contracts-") as scratch:
        directory = Path(scratch)
        pi_dir = directory / "pi"
        pi_dir.mkdir()
        (pi_dir / "models.json").write_text(
            json.dumps({"providers": {"example": {"models": [{"id": "example-model"}]}}}), encoding="utf-8"
        )
        (directory / "config.json").write_text("{}", encoding="utf-8")
        (directory / "empty.pgpass").touch(mode=0o600)
        environment = {
            "HOME": str(directory),
            "PGPASSFILE": str(directory / "empty.pgpass"),
            "INVESTMENT_ASSISTANT_CONFIG": str(directory / "config.json"),
            "INVESTMENT_ASSISTANT_PI_DIR": str(pi_dir),
            "SEC_USER_AGENT": "contracts contact@example.invalid",
        }
        with patch.dict(os.environ, environment, clear=True), patch("dotenv.load_dotenv", lambda *a, **k: False):
            yield directory


@contextmanager
def frozen_page_clock(moment: datetime) -> Iterator[None]:
    """The page routes read the clock themselves; pin it to the seed's moment so the snapshots do not age."""

    class Clock:
        @staticmethod
        def now(tz: tzinfo | None = None) -> datetime:
            return moment.astimezone(tz) if tz else moment.replace(tzinfo=None)

    modules = (today_route, market_route, runs_route, tool_env)
    patches = [patch.object(module, "datetime", Clock) for module in modules]
    for active in patches:
        active.start()
    try:
        yield
    finally:
        for active in reversed(patches):
            active.stop()


def snapshots(conn: psycopg.Connection) -> dict[str, dict]:
    """File name → snapshot, requested through the real application over ``conn``."""
    ids = seed(conn)

    @contextmanager
    def connection():
        yield conn

    result = {}
    moment = from_tests("seed_support").NOW
    with (
        patch.object(core_tx, "connection", connection),
        patch.object(auth, "AUTH_PASSWORD", ""),
        frozen_page_clock(moment),
        TestClient(create_app()) as client,
    ):
        for path, query, expected in targets(ids):
            response = client.get(path, params=query)
            if response.status_code != expected:
                raise SystemExit(f"GET {path} answered {response.status_code}, expected {expected}: {response.text}")
            result[file_name("GET", path)] = {
                "request": {"method": "GET", "path": path, "query": query},
                "status": response.status_code,
                "body": normalize(response.json()),
            }
    return result


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=common.CONTRACTS / "http")
    args = parser.parse_args(argv)
    url = common.disposable_url()
    with isolated_environment(), common.deny_external_network(), common.temp_schema(url) as (conn, _schema):
        # the migration list and ledger of the v3_db fixture the page tests run on
        conn.execute(
            "CREATE TABLE schema_migrations (filename TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())"
        )
        for name in ("014_us_research.sql", *from_tests("conftest").WORKBENCH_MIGRATIONS):
            conn.execute((common.ROOT / "migrations" / name).read_bytes())
            conn.execute("INSERT INTO schema_migrations (filename) VALUES (%s)", (name,))
        conn.commit()
        result = snapshots(conn)
    args.output.mkdir(parents=True, exist_ok=True)
    for stale in args.output.glob("GET_*.json"):
        stale.unlink()
    for name, snapshot in result.items():
        text = json.dumps(snapshot, ensure_ascii=False, indent=2, sort_keys=True)
        (args.output / name).write_text(text + "\n", encoding="utf-8")
    print(f"exported {len(result)} snapshots to {args.output}")


if __name__ == "__main__":
    main()
