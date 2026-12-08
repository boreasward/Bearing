"""The comparison and the masking of agent_parity: what is left out, and that a difference is reported."""

from __future__ import annotations

from datetime import datetime, timezone

from scripts.contracts import agent_parity

SINCE = datetime(2026, 12, 9, 8, 0, tzinfo=timezone.utc)
CHAT = "0123456789abcdef0123456789abcdef"
OTHER = "fedcba9876543210fedcba9876543210"


def test_only_what_the_run_made_anew_is_masked():
    row = {
        "chat_id": CHAT,
        "agent_session": f"chat-{CHAT}-3",
        "created_at": "2026-12-09T08:00:01.5+00:00",
        "executed_at": "2026-11-04T15:30:00+00:00",
        "voided_at": None,
        "elapsed_seconds": 1.25,
        "result_sha256": "ab" * 32,
        "result": {"rows": [{"called_at": "2026-12-09T16:00:02+08:00", "price": "100.50"}]},
    }
    assert agent_parity.mask(row, SINCE) == {
        "chat_id": "<id>",
        "agent_session": "chat-<id>-3",
        "created_at": "<ts>",
        "executed_at": "2026-11-04T15:30:00+00:00",
        "voided_at": None,
        "elapsed_seconds": "<elapsed>",
        "result_sha256": agent_parity.UNCOMPARABLE,
        "result": {"rows": [{"called_at": "<ts>", "price": "100.50"}]},
    }


def test_two_chats_mask_alike():
    one = agent_parity.mask({"agent_session": f"chat-{CHAT}-1"}, SINCE)
    assert one == agent_parity.mask({"agent_session": f"chat-{OTHER}-1"}, SINCE)


def test_differences_name_the_part_and_both_values():
    python = {"turn 1 events": [{"event": "done"}], "v3_trades": [{"price": "1.00"}, {"price": "2.00"}], "v3_voids": []}
    go = {"turn 1 events": [{"event": "done"}], "v3_trades": [{"price": "1.00"}, {"price": "2.0"}]}
    found = agent_parity.differences(python, go)
    assert len(found) == 2
    assert found[0].startswith("v3_trades[1]:") and "2.00" in found[0] and '"2.0"' in found[0]
    assert found[1].startswith("v3_voids:")
    assert agent_parity.differences(python, python) == []


def test_a_missing_row_is_a_difference():
    assert agent_parity.differences({"t": [1, 2]}, {"t": [1]}) == ["t[1]: python 2 go (nothing)"]


def test_a_hash_is_left_out_only_when_the_hashed_result_holds_an_instant_of_the_run():
    new = {"result": {"created_at": "2026-12-09T08:00:01+00:00"}, "result_sha256": "ab" * 32}
    old = {"result": {"created_at": "2026-11-05T11:30:05+08:00"}, "result_sha256": "cd" * 32}
    assert agent_parity.mask(new, SINCE)["result_sha256"] == agent_parity.UNCOMPARABLE
    assert agent_parity.mask(old, SINCE)["result_sha256"] == "cd" * 32
