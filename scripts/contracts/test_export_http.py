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
    "GET_account", "GET_backtest", "GET_backtest_history", "GET_backtest_history__ticker_missing",
    "GET_backtest_reference", "GET_backtest_reference__no_params", "GET_backtest_reference__plan_id",
    "GET_backtest_reference__plan_id_unknown", "GET_briefs", "GET_briefs_2026-01-02", "GET_briefs_2026-02-30",
    "GET_briefs_2026-11-03", "GET_briefs_2026-11-04", "GET_briefs_2026-13-01", "GET_briefs_20261104",
    "GET_briefs__limit_abc", "GET_briefs__limit_one", "GET_briefs__limit_over", "GET_briefs__limit_zero",
    "GET_briefs_abc", "GET_briefs_latest", "GET_chats", "GET_chats_00000000-0000-4000-8000-000000000001",
    "GET_chats_00000000-0000-4000-8000-000000000001_calls",
    "GET_chats_00000000-0000-4000-8000-000000000001_calls__ref_bigint_max",
    "GET_chats_00000000-0000-4000-8000-000000000001_calls__ref_over_int4",
    "GET_chats_00000000-0000-4000-8000-000000000001_calls__no_params",
    "GET_chats_00000000-0000-4000-8000-000000000001_calls__other_chat",
    "GET_chats_00000000-0000-4000-8000-000000000001_calls__ref_fullwidth",
    "GET_chats_00000000-0000-4000-8000-000000000001_calls__ref_huge",
    "GET_chats_00000000-0000-4000-8000-000000000001_calls__ref_leading_zeros",
    "GET_chats_00000000-0000-4000-8000-000000000001_calls__ref_not_a_number",
    "GET_chats_00000000-0000-4000-8000-000000000001_calls__ref_unknown",
    "GET_chats_00000000-0000-4000-8000-000000000099", "GET_chats__limit_abc", "GET_chats__limit_one",
    "GET_chats__limit_over", "GET_chats__limit_zero", "GET_ledger", "GET_ledger__limit_05", "GET_ledger__limit_1_5",
    "GET_ledger__limit_5_0", "GET_ledger__limit_abc", "GET_ledger__limit_empty", "GET_ledger__limit_over",
    "GET_ledger__limit_plus_5", "GET_ledger__limit_space_5", "GET_ledger__limit_zero", "GET_market", "GET_nope",
    "GET_plans", "GET_plans_1", "GET_plans_999999", "GET_plans__group_ended", "GET_plans__group_holdings",
    "GET_plans__group_invalid", "GET_plans__group_pending", "GET_plans__limit_abc", "GET_plans__limit_over",
    "GET_plans__limit_zero", "GET_plans_abc", "GET_retrospect", "GET_retrospect__limit_zero", "GET_retrospect__week",
    "GET_retrospect__week_compact", "GET_retrospect__week_invalid", "GET_runs", "GET_runs__limit_zero",
    "GET_settings", "GET_settings_options", "GET_signals_stats", "GET_today", "GET_watchlist", "GET_watchlist_MSFT",
    "GET_watchlist_NOPE",
}  # fmt: skip
EMPTY = {
    "GET_account", "GET_backtest", "GET_backtest_history", "GET_backtest_reference", "GET_briefs",
    "GET_briefs_latest", "GET_chats", "GET_chats_00000000-0000-4000-8000-000000000001", "GET_ledger", "GET_market",
    "GET_plans", "GET_plans_1", "GET_retrospect", "GET_runs", "GET_settings", "GET_signals_stats", "GET_today",
    "GET_watchlist", "GET_watchlist_MSFT",
}  # fmt: skip


def test_normalize_cuts_validation_errors_before_the_python_source_path():
    long = "invalid request: 1 validation error:\n  {'type': 'missing'}\n\n  File \"/home/x/routes/chats.py\", line 1"
    assert export_http.normalize({"error": long}) == {"error": "invalid request: 1 validation error:\n  {'type': 'missing'}"}
    other = {"error": "invalid_argument: x\n\nmore", "detail": long}
    assert export_http.normalize(other) == other  # only the error of a validation failure is cut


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


