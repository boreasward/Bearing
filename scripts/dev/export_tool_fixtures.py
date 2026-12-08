"""Export the 32 chat tools' successful payloads from an isolated disposable PostgreSQL schema.

Run from the repository root with ``.venv/bin/python -m scripts.dev.export_tool_fixtures``
and INVESTMENT_ASSISTANT_TEST_DATABASE_URL set to the documented localhost:55433 DB.
External acquisition uses deterministic AdapterDeps; dispatch, collection, coverage,
repositories and writes are real. These snapshots are UI examples, not market evidence.
"""

from __future__ import annotations

import argparse
import json
import os
import socket
import sys
import tempfile
import uuid
from contextlib import contextmanager
from datetime import UTC, date, datetime, timedelta
from importlib import import_module
from pathlib import Path
from typing import LiteralString, cast
from unittest.mock import patch

import pandas as pd
import psycopg
from psycopg import sql
from psycopg.conninfo import conninfo_to_dict

from investment_assistant.config import AssistantConfig, V3Config
from investment_assistant.core import tx as core_tx
from investment_assistant.data import repo as data_repo
from investment_assistant.data.adapter_types import AdapterDeps
from investment_assistant.facts import collect as facts_collect
from investment_assistant.facts import checkup_repo, plan_repo
from investment_assistant.facts import checkups as facts_checkups
from investment_assistant.facts import repo as facts_repo
from investment_assistant.toolsurface import chat as chat_tools
from investment_assistant.toolsurface.dispatch import call, tool_defs
from investment_assistant.toolsurface.env import make_env

ROOT = Path(__file__).resolve().parents[2]
SESSION = date(2026, 11, 4)
NOW = datetime(2026, 11, 5, 3, 30, tzinfo=UTC)


def _test_module(name: str):
    # The exporter deliberately reuses the focused test seeds/migration manifest.
    tests_path = str(ROOT / "tests")
    if tests_path not in sys.path:
        sys.path.insert(0, tests_path)
    return import_module(name)


def seed(conn) -> dict:
    """The holding and the account of ``test_api_today``, the market run, a watched stock (MSFT) with a pullback-end
    signal today whose check-up and signal are stored the way the daily job stores them, and a pending plan (NVDA)."""
    _test_module("test_api_today").seed(conn)
    market = _test_module("test_api_market").MARKET
    facts_repo.insert_run(
        conn,
        {
            "run_id": "fixture-market",
            "session": SESSION,
            "trigger": "scheduled",
            "status": "ok",
            "market": market,
            "factors": {"industry": {}},
            "draft_md": "# 示例",
            "started_at": NOW,
            "finished_at": NOW,
        },
    )
    support = _test_module("checkup_support")
    support.watch(conn, "MSFT", industry="软件", chain_note="办公与云平台", thesis="云业务扩张")
    support.store(conn, "MSFT", support.signal_shape())
    support.store(conn, "SPY", support.flat())
    cfg = AssistantConfig()
    rows = facts_checkups.build(conn, session=SESSION, cutoff_at=NOW, cfg=cfg, industry={})
    checkup_repo.insert_checkups(
        conn,
        "fixture-market",
        [{"ticker": r["ticker"], "role": r["role"], "status": r["status"], "trend": r["trend"], "body": r} for r in rows],
    )
    facts_checkups.record_signals(conn, session=SESSION, cutoff_at=NOW, cfg=cfg, rows=rows)
    pending = plan_repo.insert_plan(conn, support.plan_row("NVDA", session=SESSION - timedelta(days=1)))
    holding = plan_repo.active_plan(conn, "AAPL")
    assert holding is not None
    return {"holding": holding["id"], "pending": pending["id"]}


class OfflineEdgar:
    """Acquisition input only; real normalization/storage executes downstream."""

    session = object()

    def __init__(self, directory: Path):
        self.evidence_dir = directory

    def get(self, url: str) -> bytes:
        if url.endswith("company_tickers.json"):
            return json.dumps({"0": {"ticker": "NFLX", "cik_str": 1}}).encode()
        if "companyfacts/CIK0000000001.json" in url:
            return json.dumps(
                {
                    "cik": 1,
                    "entityName": "Fixture company",
                    "facts": {
                        "us-gaap": {
                            "Revenues": {
                                "units": {
                                    "USD": [
                                        {
                                            "val": 200000,
                                            "start": "2026-07-01",
                                            "end": "2026-09-30",
                                            "form": "10-Q",
                                            "accn": "0000000001-26-000001",
                                            "filed": SESSION.isoformat(),
                                        }
                                    ]
                                }
                            }
                        }
                    },
                }
            ).encode()
        raise AssertionError(f"unexpected offline SEC URL: {url}")

    def discover_one(self, ticker: str, start: str, end: str) -> list[dict]:
        return [
            {
                "ticker": ticker,
                "form": "8-K",
                "filing_date": SESSION,
                "accepted_at": NOW.isoformat(),
                "items": ["2.02"],
                "accession_number": "0000000001-26-000001",
                "primary_document": "fixture.htm",
                "edgar_url": "https://www.sec.gov/Archives/edgar/data/1/000000000126000001/fixture.htm",
            }
        ]


