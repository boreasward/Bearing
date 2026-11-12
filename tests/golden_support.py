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
from datetime import timedelta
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
    for prefix in sorted({str(scratch), str(scratch.resolve())}, key=len, reverse=True):
        text = text.replace(prefix, "<scratch>")
    return text


SUPPLEMENT_BARS = 300  # calendar-day bars ending at the session; the facts run needs >= 200 per ticker
# Trend slope k per ticker: close_i = 100 * (1 + k * i / 300) (+ a small deterministic wiggle). The ETFs get
# distinct slopes in -0.15..+0.30 so RS, 20-day returns and their ordering carry real numbers; the three seeded
# stocks trend up with a 4% daily range and 2M shares so they pass liquidity/ATR and land in the setup group.
ETF_SLOPES = {
    "SPY": 0.10,
    "QQQ": 0.20,
    "SMH": 0.30,
    "XLK": 0.25,
    "XLV": 0.02,
    "XLY": 0.12,
    "XLP": -0.05,
    "XLE": -0.15,
    "XLF": 0.08,
    "XLI": 0.15,
    "XLB": -0.10,
    "XLU": 0.05,
    "XLRE": -0.02,
    "XLC": 0.18,
}
# Industry groups of the stocks that get bars (the regime needs >= 20 stocks with 200 bars; industry strength
# needs min_group eligible members per group). Slopes come from the index so they stay spread out and reproducible:
# some stocks trend down, which keeps breadth and the setup/trigger split away from 100%.
STOCK_GROUPS = {
    "半导体": ("NVDA", "ADI", "AMAT", "AMD", "AVGO", "INTC", "KLAC", "LRCX"),
    "软件": ("MSFT", "ADBE", "ADSK", "CDNS", "DDOG", "FTNT", "INTU", "PANW"),
    "消费": ("AAPL", "AMZN", "BKNG", "COST", "NFLX", "PEP", "SBUX", "TSLA"),
}
STOCK_SLOPES = {"AAPL": 0.45, "MSFT": 0.35, "NVDA": 0.80}
for _group in STOCK_GROUPS.values():
    for _i, _ticker in enumerate(_group):
        STOCK_SLOPES.setdefault(_ticker, round(-0.3 + ((_i * 37 + len(_group) * 11 + ord(_ticker[0])) % 100) * 0.012, 4))


def trend_bars(slope: float, *, volume: int, daily_range: float, n: int = SUPPLEMENT_BARS) -> list[dict]:
    """Deterministic upward/downward trend bars on consecutive calendar days ending at ``SESSION``."""
    rows = []
    for i in range(n):
        close = round(100 * (1 + slope * i / n) * (1 + (i % 7 - 3) * 0.002), 4)
        rows.append(
            {
                "price_date": fixtures.SESSION - timedelta(days=n - 1 - i),
                "open": close,
                "high": round(close * (1 + daily_range / 2), 4),
                "low": round(close * (1 - daily_range / 2), 4),
                "close": close,
                "adj_close": close,
                "volume": volume,
                "split_factor": 1.0,
            }
        )
    return rows


def _supplement_bars(conn) -> list[str]:
    """Trend bars for the benchmark/sector ETFs and the seeded stocks, so the facts run reaches status ok with
    real RS, returns, regime, breadth and candidates. Done after the export, so the 35 tool payloads never see it."""
    cfg = AssistantConfig(v3=V3Config())
    assert set(ETF_SLOPES) == {"SPY", *cfg.v3.sector_etfs}, "sector_etfs changed: give the new ETF a slope"
    added = []
    for ticker, slope in ETF_SLOPES.items():
        data_repo.store_bars(conn, ticker, trend_bars(slope, volume=1_000_000, daily_range=0.01), now=fixtures.NOW)
        added.append(ticker)
    for ticker, slope in STOCK_SLOPES.items():
        data_repo.store_bars(conn, ticker, trend_bars(slope, volume=2_000_000, daily_range=0.04), now=fixtures.NOW)
        added.append(ticker)
    for group, tickers in STOCK_GROUPS.items():
        for ticker in tickers:
            data_repo.insert_sector_classification(
                conn, {"ticker": ticker, "group": group, "source": "golden", "fetched_at": fixtures.NOW}
            )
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


def dump_tool(payload: Any) -> str:
    """The golden text of one tool payload; ``--write`` and the test compare exactly these bytes."""
    return json.dumps(payload, ensure_ascii=False, indent=2, sort_keys=True) + "\n"


def write(built: dict, directory: Path = GOLDEN) -> None:
    """Record ``built`` under ``directory`` (JSON: ensure_ascii=False, indent=2, sort_keys=True)."""
    tools = directory / "tools"
    tools.mkdir(parents=True, exist_ok=True)
    for stale in tools.glob("*.json"):
        stale.unlink()
    for name, payload in built["tools"].items():
        (tools / f"{name}.json").write_text(dump_tool(payload), encoding="utf-8")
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