def test_file_name_with_a_label_for_the_same_path_with_other_parameters():
    assert export_http.file_name("GET", "/api/plans", "group_pending") == "GET_plans__group_pending.json"
    assert export_http.file_name("GET", "/api/backtest/reference", "plan_id") == "GET_backtest_reference__plan_id.json"


def test_refuses_a_database_that_is_not_disposable(monkeypatch, tmp_path):
    monkeypatch.setenv(common.TEST_URL_ENV, "postgresql://test@127.0.0.1:5432/workbench_test")
    with pytest.raises(SystemExit):
        export_http.main(["--output", str(tmp_path / "http")])
    assert not (tmp_path / "http").exists()


def test_export_writes_stable_snapshots_a_seed_script_and_the_empty_set(db_url, monkeypatch, tmp_path):  # noqa: F811
    # Neither the real database variable nor the page password of this shell may reach the export.
    monkeypatch.setenv(REAL_ENV, "postgresql://nobody@127.0.0.1:1/real")
    monkeypatch.setenv("SERVER_PWD", "secret")
    before = contract_schemas(db_url)
    output = tmp_path / "http"
    output.mkdir()
    (output / "GET_removed.json").write_text("{}", encoding="utf-8")

    export_http.main(["--output", str(output)])
    def tree():
        return {str(path.relative_to(output)): path.read_bytes() for path in sorted(output.rglob("*")) if path.is_file()}

    first = tree()
    monkeypatch.setenv(common.TEST_URL_ENV, db_url)
    export_http.main(["--output", str(output)])

    assert tree() == first  # two exports are byte for byte the same
    assert contract_schemas(db_url) == before
    assert "GET_removed.json" not in first
    files = {name: content for name, content in first.items() if name.startswith("GET_") and name.endswith(".json")}
    assert {name.removesuffix(".json") for name in files} == EXPECTED
    assert {name.removeprefix("empty/").removesuffix(".json") for name in first if name.startswith("empty/")} == EMPTY
    assert first["seed.sql"].startswith(b"-- Seed rows of the HTTP snapshots")
    assert b"schema_migrations" not in first["seed.sql"]
    snapshots = {name.removesuffix(".json"): json.loads(content) for name, content in files.items()}
    statuses = {name: s["status"] for name, s in snapshots.items()}
    agent_pages = ("GET_briefs", "GET_chats")  # their refusals are asserted by the Go service's comparison
    assert {name: code for name, code in statuses.items() if code != 200 and not name.startswith(agent_pages)} == {
        "GET_plans_999999": 404, "GET_nope": 404, "GET_watchlist_NOPE": 404,
        "GET_backtest_reference__plan_id_unknown": 404,
        "GET_backtest_reference__no_params": 400, "GET_backtest_history__ticker_missing": 400,
        "GET_plans_abc": 400, "GET_plans__group_invalid": 400, "GET_plans__limit_zero": 400,
        "GET_plans__limit_over": 400, "GET_plans__limit_abc": 400, "GET_retrospect__week_compact": 400,
        "GET_retrospect__week_invalid": 400, "GET_retrospect__limit_zero": 400, "GET_runs__limit_zero": 400,
        "GET_ledger__limit_zero": 400, "GET_ledger__limit_over": 400, "GET_ledger__limit_abc": 400,
        "GET_ledger__limit_1_5": 400, "GET_ledger__limit_empty": 400,
    }  # fmt: skip
    # validation errors stop before the path of the Python source file (no checkout-specific text in a snapshot)
    assert b"routes/" not in b"".join(files.values())
    assert snapshots["GET_ledger__limit_abc"]["body"]["error"].endswith("'input': 'abc'}")
    assert snapshots["GET_plans__group_invalid"]["body"] == {"error": "invalid_argument: group 需为 holdings、pending、ended 之一"}
    assert snapshots["GET_ledger__limit_zero"]["body"] == {"error": "invalid_argument", "detail": "limit 必须是 1–100 之间的整数"}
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
    assert {s["plan_id"] for s in snapshots["GET_plans__group_holdings"]["body"]["plans"]} == {1, 2}
    assert [s["ticker"] for s in snapshots["GET_plans__group_pending"]["body"]["plans"]] == ["NVDA"]
    assert snapshots["GET_plans__group_ended"]["body"] == {"plans": []}
    assert snapshots["GET_retrospect__week"]["request"]["query"] == {"week": "2026-11-06"}
    assert snapshots["GET_backtest_reference__plan_id"]["request"]["query"] == {"plan_id": "1"}
    assert snapshots["GET_briefs_2026-11-04"]["body"]["session"] == "2026-11-04"
    assert [m["role"] for m in snapshots["GET_chats_00000000-0000-4000-8000-000000000001"]["body"]["messages"]] == [
        "user", "assistant",
    ]
    assert snapshots["GET_chats_00000000-0000-4000-8000-000000000001_calls"]["body"]["tool"] == "get_account"
    # the empty database has no run: the interfaces that need one say so, the others answer with an empty view
    empty = {name: json.loads(content) for name, content in first.items() if name.startswith("empty/")}
    assert empty["empty/GET_today.json"]["body"]["session"] is None
    assert empty["empty/GET_plans.json"] == {
        "request": {"method": "GET", "path": "/api/plans", "query": {}}, "status": 404, "body": {"error": "no_run"},
    }
    assert empty["empty/GET_backtest.json"]["body"]["status"] == "no_run"
    assert empty["empty/GET_retrospect.json"]["body"]["empty"] is True
    today = datetime.now(UTC).date().isoformat()
    assert not [name for name, content in first.items() if today.encode() in content], "wall clock in a snapshot"