def offline_deps(directory: Path) -> AdapterDeps:
    bars = _test_module("test_api_today")._bars()
    frame = pd.DataFrame(
        {
            "Open": [r["open"] for r in bars],
            "High": [r["high"] for r in bars],
            "Low": [r["low"] for r in bars],
            "Close": [r["close"] for r in bars],
            "Adj Close": [r["adj_close"] for r in bars],
            "Volume": [1000] * len(bars),
            "Stock Splits": [0] * len(bars),
        },
        index=pd.to_datetime([r["price_date"] for r in bars]),
    )
    return AdapterDeps(
        transaction=core_tx._tx,
        bar_fetcher=lambda *args: frame,
        news_fetcher=lambda ticker: [
            {"title": "示例资讯", "link": "https://example.invalid/news", "pubDate": NOW.isoformat()}
        ],
        earnings_fetcher=lambda ticker: {"Earnings Date": [SESSION + timedelta(days=30)]},
        filing_source=OfflineEdgar(directory),
        sleep=lambda seconds: None,
    )


def seed_everything(conn) -> None:
    """The rows the 32 tools are captured on."""
    seed(conn)
    conn.commit()
    # A finished backtest run of the read-side tests' seed, for get_backtest_reference (pullback_end in 进攻 × 电子).
    _test_module("backtest_view_support").seed_run(conn)
    conn.commit()


def capture_all(conn, directory: Path) -> dict:
    """Call each of the 32 chat tools once, successfully, over the rows of ``seed_everything``; tool name → data."""
    ids = {name: plan_repo.active_plan(conn, ticker)["id"] for name, ticker in (("holding", "AAPL"), ("pending", "NVDA"))}
    cfg = AssistantConfig(v3=V3Config(collect_workers=1, sec_workers=1))
    env = make_env(session=SESSION, now=NOW, cfg=cfg, mode="chat", agent_session="fixture-export")
    payloads = {}

    def capture(name: str, **args):
        assert name not in payloads, name
        envelope = call(env, name, args)
        if "error" in envelope:
            raise RuntimeError(f"{name}: {envelope['error']} {envelope.get('detail', '')}")
        assert envelope["ref"] == f"call:{len(payloads) + 1}", "tool call must be persisted"
        payloads[name] = envelope["data"]
        return envelope

    ref = capture("get_market")["ref"]
    for name in (
        "get_watchlist",
        "get_signal_stats",
        "get_coverage",
        "get_positions",
        "get_plans",
        "get_account",
        "get_agenda",
        "get_concept",
    ):
        capture(name)
    capture("get_checkup", ticker="MSFT")
    for name in ("get_price_bars", "get_indicators", "get_news", "get_filings", "get_earnings", "get_fundamentals"):
        capture(name, ticker="AAPL")
    capture("compute_plan_levels", ticker="MSFT")
    capture("save_verdict", ticker="MSFT", verdict="confirm", reasons="示例形态确认", refs=[ref])
    capture("save_plan", ticker="MSFT", thesis="回调入场", invalidation="跌破止损", refs=[ref])
    capture("save_holding_review", plan_id=ids["holding"], verdict="holds", reasons="继续持有", refs=[ref])
    capture("save_summary", text="一只新信号已出计划，持仓照旧。")
    flow = capture(
        "record_cash_flow",
        kind="deposit",
        amount=500,
        effective_at=NOW.isoformat(),
        request_id="fixture-flow",
        confirmed=True,
    )["data"]
    capture("confirm_stop_order", plan_id=ids["holding"], price=96, request_id="fixture-stop", confirmed=True)
    capture("raise_stop", plan_id=ids["holding"], stop=97, request_id="fixture-raise", confirmed=True)
    capture("cancel_plan", plan_id=ids["pending"], reason="取消示例", request_id="fixture-cancel", confirmed=True)
    capture(
        "void_record",
        kind="cash_flow",
        target_id=flow["id"],
        reason="录错入金",
        request_id="fixture-void",
        confirmed=True,
    )
    capture(
        "watchlist_add",
        ticker="TSLA",
        thesis="观察",
        industry="电动车",
        chain_note="整车",
        request_id="fixture-watch-add",
        confirmed=True,
    )
    capture("watchlist_remove", ticker="TSLA", request_id="fixture-watch-remove", confirmed=True)
    capture("record_equity", equity=10000, as_of=SESSION.isoformat(), request_id="fixture-equity", confirmed=True)
    capture(
        "record_trade",
        ticker="AAPL",
        side="buy",
        quantity=1,
        price=100,
        executed_at=NOW.isoformat(),
        plan_id=ids["holding"],
        request_id="fixture-trade",
        confirmed=True,
    )

    class Clock:
        @staticmethod
        def now(tz):
            return NOW.astimezone(tz)

    with (
        patch.object(facts_collect, "_default_deps", lambda cfg: offline_deps(directory)),
        patch.object(chat_tools, "datetime", Clock),
    ):
        capture("ensure_data", ticker="NFLX")
    # Last, so no earlier call's persisted number shifts.
    capture("get_backtest_reference", kind="pullback_end", regime="risk_on", industry="电子")
    assert set(payloads) == {tool.name for tool in tool_defs("chat")}
    return {name: core_tx._jsonable(data) for name, data in payloads.items()}


