"""The materials of the agent interfaces and of the tool surface (contracts/mcp, the write snapshots of contracts/http).
Not part of the default test paths (see test_common.py)."""

from __future__ import annotations

import json
from pathlib import Path

import pytest

from scripts.contracts import common, export_http, export_mcp_cases
from scripts.contracts.test_common import db_url  # noqa: F401 - fixture
from scripts.dev import export_tool_fixtures

MCP = common.CONTRACTS / "mcp"
HAND_WRITTEN = {"tool_defs.json", "writes/sequence.json"}  # tool_defs has its own exporter
GENERATED = {
    "seed.sql", "surrogates.json", "results/get_concept.json", "results/concept_cards.json", "jsonrpc.json", "refusals.json", "tool_calls.json", "writes/expected.json",
}  # fmt: skip
CHAT = "chats_00000000-0000-4000-8000-000000000001"
MISSING = "chats_00000000-0000-4000-8000-000000000099"
WRITE_SNAPSHOTS = {
    "POST_chats": 200,
    "POST_chats__empty_object": 200,
    "POST_chats__not_json": 400,
    "POST_chats__no_settings": 400,
    "POST_chats__blank": 400,
    "POST_chats__truncated": 400,
    "POST_chats__byte_order_mark": 200,
    "PUT_settings__blank": 400,
    "PUT_settings__truncated": 400,
    "PUT_settings__byte_order_mark": 400,
    "PUT_settings__lone_surrogate": 400,
    f"POST_{CHAT}_messages__blank": 400,
    f"POST_{CHAT}_messages__truncated": 400,
    f"POST_{CHAT}_messages__byte_order_mark": 400,
    f"POST_{CHAT}_messages__lone_surrogate": 200,
    f"POST_{CHAT}_messages__nul": 200,
    "PUT_settings": 200,
    "PUT_settings__switch_to_pi": 200,
    "PUT_settings__missing_all": 400,
    "PUT_settings__missing_some": 400,
    "PUT_settings__unknown_runtime": 400,
    "PUT_settings__pi_unavailable": 400,
    "PUT_settings__not_json": 400,
    f"POST_{CHAT}_cancel": 200,
    f"POST_{MISSING}_cancel": 200,
    f"POST_{CHAT}_messages__ok": 200,
    f"POST_{CHAT}_messages__first_turn": 200,
    f"POST_{CHAT}_messages__cancelled": 200,
    f"POST_{MISSING}_messages__no_chat": 404,
    f"POST_{CHAT}_messages__chat_read_only": 409,
    f"POST_{CHAT}_messages__no_run": 404,
    f"POST_{CHAT}_messages__text_missing": 400,
    f"POST_{CHAT}_messages__text_blank": 400,
    f"POST_{CHAT}_messages__brief_running": 409,
    f"POST_{CHAT}_messages__chat_running": 409,
    f"POST_{CHAT}_messages__not_json": 400,
}
WRITE_TOOLS = {
    "save_verdict", "save_plan", "save_holding_review", "save_summary", "record_cash_flow", "confirm_stop_order",
    "raise_stop", "cancel_plan", "void_record", "watchlist_add", "watchlist_remove", "record_equity", "record_trade",
}  # fmt: skip


def read(path: Path):
    return json.loads(path.read_text(encoding="utf-8"))


def tree(directory: Path) -> dict[str, bytes]:
    return {
        str(path.relative_to(directory)): path.read_bytes() for path in sorted(directory.rglob("*")) if path.is_file()
    }


def test_export_is_deterministic(db_url, monkeypatch, tmp_path):  # noqa: F811
    output = tmp_path / "mcp"
    export_mcp_cases.main(["--output", str(output)])
    first = tree(output)
    monkeypatch.setenv(common.TEST_URL_ENV, db_url)
    export_mcp_cases.main(["--output", str(output)])
    assert tree(output) == first
    assert set(first) == GENERATED
    committed = {name: content for name, content in tree(MCP).items() if name not in HAND_WRITTEN}
    assert committed == first, "contracts/mcp is behind the exporter: python -m scripts.contracts.export_mcp_cases"


def test_pi_events_expected_is_current(tmp_path):
    export_mcp_cases.main(["pi-events", "--output", str(tmp_path / "expected.json")])
    assert (tmp_path / "expected.json").read_text() == export_mcp_cases.PI_EVENTS.read_text()
    events = read(export_mcp_cases.PI_EVENTS)
    assert events["tests/fixtures/pi_events/error.jsonl"][-1]["kind"] == "error"


def test_seed_matches_tool_fixtures(db_url, tmp_path):  # noqa: F811
    with export_http.isolated_environment(), common.deny_external_network():
        with export_mcp_cases.seeded(db_url) as conn:
            payloads = export_tool_fixtures.capture_all(conn, tmp_path)
    assert len(payloads) == 32
    fixtures = common.ROOT / "tests" / "fixtures" / "tool_results"
    for name, data in payloads.items():
        if name == "get_concept":  # the committed fixture is behind the concept cards (plan ruling A1)
            assert export_http.normalize(data) == read(MCP / "results" / "get_concept.json")
            continue
        assert export_http.normalize(data) == export_http.normalize(read(fixtures / f"{name}.json")), name


