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
from psycopg import sql
from fastapi.testclient import TestClient

from investment_assistant.api import auth
from investment_assistant.api.app import create_app
from investment_assistant.api.routes import market as market_route
from investment_assistant.api.routes import runs as runs_route
from investment_assistant.api.routes import today as today_route
from investment_assistant.config import AssistantConfig
from investment_assistant.core import tx as core_tx
from investment_assistant.data import calendar as data_calendar
from investment_assistant.db import apply_pending_migrations
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts import checkups as facts_checkups
from investment_assistant.facts import repo as facts_repo
from investment_assistant.runtime import settings as runtime_settings
from investment_assistant.runtime.base import RuntimeSpec
from investment_assistant.toolsurface import env as tool_env
from scripts.contracts import common, seed_sql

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
    agent_session = f"chat-{CHAT_ID}-1"
    plan_repo.insert_message(
        conn, {"chat_id": CHAT_ID, "seq": 1, "role": "user", "content": "现在的持仓怎么样？", "status": "ok"}
    )
    plan_repo.insert_message(
        conn,
        {
            "chat_id": CHAT_ID, "seq": 2, "role": "assistant", "content": "持有 AAA 与 CCC，详见账户页。",
            "session": support.SESSION, "agent_session": agent_session, "status": "ok",
            "usage": {"input_tokens": 120, "output_tokens": 40}, "tool_refs": ["call:1"],
        },
    )  # fmt: skip
    facts_repo.insert_tool_call(
        conn,
        {
            "agent_session": agent_session, "mode": "chat", "session": support.SESSION, "seq": 1,
            "tool": "get_account", "args": {}, "result_sha256": "0" * 64, "result": {"equity": "100000.00"},
        },
    )  # fmt: skip
    from_tests("backtest_view_support").seed_run(conn)
    conn.commit()
    return {"holding": holdings["a"]["id"], "pending": pending["id"]}


Target = tuple[str, dict[str, str], int | None, str | None]  # (path, query, expected status or None, label)
LIMIT_SPELLINGS = (
    ("limit_abc", "abc"),
    ("limit_1_5", "1.5"),
    ("limit_5_0", "5.0"),
    ("limit_space_5", " 5"),
    ("limit_plus_5", "+5"),
    ("limit_05", "05"),
    ("limit_empty", ""),
)
WEEK = "2026-11-06"  # the Friday of the seeded session's week


def targets(ids: dict[str, int]) -> list[Target]:
    """Every request that is snapshotted. The first 21 keep their path-derived file names; a request that is the same
    path with other parameters carries a label (``GET_plans__group_pending.json``). The 400 and 404 shapes are part of
    the contract."""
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
    result: list[Target] = [(path, query, 200, None) for path, query in found]
    result += [(path, query, 404, None) for path, query in missing]
    result += [
        # phase 1 parameters (AC-23): the three plan groups, a week of the retrospect, a plan's reference
        ("/api/plans", {"group": "holdings"}, 200, "group_holdings"),
        ("/api/plans", {"group": "pending"}, 200, "group_pending"),
        ("/api/plans", {"group": "ended"}, 200, "group_ended"),
        ("/api/retrospect", {"week": WEEK}, 200, "week"),
        ("/api/backtest/reference", {"plan_id": str(ids["holding"])}, 200, "plan_id"),
        ("/api/backtest/reference", {"plan_id": "999999"}, 404, "plan_id_unknown"),
        ("/api/backtest/reference", {}, 400, "no_params"),
        # the pages of the later phases read these three too
        (f"/api/briefs/{from_tests('seed_support').SESSION.isoformat()}", {}, 200, None),
        (f"/api/chats/{CHAT_ID}", {}, 200, None),
        (f"/api/chats/{CHAT_ID}/calls", {"agent_session": f"chat-{CHAT_ID}-1", "ref": "call:1"}, 200, None),
        # validation errors: every shape the Go services must reproduce
        ("/api/plans", {"group": "bogus"}, 400, "group_invalid"),
        ("/api/plans", {"limit": "0"}, 400, "limit_zero"),
        ("/api/plans", {"limit": "101"}, 400, "limit_over"),
        ("/api/plans", {"limit": "abc"}, 400, "limit_abc"),
        ("/api/plans/abc", {}, 400, None),
        ("/api/retrospect", {"week": "20261106"}, 400, "week_compact"),
        ("/api/retrospect", {"week": "abc"}, 400, "week_invalid"),
        ("/api/retrospect", {"limit": "0"}, 400, "limit_zero"),
        ("/api/backtest/history", {}, 400, "ticker_missing"),
        ("/api/watchlist/NOPE", {}, 404, None),
        ("/api/runs", {"limit": "0"}, 400, "limit_zero"),
        ("/api/ledger", {"limit": "0"}, 400, "limit_zero"),
        ("/api/ledger", {"limit": "101"}, 400, "limit_over"),
    ]
    # which strings count as an integer (FastAPI's int parsing): the result for each is Python's own
    for label, text in LIMIT_SPELLINGS:
        result.append(("/api/ledger", {"limit": text}, None, label))
    return result


def normalize(value: Any, key: str = "") -> Any:
    """Blank the values that differ between two exports: string timestamps by key name, and UUIDs by shape."""
    if isinstance(value, dict):
        return {name: normalize(item, name) for name, item in value.items()}
    if isinstance(value, list):
        return [normalize(item, key) for item in value]
    if isinstance(value, str):
        if key == "error" and value.startswith("invalid request:"):
            # FastAPI's text goes on, after a blank line, with the Python source file and line of the route: that
            # path belongs to this checkout, so the snapshot (and the Go services) stop before it.
            return value.partition("\n\n")[0]
        if key.endswith("_at") or key in VOLATILE_KEYS:
            return "<ts>"
        if UUID.fullmatch(value):
            return "<uuid>"
    return value


