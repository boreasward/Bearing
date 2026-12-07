"""The write interfaces of the page service, Python against Go, over contracts/writes/sequence.json.

Run from the repository root with INVESTMENT_ASSISTANT_TEST_DATABASE_URL naming a disposable database on localhost:55433:

    python -m scripts.contracts.write_parity export    # Python's answers and table changes → contracts/writes/expected.json
    python -m scripts.contracts.write_parity compare   # Python and a built `portfolio` process, each on its own database

``export`` works in a throwaway schema; the Go test TestWriteSequenceMatchesPython replays the sequence against the
file. ``compare`` creates the databases p12_parity_py and p12_parity_go on the same cluster, drops them when it ends and
exits non-zero on any difference. Rows are compared as PostgreSQL's own JSON text, without the serial ``id`` and the
columns filled from the database clock.
"""

from __future__ import annotations

import argparse
import json
import os
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
from collections.abc import Callable, Iterator
from contextlib import contextmanager
from pathlib import Path
from typing import Any
from unittest.mock import patch

import psycopg
from fastapi.testclient import TestClient
from psycopg import sql
from psycopg.conninfo import conninfo_to_dict

from investment_assistant.api import auth
from investment_assistant.api.app import create_app
from investment_assistant.core import tx as core_tx
from scripts.contracts import common, export_http

SEQUENCE = common.CONTRACTS / "writes" / "sequence.json"
EXPECTED = common.CONTRACTS / "writes" / "expected.json"
SEED = common.CONTRACTS / "http" / "seed.sql"
TABLES = ("v3_trades", "v3_cash_flows", "v3_equity", "v3_voids", "v3_plans", "v3_plan_events")
CLOCK_COLUMNS = ("created_at", "updated_at")
DATABASES = ("p12_parity_py", "p12_parity_go")
PORTFOLIO_ADDR = "127.0.0.1:8793"
RESEARCH_ADDR = "127.0.0.1:8792"  # no step of the sequence reads it

Send = Callable[[str, dict], tuple[int, Any]]


def sequence() -> dict:
    return json.loads(SEQUENCE.read_text(encoding="utf-8"))


def prepare(conn: psycopg.Connection) -> None:
    """Every migration, the seed of the snapshots and the rows the sequence adds before its first step."""
    export_http.migrate_everything(conn)
    conn.execute(SEED.read_text(encoding="utf-8"))
    for statement in sequence()["setup_sql"]:
        conn.execute(statement)
    conn.commit()


def dump(conn: psycopg.Connection) -> dict[str, list[str]]:
    """Table → its rows in id order, each as the text of its JSON without the id and the clock columns."""
    conn.rollback()
    conn.execute("SET LOCAL TIME ZONE 'UTC'")
    found = {}
    for table in TABLES:
        rows = conn.execute(
            sql.SQL("SELECT (to_jsonb(t) - %s::text[])::text FROM {} t ORDER BY t.id").format(sql.Identifier(table)),
            (["id", *CLOCK_COLUMNS],),
        ).fetchall()
        found[table] = [row[0] for row in rows]
    conn.rollback()
    return found


def run(conn: psycopg.Connection, send: Send) -> list[dict]:
    """Send every step and record its status, its answer and the tables it changed (read through ``conn``). A step that
    is refused, is only a preview or replays a request must change nothing."""
    before = dump(conn)
    results = []
    for step in sequence()["steps"]:
        status, body = send(step["path"], step["body"])
        after = dump(conn)
        changed = {table: rows for table, rows in after.items() if rows != before[table]}
        if status != step["expect_status"]:
            raise SystemExit(f"{step['name']}: answered {status}, expected {step['expect_status']}: {body}")
        if changed and (status != 200 or step.get("kind") in ("preview", "replay")):
            raise SystemExit(f"{step['name']}: changed {sorted(changed)} but must not write")
        results.append({"name": step["name"], "status": status, "body": export_http.normalize(body), "changed": changed})
        before = after
    return results


@contextmanager
def python_service(conn: psycopg.Connection) -> Iterator[Send]:
    """The Python application over ``conn``, with the page clock at the seed's moment."""

    @contextmanager
    def connection():
        yield conn

    with (
        patch.object(core_tx, "connection", connection),
        patch.object(auth, "AUTH_PASSWORD", ""),
        export_http.frozen_page_clock(export_http.from_tests("seed_support").NOW),
        TestClient(create_app()) as client,
    ):

        def send(path: str, body: dict) -> tuple[int, Any]:
            response = client.post(path, json=body)
            return response.status_code, response.json()

        yield send


def export(url: str) -> dict:
    with export_http.isolated_environment(), common.deny_external_network(), common.temp_schema(url) as (conn, _name):
        prepare(conn)
        with python_service(conn) as send:
            return {"steps": run(conn, send)}


def write_expected(path: Path, expected: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(expected, ensure_ascii=False, indent=1) + "\n", encoding="utf-8")


def database_url(base: str, name: str) -> str:
    """The URL of another database on the cluster ``base`` points at."""
    options = conninfo_to_dict(common.require_disposable(base))
    user = f"{options['user']}@" if options.get("user") else ""
    return common.require_disposable(f"postgresql://{user}{options['host']}:{options['port']}/{name}")


