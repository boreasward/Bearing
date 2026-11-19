"""v3.5 replaced the screen / top 5 / pending slots / rotation comparison / research flow with the user
watchlist and check-ups (spec 2026-11-19-v3.5-watchlist-checkup): no tracked source file may still name the
retired tools, parameters or rules, and the removed paths must not exist. Offline: reads the files
``git ls-files`` lists."""

import re
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PATTERN = re.compile(
    r"get_rotation_table|save_rotation|withdraw_rotation|start_research|conclude_research|drop_research"
    r"|get_candidates|continue_plan|revise_plan|pending_cap|free_slots|top_n\b|rotation_cooldown"
    r"|volume_breakout|trend_reclaim"
)
SCANNED = ("investment_assistant/", "web/src/", "agent/", "scripts/", "config/")
ALLOWED = ("tests/test_no_v3_4_flow_residue.py", "web/src/lib/views/tool-catalog.test.ts")
GONE = (
    "investment_assistant/toolsurface/rotation.py",
    "investment_assistant/toolsurface/research.py",
    "investment_assistant/api/routes/research.py",
    "investment_assistant/execution/rotation.py",
    "investment_assistant/execution/research.py",
    "investment_assistant/facts/rotation.py",
    "investment_assistant/facts/rotation_repo.py",
    "investment_assistant/facts/research_repo.py",
    "investment_assistant/facts/research_review.py",
    "investment_assistant/facts/ranking.py",
    "investment_assistant/facts/continuity.py",
    "investment_assistant/analysis/screen_rules.py",
    "tests/test_us_golden.py",
    "tests/golden_support.py",
    "tests/golden",
    "web/src/views/ResearchView.svelte",
    "web/src/views/home/ResearchCard.svelte",
    "web/src/views/home/ResearchCards.svelte",
    "web/src/views/home/RotationRetro.svelte",
    "web/src/views/cards/ResearchSnapshotCard.svelte",
)


def _tracked() -> list[str]:
    out = subprocess.run(["git", "ls-files", "-z"], cwd=ROOT, check=True, capture_output=True).stdout
    return [name for name in out.decode().split("\0") if name]


def test_no_v3_4_flow_residue():
    offenders = []
    for name in _tracked():
        if name in ALLOWED or not name.startswith(SCANNED):
            continue
        path = ROOT / name
        try:
            text = path.read_text(encoding="utf-8")
        except (UnicodeDecodeError, FileNotFoundError):
            continue
        for number, line in enumerate(text.splitlines(), 1):
            if PATTERN.search(line):
                offenders.append(f"{name}:{number}")
    assert offenders == []


def test_removed_paths_are_gone():
    assert [name for name in GONE if (ROOT / name).exists()] == []