def file_name(method: str, path: str, label: str | None = None) -> str:
    stem = f"{method}_{path.removeprefix('/api/').strip('/').replace('/', '_')}"
    return f"{stem}.json" if label is None else f"{stem}__{label}.json"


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

    modules = (today_route, market_route, runs_route, tool_env, data_calendar)
    patches = [patch.object(module, "datetime", Clock) for module in modules]
    for active in patches:
        active.start()
    try:
        yield
    finally:
        for active in reversed(patches):
            active.stop()


def collect(conn: psycopg.Connection, requests: list[Target], *, mask: bool = True) -> dict[str, dict]:
    """File name → snapshot, requested through the real application over ``conn``. ``mask`` replaces the values that
    differ from one run to the next."""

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
        for path, query, expected, label in requests:
            response = client.get(path, params=query)
            if expected is not None and response.status_code != expected:
                raise SystemExit(
                    f"GET {path} {query} answered {response.status_code}, expected {expected}: {response.text}"
                )
            result[file_name("GET", path, label)] = {
                "request": {"method": "GET", "path": path, "query": query},
                "status": response.status_code,
                "body": normalize(response.json()) if mask else response.json(),
            }
    return result


def empty_targets() -> list[Target]:
    """The interfaces of phase 1 asked of a database that has the schema and no rows at all (AC-19)."""
    return [
        (path, query, None, None)
        for path, query in (
            ("/api/today", {}),
            ("/api/plans", {}),
            ("/api/plans/1", {}),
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
        )
    ]


def migrate_everything(conn: psycopg.Connection) -> None:
    """Every ``migrations/*.sql`` in the current schema, as ``ia migrate`` leaves a real database."""
    apply_pending_migrations(conn, common.ROOT / "migrations")


def steady_clock(conn: psycopg.Connection) -> None:
    """Turn every ``DEFAULT clock_timestamp()`` of the current schema into ``statement_timestamp()``.

    Two such columns of one INSERT (``created_at``, ``updated_at``) read the same microsecond only most of the time, and
    ``seed_sql`` numbers the distinct values, so ``seed.sql`` differed from one export to the next."""
    columns = conn.execute(
        "SELECT c.relname, a.attname FROM pg_attrdef d JOIN pg_class c ON c.oid = d.adrelid"
        " JOIN pg_attribute a ON a.attrelid = d.adrelid AND a.attnum = d.adnum"
        " WHERE c.relnamespace = current_schema()::regnamespace"
        " AND pg_get_expr(d.adbin, d.adrelid) = 'clock_timestamp()'"
    ).fetchall()
    for table, column in columns:
        conn.execute(
            sql.SQL("ALTER TABLE {} ALTER COLUMN {} SET DEFAULT statement_timestamp()").format(
                sql.Identifier(table), sql.Identifier(column)
            )
        )


def build(url: str) -> tuple[dict[str, dict], dict[str, dict], str]:
    """(snapshots, empty-database snapshots, seed.sql). The snapshots are taken twice, over the database the seed
    functions fill and over one rebuilt from the generated seed.sql on top of every migration; they must be equal."""
    moment = from_tests("seed_support").NOW
    with common.temp_schema(url) as (conn, _schema):
        # the migration list and ledger of the v3_db fixture the page tests run on
        conn.execute(
            "CREATE TABLE schema_migrations (filename TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())"
        )
        for name in ("014_us_research.sql", *from_tests("conftest").WORKBENCH_MIGRATIONS):
            conn.execute((common.ROOT / "migrations" / name).read_bytes())
            conn.execute("INSERT INTO schema_migrations (filename) VALUES (%s)", (name,))
        steady_clock(conn)
        conn.commit()
        ids = seed(conn)
        requests = targets(ids)
        seed_text = seed_sql.dump(conn, moment)
        direct = collect(conn, requests)
    with common.temp_schema(url) as (conn, _schema):
        migrate_everything(conn)
        conn.execute(seed_text)
        conn.commit()
        rebuilt = collect(conn, requests)
    if rebuilt != direct:
        differing = sorted(name for name in direct if direct[name] != rebuilt.get(name))
        raise SystemExit(f"seed.sql does not reproduce the snapshots; differing: {', '.join(differing)}")
    with common.temp_schema(url) as (conn, _schema):
        migrate_everything(conn)
        empty = collect(conn, empty_targets())
    return direct, empty, seed_text


def write(output: Path, snapshots: dict[str, dict], empty: dict[str, dict], seed_text: str) -> None:
    output.mkdir(parents=True, exist_ok=True)
    (output / "empty").mkdir(exist_ok=True)
    for directory in (output, output / "empty"):
        for stale in directory.glob("GET_*.json"):
            stale.unlink()
    for directory, files in ((output, snapshots), (output / "empty", empty)):
        for name, snapshot in files.items():
            text = json.dumps(snapshot, ensure_ascii=False, indent=2, sort_keys=True)
            (directory / name).write_text(text + "\n", encoding="utf-8")
    (output / "seed.sql").write_text(seed_text, encoding="utf-8")


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=common.CONTRACTS / "http")
    args = parser.parse_args(argv)
    url = common.disposable_url()
    with isolated_environment(), common.deny_external_network():
        snapshots, empty, seed_text = build(url)
    write(args.output, snapshots, empty, seed_text)
    print(f"exported {len(snapshots)} snapshots and {len(empty)} empty-database snapshots to {args.output}")


if __name__ == "__main__":
    main()