def test_export_refuses_a_seed_script_that_does_not_reproduce_the_snapshots(db_url, monkeypatch, tmp_path):  # noqa: F811
    real = export_http.seed_sql.dump
    # a seed script that lost the chat messages: the chat page would differ
    monkeypatch.setattr(
        export_http.seed_sql,
        "dump",
        lambda conn, moment: "\n".join(
            line for line in real(conn, moment).splitlines() if 'INSERT INTO "v3_chat_messages"' not in line
        ),
    )
    with pytest.raises(SystemExit, match="does not reproduce"):
        export_http.main(["--output", str(tmp_path / "http")])
    assert not (tmp_path / "http").exists()  # nothing is written when the check fails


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


def test_the_steady_clock_gives_one_statement_one_time(db_url):  # noqa: F811
    with common.temp_schema(db_url) as (conn, _):
        conn.execute(
            "CREATE TABLE stamped (n INT, created_at TIMESTAMPTZ DEFAULT clock_timestamp(),"
            " updated_at TIMESTAMPTZ DEFAULT clock_timestamp())"
        )
        export_http.steady_clock(conn)
        conn.execute("INSERT INTO stamped (n) SELECT generate_series(1, 5000)")
        conn.execute("INSERT INTO stamped (n) VALUES (0)")
        times, unequal = conn.execute(
            "SELECT count(DISTINCT created_at), count(*) FILTER (WHERE created_at <> updated_at)"
            " FROM stamped WHERE n > 0"
        ).fetchone()
        assert (times, unequal) == (1, 0)
        assert conn.execute("SELECT count(DISTINCT created_at) FROM stamped").fetchone()[0] == 2  # statements differ


def test_the_seed_is_taken_from_a_schema_without_the_wall_clock(db_url, monkeypatch, tmp_path):  # noqa: F811
    """seed_sql numbers the distinct clock values: two clock_timestamp() columns of one row must not decide how many."""
    left = []
    dump = export_http.seed_sql.dump

    def counting(conn, moment):
        left.append(
            conn.execute(
                "SELECT count(*) FROM pg_attrdef d JOIN pg_class c ON c.oid = d.adrelid"
                " WHERE c.relnamespace = current_schema()::regnamespace"
                " AND pg_get_expr(d.adbin, d.adrelid) = 'clock_timestamp()'"
            ).fetchone()[0]
        )
        return dump(conn, moment)

    monkeypatch.setattr(export_http.seed_sql, "dump", counting)
    export_http.main(["--output", str(tmp_path / "http")])
    assert left == [0]
