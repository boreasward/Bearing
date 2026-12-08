"""Snapshot the interfaces of the Python service over one fixed seed, as the answer the Go services and the React
tests are compared with: the GET interfaces, and the writes of the chat and settings pages (POST /api/chats*,
PUT /api/settings) with the rows each leaves behind.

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
from contextlib import contextmanager, nullcontext
from dataclasses import dataclass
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
from investment_assistant.runtime import lock as runtime_lock
from investment_assistant.runtime import settings as runtime_settings
from investment_assistant.runtime.base import RuntimeSpec
from investment_assistant.toolsurface import env as tool_env
from scripts.contracts import common, fake_runtime, seed_sql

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
    result += agent_targets()
    # which strings count as an integer (FastAPI's int parsing): the result for each is Python's own
    for label, text in LIMIT_SPELLINGS:
        result.append(("/api/ledger", {"limit": text}, None, label))
    return result


def agent_targets() -> list[Target]:
    """The edges of the briefs and chats pages: limits, session dates and the reference of a tool call."""
    chat = f"/api/chats/{CHAT_ID}"
    own = f"chat-{CHAT_ID}-1"
    other = "chat-00000000-0000-4000-8000-000000000099-1"

    def call(ref: str, status: int, label: str, session: str = own) -> Target:
        return (f"{chat}/calls", {"agent_session": session, "ref": ref}, status, label)

    found: list[Target] = []
    for path in ("/api/briefs", "/api/chats"):
        found += [
            (path, {"limit": "0"}, 400, "limit_zero"),
            (path, {"limit": "101"}, 400, "limit_over"),
            (path, {"limit": "abc"}, 400, "limit_abc"),
            (path, {"limit": "1"}, 200, "limit_one"),
        ]
    found += [
        ("/api/briefs/2026-11-03", {}, 200, None),
        ("/api/briefs/2026-01-02", {}, 404, None),
        ("/api/briefs/2026-13-01", {}, 400, None),
        ("/api/briefs/2026-02-30", {}, 400, None),
        ("/api/briefs/20261104", {}, 400, None),
        ("/api/briefs/abc", {}, 400, None),
        ("/api/chats/00000000-0000-4000-8000-000000000099", {}, 404, None),
        call("call:001", 200, "ref_leading_zeros"),
        call("call:2", 404, "ref_unknown"),
        call("call:x", 404, "ref_not_a_number"),
        call("call:\uff11", 404, "ref_fullwidth"),
        call("call:99999999999999999999", 404, "ref_huge"),
        call("call:2147483648", 404, "ref_over_int4"),  # v3_tool_calls.seq is int4
        call("call:9223372036854775807", 404, "ref_bigint_max"),
        call("call:1", 404, "other_chat", other),
        (f"{chat}/calls", {}, 400, "no_params"),
    ]
    return found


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
    """An environment with nothing inherited: no database or API credentials, no .env, a default configuration, a
    made-up Pi directory and launcher (it knows no login) and a runtime directory of its own."""
    with tempfile.TemporaryDirectory(prefix="contracts-") as scratch:
        directory = Path(scratch)
        pi_dir = directory / "pi"
        pi_dir.mkdir()
        (pi_dir / "models.json").write_text(
            json.dumps({"providers": {"example": {"models": [{"id": "example-model"}]}}}), encoding="utf-8"
        )
        (directory / "config.json").write_text("{}", encoding="utf-8")
        (directory / "empty.pgpass").touch(mode=0o600)
        launcher = directory / "pi-bin"
        launcher.write_text("""#!/bin/sh\necho '{"status": "missing"}'\n""", encoding="utf-8")
        launcher.chmod(0o700)
        environment = {
            "HOME": str(directory),
            "PGPASSFILE": str(directory / "empty.pgpass"),
            "INVESTMENT_ASSISTANT_CONFIG": str(directory / "config.json"),
            "INVESTMENT_ASSISTANT_PI_DIR": str(pi_dir),
            "INVESTMENT_ASSISTANT_PI_BIN": str(launcher),
            "INVESTMENT_ASSISTANT_RUNTIME_BASE": str(directory / "runtime"),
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
            # the agent service (phase 4)
            ("/api/briefs", {}),
            ("/api/briefs/latest", {}),
            ("/api/chats", {}),
            (f"/api/chats/{CHAT_ID}", {}),
            ("/api/settings", {}),
        )
    ]


