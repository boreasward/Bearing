"""v3.3.2 removed A-shares and the market profile (spec 2026-11-19 §5.5): no tracked source file may
still name them, and the removed paths must not exist. Offline: reads the files ``git ls-files`` lists."""

import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PATTERN = re.compile(
    r"X-Market|core[./]market|--market\b|/api/markets|baostock|tencent|eastmoney|cninfo|csindex", re.IGNORECASE
)
SCANNED = ("investment_assistant/", "web/src/", "tests/", "scripts/", "config/", "agent/")
SCANNED_FILES = ("requirements.txt", "pyproject.toml")
ALLOWED = ("tests/test_no_a_share_residue.py", "tests/test_migration_039.py")
GONE = (
    "investment_assistant/core/market.py",
    "investment_assistant/data/cn",
    "investment_assistant/data/calendars",
    "web/src/lib/markets.svelte.ts",
    "agent/market-cn.md",
    "config/cn",
    "config/calendars",
    "docs/operations/cn-data-sources.md",
    "docs/knowledge/cn-notes",
)


def _tracked() -> list[str]:
    out = subprocess.run(["git", "ls-files", "-z"], cwd=ROOT, check=True, capture_output=True).stdout
    return [name for name in out.decode().split("\0") if name]


def test_no_a_share_or_market_profile_residue():
    offenders = []
    for name in _tracked():
        if name in ALLOWED or not (name.startswith(SCANNED) or name in SCANNED_FILES):
            continue
        path = ROOT / name
        try:
            text = path.read_text(encoding="utf-8")
        except (UnicodeDecodeError, FileNotFoundError):
            continue
        if PATTERN.search(text):
            offenders.append(name)
    assert offenders == []


def test_removed_paths_are_gone():
    assert [name for name in GONE if (ROOT / name).exists()] == []