def test_jsonrpc_and_refusal_cases_cover_the_branches():
    sessions = read(MCP / "jsonrpc.json")
    names = {case["name"] for case in sessions}
    assert names >= {
        "initialize_known_version", "initialize_unknown_version", "ping", "tools_list_brief", "tools_list_chat",
        "tools_call", "notification", "bad_json", "not_an_object", "unknown_method", "arguments_not_an_object",
    }  # fmt: skip
    codes = {reply["error"]["code"] for case in sessions for reply in case["replies"] if "error" in reply}
    assert codes == {-32700, -32600, -32601, -32602}
    refusals = read(MCP / "refusals.json")
    assert all(case["envelope"]["ref"] == "call:N" and case["envelope"]["error"] for case in refusals)
    assert {case["tool"] for case in refusals} >= WRITE_TOOLS
    errors = [case["envelope"]["error"] for case in refusals]
    for prefix in ("unknown_tool", "not_available_in_mode", "unknown_argument", "missing_argument", "invalid_argument"):
        assert any(error.startswith(prefix) for error in errors), prefix
    assert "invalid_argument: stop 由宿主计算，agent 不能指定" in errors


def test_tool_calls_hold_a_truncated_chinese_result_and_hashes():
    rows = read(MCP / "tool_calls.json")["rows"]
    assert [row["seq"] for row in rows] == list(range(1, len(rows) + 1))
    truncated = [row for row in rows if row["truncated"]]
    assert truncated and all(set(row["result"]) == {"truncated", "bytes"} for row in truncated)
    assert all((row["error"] is None) == (row["result_sha256"] is not None) for row in rows)
    assert any(row["error"] for row in rows)


def test_write_sequence_covers_every_write_tool():
    sequence = read(MCP / "writes" / "sequence.json")
    expected = read(MCP / "writes" / "expected.json")
    assert [step["name"] for step in sequence["steps"]] == [step["name"] for step in expected["steps"]]
    kinds: dict[str, set[str]] = {}
    for step in sequence["steps"]:
        kinds.setdefault(step["tool"], set()).add(step["kind"])
    for tool in WRITE_TOOLS:
        assert kinds[tool] >= {"preview", "write", "replay", "refusal"}, tool
    assert {step["mode"] for step in sequence["steps"]} == {"brief", "chat"}
    for step, result in zip(sequence["steps"], expected["steps"], strict=True):
        if step["kind"] in ("preview", "replay", "refusal", "read"):
            assert result["changed"] == {}, step["name"]
        else:
            assert result["changed"], step["name"]
        assert ("error" in result["envelope"]) == (step["kind"] in ("refusal", "settle")) or step["kind"] in (
            "preview", "replay",
        ), step["name"]  # fmt: skip


@pytest.fixture()
def write_snapshots(db_url, tmp_path):  # noqa: F811
    output = tmp_path / "http"
    export_http.main(["--output", str(output)])
    return {path.stem: read(path) for path in output.glob("*.json") if not path.stem.startswith("GET_")}


def test_http_post_snapshots_cover_branches(write_snapshots):
    assert {name: snapshot["status"] for name, snapshot in write_snapshots.items()} == WRITE_SNAPSHOTS
    committed = {
        path.stem: read(path) for path in (common.CONTRACTS / "http").glob("*.json") if not path.stem.startswith("GET_")
    }
    assert committed == write_snapshots, "contracts/http is behind the exporter"
    ok = write_snapshots[f"POST_{CHAT}_messages__ok"]
    assert [event["event"] for event in ok["events"]] == [
        "start", "text", "tool_start", "tool_end", "tool_start", "tool_end", "text", "text", "tool_start", "tool_end",
        "usage", "usage", "done",
    ]  # fmt: skip
    user, assistant = ok["rows"]["v3_chat_messages"]
    assert (user["role"], assistant["role"], assistant["status"]) == ("user", "assistant", "ok")
    assert assistant["usage"] == {"input": 11, "output": 7, "total": 18}
    assert assistant["tool_refs"] == ["call:1", "call:2", "call:3"]
    assert [row["tool"] for row in ok["rows"]["v3_tool_calls"]] == ["get_market", "get_checkup", "get_account"]
    first = write_snapshots[f"POST_{CHAT}_messages__first_turn"]
    title = first["rows"]["v3_chats"][0]["title"]
    assert title.endswith("…") and len(title) == 31
    cancelled = write_snapshots[f"POST_{CHAT}_messages__cancelled"]
    assert cancelled["events"][-1]["event"] == "cancelled"
    assert cancelled["rows"]["v3_chat_messages"][-1]["status"] == "cancelled"
    assert write_snapshots["PUT_settings__switch_to_pi"]["rows"]["v3_chats"][0]["read_only"] is True
    assert write_snapshots["PUT_settings"]["rows"]["v3_chats"][0]["read_only"] is False
    assert write_snapshots["POST_chats"]["body"] == {"chat_id": "<id>", "read_only": False}
    assert write_snapshots[f"POST_{CHAT}_messages__brief_running"]["body"] == {"error": "brief_running"}
