"""The golden files in contracts/golden/ are what the Python pure functions answer today.

Run from the repository root with ``python -m pytest -q scripts/contracts/test_export_golden_execution.py``; no database."""

from __future__ import annotations

import json
from pathlib import Path

from scripts.contracts import export_golden_execution as export_golden

GOLDEN = Path(__file__).resolve().parents[2] / "contracts" / "golden"

EXECUTION = {
    "basis": {"arithmetic", "bars_as_of", "factor_after", "from_json_number", "price_as_of", "texts"},
    "targets": {"adopted_targets", "signal_levels", "tranche_shares"},
    "account": {"build", "ledger", "reconcile", "sizing_snapshot"},
    "plan": {
        "add_trading_days", "close_outcome", "deviations", "earnings_flags", "held_sessions", "holding_check",
        "last_completed_trading_day", "next_action", "nyse_holidays", "pending_check", "rule_levels", "size",
        "split_adjust", "validity",
    },
    "retrospect": {
        "deviation_tags", "hypothetical", "is_week_end", "plan_record", "rule_stats", "validity_window", "week_bounds",
        "weekly_summary",
    },
}


def committed(module: str) -> dict[str, str]:
    return {path.stem: path.read_text(encoding="utf-8") for path in (GOLDEN / module).glob("*.json")}


def test_every_execution_function_has_a_golden_file_with_cases():
    built = export_golden.build()
    for module, functions in EXECUTION.items():
        assert functions <= set(built[module]), module
        for name in functions:
            cases = json.loads(built[module][name])["cases"]
            assert cases, f"{module}/{name} has no case"
            assert len({case["name"] for case in cases}) == len(cases), f"{module}/{name}: case names repeat"


def test_committed_golden_files_match_the_python_functions():
    for module, files in export_golden.build().items():
        assert committed(module) == files, f"re-run: python -m scripts.contracts.export_golden_execution ({module})"


def test_export_is_stable_and_writes_only_the_given_directory(tmp_path):
    export_golden.main(["--output", str(tmp_path)])
    first = {path.relative_to(tmp_path): path.read_bytes() for path in tmp_path.rglob("*.json")}
    export_golden.main(["--output", str(tmp_path)])
    assert first == {path.relative_to(tmp_path): path.read_bytes() for path in tmp_path.rglob("*.json")}