HEX_ID = re.compile(r"[0-9a-f]{32}")
CHAT_SESSION = re.compile(r"chat-[0-9a-f]{32}-(\d+)")
MISSING_CHAT = "00000000-0000-4000-8000-000000000099"
# table → (its compared columns, the order, only the rows the request added)
ROWS: dict[str, tuple[str, str, bool]] = {
    "v3_settings": ("key, value", "key", False),
    "v3_chats": ("chat_id, title, runtime, provider, model, read_only", "id", False),
    "v3_chat_messages": (
        "chat_id, seq, role, content, session, agent_session, status, error, usage, tool_refs", "id", True,
    ),
    "v3_tool_calls": (
        "agent_session, mode, session, seq, tool, args, result, result_sha256, error, truncated", "id", True,
    ),
}  # fmt: skip


@dataclass(frozen=True)
class Write:
    """One snapshotted write: its request, the database it meets (``setup`` over the seed), what holds the runtime
    lock, the script of the runtime and the tables recorded afterwards."""

    method: str
    path: str
    status: int
    label: str | None = None
    body: Any = None  # a JSON body; None sends no body
    raw: str | None = None  # a body that is not JSON
    setup: tuple[str, ...] = ()
    lock: str | None = None
    script: str | None = None
    cancel_after_text: bool = False
    tables: tuple[str, ...] = ()


WRITE_SETUPS = common.CONTRACTS / "agent" / "write_setups.json"


