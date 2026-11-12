"""US golden baseline (v3.4 phase 1): the 35 tool payloads of the fixture exporter plus the draft brief of an
offline facts run, recorded BEFORE the market refactoring so later tasks can prove US output stays identical.

``build`` is deterministic after ``normalize``; ``python -m tests.golden_support --write`` (repo root, explicit
disposable test database URL) re-records ``tests/golden/us/``. Only run it on purpose: a changed golden must be
explained by a deliberate behaviour change, never by a refactor.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
from contextlib import contextmanager
from pathlib import Path
from typing import Any
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
GOLDEN = ROOT / "tests" / "golden" / "us"

for _path in (str(ROOT), str(ROOT / "tests")):
    if _path not in sys.path:
        sys.path.insert(0, _path)

from scripts.dev import export_tool_fixtures as fixtures  # noqa: E402

from investment_assistant.config import AssistantConfig, V3Config  # noqa: E402
from investment_assistant.core import tx as core_tx  # noqa: E402
from investment_assistant.data import repo as data_repo  # noqa: E402
from investment_assistant.facts import repo as facts_repo  # noqa: E402
from investment_assistant.facts.job import run_facts  # noqa: E402

# Keys whose values the database generates (timestamps); everything else must be reproducible.
VOLATILE_KEYS: frozenset[str] = frozenset({"created_at", "updated_at"})

VOLATILE = "<volatile>"


def normalize(value: Any) -> Any:
    """Replace the value of every volatile key by a marker, recursively."""
    if isinstance(value, dict):
        return {key: VOLATILE if key in VOLATILE_KEYS else normalize(item) for key, item in value.items()}
    if isinstance(value, list):
        return [normalize(item) for item in value]
    return value


def _scrub(text: str, scratch: Path) -> str:
    """Machine-specific absolute paths must not reach the golden."""
    for prefix in {str(scratch), str(scratch.resolve())}:
        text = text.replace(prefix, "<scratch>")
    return text


SUPPLEMENT_BARS = 300  # calendar-day flat bars ending at the session; the facts run needs >= 200 per ticker


def _supplement_bars(conn) -> list[str]:
    """Flat daily bars for the benchmark/sector ETFs the seed leaves short, so the facts run reaches status ok."""
    cfg = AssistantConfig(v3=V3Config())
    wanted = tuple(dict.fromkeys(("SPY", "QQQ", *cfg.v3.sector_etfs)))
    make_bars = fixtures._test_module("test_v3_tools_plan")._bars
    added = []
    for ticker in wanted:
        have = data_repo.read_bars(conn, ticker, fixtures.SESSION, cutoff_at=fixtures.NOW, limit=SUPPLEMENT_BARS)
        if len(have) < SUPPLEMENT_BARS:
            data_repo.store_bars(conn, ticker, make_bars(SUPPLEMENT_BARS), now=fixtures.NOW)
            added.append(ticker)
    conn.commit()
    return added


def build(conn, scratch: Path) -> dict:
    """``{"tools": {name: normalized payload}, "draft": draft_md}`` on a throwaway workbench schema."""
    scratch.mkdir(parents=True, exist_ok=True)
    tools_dir = scratch / "tools"
    briefs = scratch / "briefs"

    @contextmanager
    def isolated_connection():
        yield conn

    env = {"SEC_USER_AGENT": "fixtures contact@example.invalid"}
    with (
        patch.dict(os.environ, env),
        patch.object(core_tx, "connection", isolated_connection),
    ):
        os.environ.pop("INVESTMENT_ASSISTANT_DATABASE_URL", None)
        os.environ.pop("FRED_API_KEY", None)
        fixtures.export(conn, tools_dir, scratch)
        _supplement_bars(conn)
        cfg = AssistantConfig(v3=V3Config(collect_workers=1, sec_workers=1, briefs_dir=str(briefs)))
        result = run_facts(now=fixtures.NOW, collect=False, cfg=cfg)
        assert result["status"] == "ok", result
        run = facts_repo.latest_run(conn)
        assert run is not None and run["status"] == "ok", run
        draft = run["draft_md"]
    tools = {
        path.stem: normalize(json.loads(_scrub(path.read_text(encoding="utf-8"), scratch)))
        for path in sorted(tools_dir.glob("*.json"))
    }
    return {"tools": tools, "draft": _scrub(draft, scratch)}


def write(built: dict, directory: Path = GOLDEN) -> None:
    """Record ``built`` under ``directory`` (JSON: ensure_ascii=False, indent=2, sort_keys=True)."""
    tools = directory / "tools"
    tools.mkdir(parents=True, exist_ok=True)
    for stale in tools.glob("*.json"):
        stale.unlink()
    for name, payload in built["tools"].items():
        text = json.dumps(payload, ensure_ascii=False, indent=2, sort_keys=True) + "\n"
        (tools / f"{name}.json").write_text(text, encoding="utf-8")
    (directory / "draft.md").write_text(built["draft"], encoding="utf-8")


def _main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true", help="re-record tests/golden/us (manual, on purpose)")
    args = parser.parse_args()
    if not args.write:
        parser.error("nothing to do; pass --write")
    url = os.environ.get("INVESTMENT_ASSISTANT_TEST_DATABASE_URL", "")
    if not url:
        raise SystemExit("explicit test database URL required")
    import tempfile

    import conftest

    migrations = ("014_us_research.sql", *conftest.WORKBENCH_MIGRATIONS)
    with tempfile.TemporaryDirectory(prefix="us-golden-") as scratch:
        generator = conftest._workbench_schema(migrations)
        conn = next(generator)
        try:
            built = build(conn, Path(scratch))
        finally:
            generator.close()
    write(built)
    print(f"recorded {len(built['tools'])} tool payloads and the draft under {GOLDEN}")


if __name__ == "__main__":
    _main()