@contextmanager
def fresh_databases(base: str) -> Iterator[list[str]]:
    """Create the two comparison databases; drop the ones created here on the way out. An existing one is left alone."""
    created: list[str] = []
    with psycopg.connect(common.require_disposable(base), autocommit=True) as admin:
        try:
            for name in DATABASES:
                if admin.execute("SELECT 1 FROM pg_database WHERE datname = %s", (name,)).fetchone():
                    raise SystemExit(f"database {name} already exists; drop it before comparing")
                admin.execute(sql.SQL("CREATE DATABASE {}").format(sql.Identifier(name)))
                created.append(name)
            yield [database_url(base, name) for name in created]
        finally:
            for name in created:
                admin.execute(sql.SQL("DROP DATABASE {} WITH (FORCE)").format(sql.Identifier(name)))


def build_portfolio() -> Path:
    binary = common.ROOT / ".local" / "bin" / "portfolio"
    binary.parent.mkdir(parents=True, exist_ok=True)
    subprocess.run(["go", "build", "-o", str(binary), "./cmd/portfolio"], cwd=common.ROOT / "backend", check=True)
    return binary


def _listening(address: str) -> bool:
    host, port = address.split(":")
    with socket.socket() as probe:
        return probe.connect_ex((host, int(port))) == 0


@contextmanager
def go_service(binary: Path, url: str) -> Iterator[Send]:
    """A ``portfolio`` process on the database ``url``, with nothing else of this environment and a default config."""
    if _listening(PORTFOLIO_ADDR):
        raise SystemExit(f"{PORTFOLIO_ADDR} is in use; stop what listens there first")
    with tempfile.TemporaryDirectory(dir=binary.parent) as scratch:
        config = Path(scratch) / "config.json"
        config.write_text("{}", encoding="utf-8")
        environment = {
            "HOME": scratch,
            "GIN_MODE": "release",
            common.REAL_URL_ENV: common.require_disposable(url),
            "IA_PORTFOLIO_ADDR": PORTFOLIO_ADDR,
            "IA_RESEARCH_ADDR": RESEARCH_ADDR,
            "INVESTMENT_ASSISTANT_CONFIG": str(config),
        }
        process = subprocess.Popen([str(binary)], cwd=common.ROOT, env=environment)
        try:
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
            deadline = time.monotonic() + 20
            while not _listening(PORTFOLIO_ADDR):
                if process.poll() is not None or time.monotonic() > deadline:
                    raise SystemExit("the portfolio process did not start listening")
                time.sleep(0.1)

            def send(path: str, body: dict) -> tuple[int, Any]:
                request = urllib.request.Request(
                    f"http://{PORTFOLIO_ADDR}{path}", data=json.dumps(body).encode(),
                    headers={"Content-Type": "application/json"},
                )  # fmt: skip
                try:
                    with opener.open(request, timeout=30) as response:
                        return response.status, json.loads(response.read())
                except urllib.error.HTTPError as refused:
                    return refused.code, json.loads(refused.read())

            yield send
        finally:
            process.terminate()
            process.wait(timeout=10)


def differences(python: list[dict], go: list[dict]) -> list[str]:
    """One line per step and part that differs."""
    found = []
    for want, got in zip(python, go, strict=True):
        for part in ("status", "body"):
            if want[part] != got[part]:
                found.append(f"{want['name']} {part}: python {json.dumps(want[part], ensure_ascii=False)} "
                             f"go {json.dumps(got[part], ensure_ascii=False)}")  # fmt: skip
        for table in TABLES:
            expected, actual = want["changed"].get(table), got["changed"].get(table)
            if expected != actual:
                found.append(f"{want['name']} {table}: python {expected} go {actual}")
    return found


def compare(url: str) -> tuple[list[str], dict[str, int], int]:
    """(differences, rows per table at the end, number of steps)."""
    binary = build_portfolio()
    with fresh_databases(url) as (python_url, go_url):
        with export_http.isolated_environment(), common.deny_external_network(), psycopg.connect(python_url) as conn:
            prepare(conn)
            with python_service(conn) as send:
                python = run(conn, send)
            python_tables = dump(conn)
        with psycopg.connect(go_url) as conn:
            with export_http.isolated_environment():
                prepare(conn)
            with go_service(binary, go_url) as send:
                go = run(conn, send)
            go_tables = dump(conn)
    found = differences(python, go)
    found += [f"final {table}: differs" for table in TABLES if python_tables[table] != go_tables[table]]
    return found, {table: len(rows) for table, rows in python_tables.items()}, len(python)


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("command", choices=("export", "compare"))
    parser.add_argument("--output", type=Path, default=EXPECTED)
    args = parser.parse_args(argv)
    os.environ.pop("GIN_MODE", None)
    url = common.disposable_url()
    if args.command == "export":
        expected = export(url)
        write_expected(args.output, expected)
        print(f"exported {len(expected['steps'])} steps to {args.output}")
        return
    found, rows, steps = compare(url)
    for table, count in rows.items():
        state = "differs" if any(f" {table}:" in line for line in found) else "same"
        print(f"{table}: {count} rows, {state}")
    for line in found:
        print(line)
    print(f"{steps} steps, {len(found)} differences")
    if found:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
