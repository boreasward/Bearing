"""The write sequence and its tool. Not part of the default test paths (see test_common.py)."""

from __future__ import annotations

import json
import re
from collections import Counter

import pytest

from scripts.contracts import common, write_parity
from scripts.contracts.test_common import db_url  # noqa: F401 - fixture

INTERFACES = ("/api/trades", "/api/cash-flows", "/api/reconcile", "/api/voids",
              "/api/plans/{}/stop-order", "/api/plans/{}/raise-stop", "/api/plans/{}/cancel")


def test_the_sequence_covers_every_write_interface():
    steps = write_parity.sequence()["steps"]
    succeeded, refused = Counter(), Counter()
    for step in steps:
        interface = re.sub(r"/\d+/", "/{}/", step["path"])
        if step.get("kind") != "preview":
            (succeeded if step["expect_status"] == 200 else refused)[interface] += 1
    assert set(succeeded) == set(refused) == set(INTERFACES)
    assert {"preview", "replay"} <= {step.get("kind") for step in steps}
    assert len({step["name"] for step in steps}) == len(steps)
    for step in steps:  # no step depends on the clock
        if step["path"] == "/api/trades" and step["expect_status"] == 200:
            assert "executed_at" in step["body"]
        if step["path"] == "/api/cash-flows":
            assert "effective_at" in step["body"]


@pytest.mark.parametrize(
    "url",
    ["", "postgresql://u@db.example.com:5432/x", "postgresql://test@127.0.0.1:5432/x", "postgresql://test@127.0.0.1:55433"],
)
def test_only_the_disposable_cluster_is_accepted(url, monkeypatch):
    monkeypatch.setenv(common.TEST_URL_ENV, url)
    for command in ("export", "compare"):
        with pytest.raises(SystemExit, match="disposable"):
            write_parity.main([command])


def test_comparison_databases_are_named_on_the_same_cluster():
    base = "postgresql://test@127.0.0.1:55433/workbench_test_p12"
    assert write_parity.database_url(base, "p12_parity_go") == "postgresql://test@127.0.0.1:55433/p12_parity_go"


def test_differences_name_the_step_and_the_part():
    step = {"name": "s", "status": 200, "body": {"a": "1.0"}, "changed": {"v3_trades": ["{}"]}}
    assert write_parity.differences([step], [step]) == []
    other = {**step, "body": {"a": "1"}, "changed": {}}
    assert [line.split(":")[0] for line in write_parity.differences([step], [other])] == ["s body", "s v3_trades"]


def test_committed_expectation_is_what_python_does_now(db_url):  # noqa: F811
    expected = json.loads(write_parity.EXPECTED.read_text(encoding="utf-8"))
    assert write_parity.export(db_url) == expected
