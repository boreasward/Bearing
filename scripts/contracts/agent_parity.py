"""The agent flows end to end, Python against Go, with the same fake scripts over the same seed.

Run from the repository root with INVESTMENT_ASSISTANT_TEST_DATABASE_URL naming a disposable database on localhost:55433:

    python -m scripts.contracts.agent_parity chat     # settings, new chat, a reading turn, a writing turn, a cancelled one
    python -m scripts.contracts.agent_parity brief    # one brief session
    python -m scripts.contracts.agent_parity pages    # the chat panel of web/ against frontend/ (both built), in Chrome

Each creates the databases p4_parity_py and p4_parity_go with contracts/mcp/seed.sql, drops them when it ends and exits
non-zero on any difference. ``chat`` runs the Python page service on 127.0.0.1:8798 (with the scripted runtime injected,
no source changed) and the built Go services behind their gateway on 8790–8794; ``brief`` calls Python's
``run_brief_session`` and ``agent brief run``. Nothing starts Pi: the Pi directory and launcher are made up.

Compared are the answers, the event sequences and every v3_ table, without serial ids; instants made during the run,
elapsed times and random chat ids are masked. A tool result's hash is left out only when the result holds such an
instant (the summary counts these).
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from collections.abc import Iterator
from contextlib import contextmanager
from datetime import date, datetime, timedelta, timezone
from pathlib import Path
from typing import Any

import psycopg
from psycopg import sql

from scripts.contracts import common, export_http, fake_runtime, write_parity

SEED = common.CONTRACTS / "mcp" / "seed.sql"
DATABASES = ("p4_parity_py", "p4_parity_go")
PYTHON_ADDR = "127.0.0.1:8798"
GO_ADDRS = {"gateway": "127.0.0.1:8790", "research": "127.0.0.1:8792", "portfolio": "127.0.0.1:8793",
            "agent": "127.0.0.1:8794"}  # fmt: skip
MARKETDATA_ADDR = "127.0.0.1:8791"  # only the pages need it (the top bar)
SESSION = date(2026, 11, 4)  # the latest run of the seed
SETTINGS = {"runtime": "fake", "provider": "example", "model": "example-model"}
CHAT_ID = re.compile(r"(?<![0-9a-f])[0-9a-f]{32}(?![0-9a-f])")
INSTANT = re.compile(r"\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}")
MISSING = "(nothing)"
UNCOMPARABLE = "<sha of a result holding this run's instants>"


# ---- masking and comparing -----------------------------------------------------------------------------------------


def mask(value: Any, since: datetime, key: str = "") -> Any:
    """``value`` without what this run made anew: instants not before ``since``, elapsed times and chat ids."""
    if isinstance(value, dict):
        masked = {name: mask(item, since, name) for name, item in value.items()}
        # the hash of a result that holds an instant of this run cannot agree; the masked results are still compared
        if "result_sha256" in value and masked.get("result") != value.get("result"):
            masked["result_sha256"] = UNCOMPARABLE
        return masked
    if isinstance(value, list):
        return [mask(item, since, key) for item in value]
    if key == "elapsed_seconds" and value is not None:
        return "<elapsed>"
    if not isinstance(value, str):
        return value
    if INSTANT.match(value):
        try:
            moment = datetime.fromisoformat(value)
        except ValueError:
            return value
        return "<ts>" if (moment if moment.tzinfo else moment.replace(tzinfo=timezone.utc)) >= since else value
    return CHAT_ID.sub("<id>", value)


def differences(python: dict[str, Any], go: dict[str, Any]) -> list[str]:
    """One line per part, or per element of a list part, that differs."""

    def text(value: Any) -> str:
        return value if value == MISSING else json.dumps(value, ensure_ascii=False, sort_keys=True)

    found = []
    for part in dict.fromkeys([*python, *go]):
        want, got = python.get(part, MISSING), go.get(part, MISSING)
        if want == got:
            continue
        if isinstance(want, list) and isinstance(got, list):
            for index in range(max(len(want), len(got))):
                left = want[index] if index < len(want) else MISSING
                right = got[index] if index < len(got) else MISSING
                if left != right:
                    found.append(f"{part}[{index}]: python {text(left)} go {text(right)}")
        else:
            found.append(f"{part}: python {text(want)} go {text(got)}")
    return found


def dump(url: str) -> dict[str, list[dict]]:
    """Every v3_ table → its rows without the serial id, numbers as PostgreSQL writes them."""
    with psycopg.connect(common.require_disposable(url)) as conn:
        conn.execute("SET TIME ZONE 'UTC'")
        tables = [row[0] for row in conn.execute(
            "SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' "
            "AND table_name LIKE 'v3\\_%' ORDER BY table_name").fetchall()]  # fmt: skip
        found = {}
        for table in tables:
            columns = {row[0] for row in conn.execute(
                "SELECT column_name FROM information_schema.columns WHERE table_schema = 'public' AND table_name = %s",
                (table,)).fetchall()}  # fmt: skip
            order = sql.SQL("t.id") if "id" in columns else sql.SQL("to_jsonb(t)::text")
            query = sql.SQL("SELECT (to_jsonb(t) - 'id')::text FROM {} t ORDER BY {}").format(sql.Identifier(table), order)
            found[table] = [json.loads(row[0], parse_float=str) for row in conn.execute(query).fetchall()]
        return found


# ---- the two sides -------------------------------------------------------------------------------------------------


class PointedRuntime:
    """The scripted runtime of whatever script the file ``pointer`` holds when a turn starts."""

    name = "fake"

    def __init__(self, pointer: Path):
        self.pointer = pointer

    def run(self, **arguments):
        yield from fake_runtime.ScriptedRuntime(self.pointer).run(**arguments)


def serve(pointer: Path) -> None:
    """The Python page service on PYTHON_ADDR with the runtime injected (a subprocess of ``chat``)."""
    common.require_disposable(os.environ.get(common.REAL_URL_ENV, ""))
    from unittest.mock import patch

    import uvicorn

    from investment_assistant.api.app import create_app

    host, port = PYTHON_ADDR.split(":")
    with patch("dotenv.load_dotenv", lambda *a, **k: False), fake_runtime.injected(PointedRuntime(pointer)):
        uvicorn.run(create_app(), host=host, port=int(port), log_level="warning")


def _listening(address: str) -> bool:
    host, port = address.split(":")
    with socket.socket() as probe:
        return probe.connect_ex((host, int(port))) == 0


@contextmanager
def processes(commands: dict[str, list[str]], environment: dict[str, str], log: Path) -> Iterator[None]:
    """Start each command (address → argv), wait until it listens, and stop them all on the way out."""
    for address in commands:
        if _listening(address):
            raise SystemExit(f"{address} is in use; stop what listens there first")
    started: list[subprocess.Popen] = []
    with log.open("ab") as output:
        try:
            for command in commands.values():
                started.append(subprocess.Popen(command, cwd=common.ROOT, env=environment, stdout=output, stderr=output))
            deadline = time.monotonic() + 30
            while not all(_listening(address) for address in commands):
                if any(process.poll() is not None for process in started) or time.monotonic() > deadline:
                    raise SystemExit(f"a service did not start listening; see {log}")
                time.sleep(0.1)
            yield
        finally:
            for process in started:
                process.terminate()
            for process in started:
                process.wait(timeout=15)


OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def call(address: str, method: str, path: str, body: Any = None) -> tuple[int, Any]:
    request = urllib.request.Request(
        f"http://{address}{path}", method=method, data=None if body is None else json.dumps(body).encode(),
        headers={"Content-Type": "application/json"},
    )  # fmt: skip
    try:
        with OPENER.open(request, timeout=60) as response:
            return response.status, json.loads(response.read())
    except urllib.error.HTTPError as refused:
        return refused.code, json.loads(refused.read())


def turn(address: str, chat_id: str, text: str, *, cancel: bool = False) -> list[dict]:
    """The event frames of one message; with ``cancel`` the stop button is pressed after the first text."""
    request = urllib.request.Request(
        f"http://{address}/api/chats/{chat_id}/messages", data=json.dumps({"text": text}).encode(),
        headers={"Content-Type": "application/json"},
    )  # fmt: skip
    events, lines, pressed = [], [], False
    with OPENER.open(request, timeout=120) as response:
        for raw in response:
            line = raw.decode("utf-8").rstrip("\n")
            if line:
                lines.append(line)
                continue
            name, data = lines[0].removeprefix("event: "), lines[1].removeprefix("data: ")
            events.append({"event": name, "data": json.loads(data)})
            lines = []
            if cancel and name == "text" and not pressed:
                pressed = True
                call(address, "POST", f"/api/chats/{chat_id}/cancel", {})
    return events


TURNS = (
    ("chat_tools", "现在的持仓怎么样？", False),
    ("chat_writes", "帮我记一笔入金和一笔买入，再关注 TSLA。", False),
    ("chat_cancel", "慢慢算。", True),
)


def conversation(address: str, pointer: Path) -> dict[str, Any]:
    """The chat flow against one side; part name → what it answered."""
    found: dict[str, Any] = {}
    found["settings"] = call(address, "PUT", "/api/settings", SETTINGS)
    status, created = call(address, "POST", "/api/chats", {})
    found["new chat"] = (status, created)
    chat_id = created["chat_id"]
    for number, (script, text, cancel) in enumerate(TURNS, 1):
        shutil.copyfile(fake_runtime.SCRIPTS / f"{script}.json", pointer)
        found[f"turn {number} events ({script})"] = turn(address, chat_id, text, cancel=cancel)
    found["chat page"] = call(address, "GET", f"/api/chats/{chat_id}")
    found["chat list"] = call(address, "GET", "/api/chats")
    found["first call"] = call(address, "GET", f"/api/chats/{chat_id}/calls?agent_session=chat-{chat_id}-1&ref=call:1")
    return {part: list(value) if isinstance(value, tuple) else value for part, value in found.items()}


def pages() -> int:
    """Both stacks side by side with their built pages, each with a read-only chat holding the three turns and an empty
    writable one; then frontend/scripts/page-parity.mjs over the chat panel. Its exit status is returned."""
    dist = {name: common.ROOT / name / "dist" / "index.html" for name in ("web", "frontend")}
    for name, index in dist.items():
        if not index.is_file():
            raise SystemExit(f"{name}/dist is not built (npm run build in {name}/)")
    node = shutil.which("node")
    if node is None:
        raise SystemExit("node is not on PATH")
    common.disposable_url()  # forgets the real database before the environment is copied for the browser
    own_environment = dict(os.environ)  # headless Chrome hangs under the made-up HOME of ``sides``
    with sides() as (python_url, go_url, scratch, log, binaries):
        pointers = {side: scratch / f"{side}.json" for side in ("old", "new")}
        for pointer in pointers.values():
            shutil.copyfile(fake_runtime.SCRIPTS / "chat_tools.json", pointer)
        prepare(python_url)
        prepare(go_url)
        python_environment = {
            **os.environ,
            common.REAL_URL_ENV: common.require_disposable(python_url),
            "PYTHONPATH": str(common.ROOT),
            "INVESTMENT_ASSISTANT_RUNTIME_BASE": str(scratch / "runtime-python"),
        }
        server = [sys.executable, "-m", "scripts.contracts.agent_parity", "serve", "--pointer", str(pointers["old"])]
        environment = go_environment(go_url, pointers["new"], scratch)
        environment["IA_STATIC_DIR"] = str(dist["frontend"].parent)
        environment["IA_MARKETDATA_ADDR"] = MARKETDATA_ADDR
        commands = {GO_ADDRS[name]: [binaries[name]] for name in ("portfolio", "research", "agent", "gateway")}
        commands[MARKETDATA_ADDR] = [binaries["marketdata"]]
        with processes({PYTHON_ADDR: server}, python_environment, log), processes(commands, environment, log):
            arguments = ["--old", f"http://{PYTHON_ADDR}", "--new", f"http://{GO_ADDRS['gateway']}", "--plan", "1",
                         "--only", "chat", "--send", "再看一眼持仓。"]  # fmt: skip
            for side, address in (("old", PYTHON_ADDR), ("new", GO_ADDRS["gateway"])):
                found = conversation(address, pointers[side])
                arguments += [f"--{side}-chat", found["new chat"][1]["chat_id"]]
                # switching the runtime makes the earlier chats read-only; saving "pi" only checks the made-up Pi
                # directory, no turn runs on it
                for runtime in ("pi", "fake"):
                    status, answer = call(address, "PUT", "/api/settings", {**SETTINGS, "runtime": runtime})
                    if status != 200:
                        raise SystemExit(f"{address} refused the runtime {runtime}: {status} {answer}")
                arguments += [f"--{side}-live", call(address, "POST", "/api/chats", {})[1]["chat_id"]]
                shutil.copyfile(fake_runtime.SCRIPTS / "chat_tools.json", pointers[side])
            done = subprocess.run(
                [node, str(common.ROOT / "frontend" / "scripts" / "page-parity.mjs"), *arguments,
                 "--out", str(common.ROOT / ".local" / "parity")],
                cwd=common.ROOT, env=own_environment, timeout=300,
            )  # fmt: skip
        return done.returncode


# ---- the commands --------------------------------------------------------------------------------------------------


def build(directory: Path) -> dict[str, str]:
    directory.mkdir(parents=True, exist_ok=True)
    names = (*GO_ADDRS, "marketdata")
    subprocess.run(
        ["go", "build", "-tags", "fakescript", "-o", f"{directory}/", *(f"./cmd/{name}" for name in names)],
        cwd=common.ROOT / "backend", check=True,
    )  # fmt: skip
    return {name: str(directory / name) for name in names}


def prepare(url: str, *setup: str) -> None:
    with psycopg.connect(url) as conn:
        export_http.migrate_everything(conn)
        conn.execute(SEED.read_text(encoding="utf-8"))
        for statement in setup:
            conn.execute(statement)  # type: ignore[arg-type] - constants of this module
        conn.commit()


def go_environment(url: str, pointer: Path, scratch: Path) -> dict[str, str]:
    return {
        **os.environ,
        "PATH": "/usr/bin:/bin",
        "GIN_MODE": "release",
        common.REAL_URL_ENV: common.require_disposable(url),
        "IA_SERVER_PORT": GO_ADDRS["gateway"].split(":")[1],
        "IA_AGENT_ADDR": GO_ADDRS["agent"],
        "IA_RESEARCH_ADDR": GO_ADDRS["research"],
        "IA_PORTFOLIO_ADDR": GO_ADDRS["portfolio"],
        "IA_PYTHON_UPSTREAM": "http://127.0.0.1:1",  # nothing of the flow may reach Python
        "IA_STATIC_DIR": str(scratch),
        "IA_AGENT_FAKE_SCRIPT": str(pointer),
    }


@contextmanager
def sides() -> Iterator[tuple[str, str, Path, Path, dict[str, str]]]:
    """(python database, go database, scratch directory, service log, built binaries), in an environment with nothing
    inherited; the databases and the directory are removed on the way out, the log stays."""
    local = common.ROOT / ".local"
    (local / "tmp").mkdir(parents=True, exist_ok=True)
    (local / "logs").mkdir(parents=True, exist_ok=True)
    base = common.disposable_url()
    binaries = build(local / "bin" / "agent-parity")
    log = local / "logs" / "agent-parity.log"
    log.write_bytes(b"")
    write_parity.DATABASES = DATABASES
    previous = tempfile.tempdir
    tempfile.tempdir = str(local / "tmp")
    try:
        with write_parity.fresh_databases(base) as (python_url, go_url), export_http.isolated_environment() as scratch:
            yield python_url, go_url, scratch, log, binaries
    finally:
        tempfile.tempdir = previous


def compare_chat() -> tuple[list[str], dict[str, Any]]:
    since = datetime.now(timezone.utc) - timedelta(minutes=1)
    with sides() as (python_url, go_url, scratch, log, binaries):
        pointer = scratch / "script.json"
        shutil.copyfile(fake_runtime.SCRIPTS / "chat_tools.json", pointer)
        prepare(python_url)
        prepare(go_url)
        python_environment = {
            **os.environ,
            common.REAL_URL_ENV: common.require_disposable(python_url),
            "PYTHONPATH": str(common.ROOT),
        }
        server = [sys.executable, "-m", "scripts.contracts.agent_parity", "serve", "--pointer", str(pointer)]
        with processes({PYTHON_ADDR: server}, python_environment, log):
            python = conversation(PYTHON_ADDR, pointer)
        python.update(dump(python_url))
        commands = {GO_ADDRS[name]: [binaries[name]] for name in ("portfolio", "research", "agent", "gateway")}
        with processes(commands, go_environment(go_url, pointer, scratch), log):
            go = conversation(GO_ADDRS["gateway"], pointer)
        go.update(dump(go_url))
    return differences(mask(python, since), mask(go, since)), mask(python, since)


def compare_brief() -> tuple[list[str], dict[str, Any]]:
    since = datetime.now(timezone.utc) - timedelta(minutes=1)
    settings = "INSERT INTO v3_settings (key, value) VALUES " + ", ".join(
        f"('{key}', '{value}')" for key, value in SETTINGS.items()
    ) + " ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value"
    with sides() as (python_url, go_url, scratch, log, binaries):
        pointer = scratch / "script.json"
        shutil.copyfile(fake_runtime.SCRIPTS / "brief_agenda.json", pointer)
        prepare(python_url, settings)
        prepare(go_url, settings)

        os.environ[common.REAL_URL_ENV] = common.require_disposable(python_url)
        try:
            from investment_assistant.config import load_config
            from investment_assistant.daily.session import run_brief_session
            from investment_assistant.runtime.base import RuntimeSpec

            result = run_brief_session(
                session=SESSION, cfg=load_config(), runtime=PointedRuntime(pointer), spec=RuntimeSpec(**SETTINGS),
                now=datetime.now(timezone.utc), budget_seconds=120,
            )  # fmt: skip
        finally:
            del os.environ[common.REAL_URL_ENV]
        python = {"result": json.loads(json.dumps(result, default=str))}
        python.update(dump(python_url))

        environment = go_environment(go_url, pointer, scratch)
        commands = {GO_ADDRS[name]: [binaries[name]] for name in ("portfolio", "research")}
        with processes(commands, environment, log):
            done = subprocess.run(
                [binaries["agent"], "brief", "run", "--session", SESSION.isoformat()], cwd=common.ROOT,
                env=environment, capture_output=True, text=True, timeout=180,
            )  # fmt: skip
        if done.returncode not in (0, 1):
            raise SystemExit(f"agent brief run exited {done.returncode}: {done.stderr}")
        go = {"result": json.loads(done.stdout)}
        go.update(dump(go_url))
    return differences(mask(python, since), mask(go, since)), mask(python, since)


def summary(parts: dict[str, Any], found: list[str]) -> None:
    for part, value in parts.items():
        size = f"{len(value)} entries" if isinstance(value, list) else "1 value"
        state = "differs" if any(line.startswith((f"{part}:", f"{part}[")) for line in found) else "same"
        print(f"{part}: {size}, {state}")
    for line in found:
        print(line)
    skipped = sum(1 for row in parts.get("v3_tool_calls", []) if row["result_sha256"] == UNCOMPARABLE)
    print(f"{skipped} of {len(parts.get('v3_tool_calls', []))} tool results hold instants of the run: hashes not compared")
    print(f"{len(found)} differences")


def main(argv: list[str] | None = None) -> None:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("command", choices=("chat", "brief", "pages", "serve"))
    parser.add_argument("--pointer", type=Path, help="serve: the file holding the script of the next turn")
    args = parser.parse_args(argv)
    if args.command == "serve":
        serve(args.pointer)
        return
    if args.command == "pages":
        raise SystemExit(pages())
    found, parts = compare_chat() if args.command == "chat" else compare_brief()
    summary(parts, found)
    if found:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