def write_targets() -> list[Write]:
    chat = f"/api/chats/{CHAT_ID}"
    messages = f"{chat}/messages"
    chats = ("v3_chats",)
    settings = ("v3_settings", "v3_chats")
    turn = ("v3_chat_messages", "v3_tool_calls", "v3_chats")
    # statements that put a throwaway database into a state its append-only tables only reach by being changed live in a
    # data file, like the setup_sql of the write sequences: the guard over the SQL of scripts/ is about production writes
    found = json.loads(WRITE_SETUPS.read_text(encoding="utf-8"))
    setups = {name: tuple(statements) for name, statements in found.items()}
    hello = {"text": "现在的持仓怎么样？"}
    long_question = {"text": "  帮我看看现在的持仓和今天的市场环境，顺便说一下 MSFT 的体检结果，谢谢。  "}

    def choose(runtime: str, provider: str, model: str) -> dict:
        return {"runtime": runtime, "provider": provider, "model": model}

    def send(label: str, status: int, **given) -> Write:
        given.setdefault("body", hello)
        return Write("POST", given.pop("path", messages), status, label, tables=turn, **given)

    return [
        Write("POST", "/api/chats", 200, tables=chats),
        Write("POST", "/api/chats", 200, "empty_object", body={}, tables=chats),
        Write("POST", "/api/chats", 400, "not_json", raw="{oops", tables=chats),
        # only no bytes at all is a missing body; a byte order mark is dropped; the position is that of json.loads
        Write("POST", "/api/chats", 400, "blank", raw=" ", tables=chats),
        Write("POST", "/api/chats", 400, "truncated", raw="[1,", tables=chats),
        Write("POST", "/api/chats", 200, "byte_order_mark", raw="\ufeff{}", tables=chats),
        Write("POST", "/api/chats", 400, "no_settings", setup=("DELETE FROM v3_settings",), tables=chats),
        Write("PUT", "/api/settings", 200, body=choose("fake", "example", "other-model"), tables=settings),
        Write("PUT", "/api/settings", 200, "switch_to_pi", body=choose("pi", "example", "example-model"), tables=settings),
        Write("PUT", "/api/settings", 400, "missing_all", body={}, tables=settings),
        Write("PUT", "/api/settings", 400, "missing_some", body=choose("fake", "  ", ""), tables=settings),
        Write("PUT", "/api/settings", 400, "unknown_runtime", body=choose("gpt", "example", "m"), tables=settings),
        Write("PUT", "/api/settings", 400, "pi_unavailable", body=choose("pi", "missing", "m"), tables=settings),
        Write("PUT", "/api/settings", 400, "not_json", raw="not json", tables=settings),
        Write("PUT", "/api/settings", 400, "blank", raw="\n", tables=settings),
        Write("PUT", "/api/settings", 400, "truncated", raw='{"a"', tables=settings),
        Write("PUT", "/api/settings", 400, "byte_order_mark", raw="\ufeff{}", tables=settings),
        # half a surrogate pair is a character UTF-8 cannot carry: refused where it would be written
        Write("PUT", "/api/settings", 400, "lone_surrogate",
              raw='{"runtime": "fake", "provider": "x\\ud800", "model": "m"}', tables=settings),
        Write("POST", f"{chat}/cancel", 200),
        Write("POST", f"/api/chats/{MISSING_CHAT}/cancel", 200),
        send("ok", 200, script="chat_tools"),
        send(
            "first_turn", 200, script="chat_tools", body=long_question,
            setup=setups["first_turn"],
        ),
        send("cancelled", 200, script="chat_cancel", cancel_after_text=True),
        send("no_chat", 404, path=f"/api/chats/{MISSING_CHAT}/messages"),
        send("chat_read_only", 409, setup=("UPDATE v3_chats SET read_only = TRUE",)),
        send("no_run", 404, setup=setups["no_run"]),
        send("text_missing", 400, body={}),
        send("text_blank", 400, body={"text": "  \n "}),
        send("brief_running", 409, lock="brief"),
        send("chat_running", 409, lock="chat"),
        send("not_json", 400, body=None, raw="text=hi"),
        send("blank", 400, body=None, raw=" "),
        send("truncated", 400, body=None, raw='"abc'),
        send("byte_order_mark", 400, body=None, raw="\ufeff{}"),
        send("lone_surrogate", 200, body=None, raw='{"text": "x\\ud800"}', script="chat_tools"),
        send("nul", 200, body=None, raw='{"text": "x\\u0000y"}', script="chat_tools"),
    ]  # fmt: skip


def mask_write(value: Any, key: str = "") -> Any:
    """``normalize`` plus what only a write makes anew: chat ids, their agent sessions and elapsed time."""
    if isinstance(value, dict):
        return {name: mask_write(item, name) for name, item in value.items()}
    if isinstance(value, list):
        return [mask_write(item, key) for item in value]
    if key == "elapsed_seconds" and value is not None:
        return "<elapsed>"
    if isinstance(value, str):
        if HEX_ID.fullmatch(value):
            return "<id>"
        if CHAT_SESSION.fullmatch(value):
            return CHAT_SESSION.sub(r"chat-<id>-\1", value)
    return normalize(value, key)


class _CancelAfterText:
    """The user presses stop once the first text has arrived."""

    name = "fake"

    def __init__(self, inner) -> None:
        self.inner = inner

    def run(self, **arguments):
        for event in self.inner.run(**arguments):
            yield event
            if event.kind == "text":
                arguments["cancel"].set()


def _rows(conn: psycopg.Connection, table: str, after_id: int) -> list[dict]:
    columns, order, added_only = ROWS[table]
    where = f"WHERE id > {after_id}" if added_only else ""
    query = f"SELECT to_jsonb(t) FROM (SELECT {columns} FROM {table} {where} ORDER BY {order}) t"
    return [row[0] for row in conn.execute(query).fetchall()]  # type: ignore[arg-type] - the parts are constants