def export(conn, output: Path, directory: Path) -> int:
    seed_everything(conn)
    payloads = capture_all(conn, directory)
    output.mkdir(parents=True, exist_ok=True)
    for name, data in payloads.items():
        with (output / f"{name}.json").open("w", encoding="utf-8") as stream:
            json.dump(data, stream, ensure_ascii=False, indent=2, sort_keys=True)
            stream.write("\n")
    return len(payloads)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=ROOT / "tests/fixtures/tool_results")
    args = parser.parse_args()
    url = os.environ.get("INVESTMENT_ASSISTANT_TEST_DATABASE_URL", "")
    options = conninfo_to_dict(url)
    database = options.get("dbname")
    if (
        options.get("host") not in ("127.0.0.1", "localhost")
        or options.get("port") != "55433"
        or not isinstance(database, str)
        or "test" not in database
    ):
        raise SystemExit("explicit disposable test database URL on localhost:55433 required")
    if set(options) - {"host", "port", "dbname", "user"}:
        raise SystemExit("test URL may only specify host, port, dbname and user")
    schema = f"tool_fixtures_{uuid.uuid4().hex[:12]}"
    with tempfile.TemporaryDirectory(prefix="tool-fixtures-") as scratch:
        directory = Path(scratch)
        pgpass = directory / "empty.pgpass"
        pgpass.touch(mode=0o600)
        # No inherited DB credentials or external API keys; no dotenv/config loading.
        with (
            patch.dict(
                os.environ,
                {"PGPASSFILE": str(pgpass), "SEC_USER_AGENT": "fixtures contact@example.invalid"},
                clear=True,
            ),
            psycopg.connect(url) as conn,
        ):
            conn.execute(
                sql.SQL("CREATE SCHEMA {}").format(sql.Identifier(schema))
            )  # pi-lens-ignore: python-sql-injection -- psycopg Identifier quotes the generated schema name
            conn.execute(
                sql.SQL("SET search_path TO {}").format(sql.Identifier(schema))
            )  # pi-lens-ignore: python-sql-injection -- psycopg Identifier quotes the generated schema name
            migrations = ("014_us_research.sql", *_test_module("conftest").WORKBENCH_MIGRATIONS)
            for name in migrations:
                migration = cast(LiteralString, (ROOT / "migrations" / name).read_text(encoding="utf-8"))
                conn.execute(sql.SQL(migration))  # pi-lens-ignore: python-sql-injection -- allowlisted migration SQL
            conn.commit()

            @contextmanager
            def isolated_connection():
                yield conn

            def deny_network(*args, **kwargs):
                raise AssertionError("fixture export attempted a network connection")

            try:
                with (
                    patch.object(core_tx, "connection", isolated_connection),
                    patch.object(socket.socket, "connect", deny_network),
                ):
                    count = export(conn, args.output, directory)
                print(f"exported {count} successful tool payloads")
            finally:
                conn.rollback()
                conn.execute(
                    sql.SQL("DROP SCHEMA {} CASCADE").format(sql.Identifier(schema))
                )  # pi-lens-ignore: python-sql-injection -- psycopg Identifier quotes the generated schema name
                conn.commit()


if __name__ == "__main__":
    main()