def _last_id(conn: psycopg.Connection, table: str) -> int:
    if not ROWS[table][2]:
        return 0
    return conn.execute(sql.SQL("SELECT COALESCE(max(id), 0) FROM {}").format(sql.Identifier(table))).fetchone()[0]


def _events(stream: str) -> list[dict]:
    found = []
    for frame in stream.split("\n\n"):
        if frame:
            name, data = frame.split("\n", 1)
            found.append({"event": name.removeprefix("event: "), "data": json.loads(data.removeprefix("data: "))})
    return found


def perform(conn: psycopg.Connection, write: Write) -> dict:
    """The snapshot of one write sent to the application over ``conn`` (a freshly seeded database)."""

    @contextmanager
    def connection():
        yield conn

    conn.execute("SET TIME ZONE 'UTC'")
    for statement in write.setup:
        conn.execute(statement)  # type: ignore[arg-type]
    last = {table: _last_id(conn, table) for table in write.tables}
    conn.commit()
    runtime = None
    if write.script is not None:
        path = fake_runtime.SCRIPTS / f"{write.script}.json"
        runtime = fake_runtime.ScriptedRuntime(path, delay=0)
        if write.cancel_after_text:
            runtime = _CancelAfterText(runtime)
    request: dict[str, Any] = {"method": write.method, "path": write.path, "query": {}}
    content = write.raw
    if write.raw is not None:
        request["raw"] = write.raw
    elif write.body is not None:
        request["body"] = write.body
        content = json.dumps(write.body, ensure_ascii=False)
    with (
        patch.object(core_tx, "connection", connection),
        patch.object(auth, "AUTH_PASSWORD", ""),
        frozen_page_clock(from_tests("seed_support").NOW),
        fake_runtime.injected(runtime) if runtime is not None else nullcontext(),
        runtime_lock.acquire(write.lock) if write.lock is not None else nullcontext(),
        TestClient(create_app()) as client,
    ):
        headers = {} if content is None else {"Content-Type": "application/json"}
        response = client.request(write.method, write.path, content=content, headers=headers)
    if response.status_code != write.status:
        raise SystemExit(
            f"{write.method} {write.path} ({write.label}) answered {response.status_code}, "
            f"expected {write.status}: {response.text}"
        )
    snapshot: dict[str, Any] = {"request": request, "status": response.status_code}
    if write.setup:
        snapshot["setup"] = list(write.setup)
    if write.lock is not None:
        snapshot["lock"] = write.lock
    if write.script is not None:
        snapshot["script"] = write.script
    if write.cancel_after_text:
        snapshot["cancel_after_text"] = True
    if response.headers["content-type"].startswith("text/event-stream"):
        snapshot["events"] = mask_write(_events(response.text))
    else:
        snapshot["body"] = mask_write(response.json())
    if write.tables:
        snapshot["rows"] = {table: mask_write(_rows(conn, table, last[table])) for table in write.tables}
    return snapshot


def collect_writes(url: str, seed_text: str) -> dict[str, dict]:
    """File name → snapshot of every write, each on its own database rebuilt from seed.sql."""
    result = {}
    for write in write_targets():
        with common.temp_schema(url) as (conn, _schema):
            migrate_everything(conn)
            conn.execute(seed_text)
            conn.commit()
            result[file_name(write.method, write.path, write.label)] = perform(conn, write)
    return result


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
    return {**direct, **collect_writes(url, seed_text)}, empty, seed_text


def write(output: Path, snapshots: dict[str, dict], empty: dict[str, dict], seed_text: str) -> None:
    output.mkdir(parents=True, exist_ok=True)
    (output / "empty").mkdir(exist_ok=True)
    for directory in (output, output / "empty"):
        for method in ("GET", "POST", "PUT"):
            for stale in directory.glob(f"{method}_*.json"):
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
