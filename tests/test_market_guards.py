"""Process code must read the market profile instead of hard-coding the US market (v3.4, spec §12.1)."""

import ast
import re
from pathlib import Path

PACKAGE = Path(__file__).resolve().parents[1] / "investment_assistant"

# Modules and directories that may name the US market: the profile itself, the per-market calendars, US-only data
# sources and adapters, the SEC downloader, and config (market defaults).
EXCLUDED = ("core/market.py", "config.py", "data/calendars/", "data/sources/", "data/adapters/", "data/sec/")

# (relative path, token): why a standalone 'SPY' / 'QQQ' / 'nasdaq100' string may stay.
TOKEN_WHITELIST = {
    ("core/constants.py", "SPY"): "BENCHMARK keeps the US benchmark value; existing tests import it",
    ("analysis/screen_rules.py", "QQQ"): "BENCHMARK keeps the US relative-strength benchmark; existing tests import it",
    ("data/market_constants.py", "QQQ"): "SECTOR_ETFS is the existing US collection universe constant",
}
# Standalone-word hits that are prose or field names, not market logic; phase 2 (spec §12.1) rewrites them per market.
PROSE_WHITELIST = {
    ("derivation/indicators/registry.py", "SPY"): "indicator titles 'vs SPY' are display text; per-market titles are phase 2",
    ("derivation/indicators/registry.py", "QQQ"): "indicator title 'vs QQQ' is display text; per-market titles are phase 2",
    ("toolsurface/dispatch.py", "SPY"): "get_market tool description for the agent; per-market descriptions are phase 2",
}

TOKEN_RE = re.compile(r"\b(SPY|QQQ|nasdaq100)\b")


def _docstring_nodes(tree: ast.AST) -> set[int]:
    ids = set()
    for node in ast.walk(tree):
        if isinstance(node, (ast.Module, ast.ClassDef, ast.FunctionDef, ast.AsyncFunctionDef)):
            body = node.body
            if body and isinstance(body[0], ast.Expr) and isinstance(body[0].value, ast.Constant) and isinstance(body[0].value.value, str):
                ids.add(id(body[0].value))
    return ids


def find_violations(source: str, rel: str) -> list[str]:
    tree = ast.parse(source)
    docstrings = _docstring_nodes(tree)
    found: list[str] = []
    for node in ast.walk(tree):
        if isinstance(node, ast.Constant) and isinstance(node.value, str) and id(node) not in docstrings:
            if "America/New_York" in node.value:
                found.append(f"{rel}:{node.lineno}: America/New_York literal")
            for token in sorted(set(TOKEN_RE.findall(node.value))):
                if (rel, token) not in TOKEN_WHITELIST and (rel, token) not in PROSE_WHITELIST:
                    found.append(f"{rel}:{node.lineno}: standalone {token!r} in a string")
        if isinstance(node, ast.ImportFrom) and node.module:
            targets = [node.module, *(f"{node.module}.{alias.name}" for alias in node.names)]
            if rel != "data/calendar.py" and any(t.startswith("investment_assistant.data.calendars") for t in targets):
                found.append(f"{rel}:{node.lineno}: imports data.calendars")
        if isinstance(node, ast.Import) and rel != "data/calendar.py":
            if any(alias.name.startswith("investment_assistant.data.calendars") for alias in node.names):
                found.append(f"{rel}:{node.lineno}: imports data.calendars")
        uses_nyse = (
            (isinstance(node, ast.Name) and node.id == "nyse_holidays")
            or (isinstance(node, ast.Attribute) and node.attr == "nyse_holidays")
            or (isinstance(node, ast.ImportFrom) and any(alias.name == "nyse_holidays" for alias in node.names))
        )
        if uses_nyse and rel != "data/calendar.py":
            found.append(f"{rel}:{node.lineno}: nyse_holidays")
    return found


def _scanned():
    for path in sorted(PACKAGE.rglob("*.py")):
        rel = path.relative_to(PACKAGE).as_posix()
        if not rel.startswith(EXCLUDED):
            yield rel, path


def test_no_hardcoded_us_market_in_process_code():
    found: list[str] = []
    for rel, path in _scanned():
        found += find_violations(path.read_text(encoding="utf-8"), rel)
    assert not found, "\n".join(found)


def test_whitelist_entries_still_needed():
    sources = {rel: path.read_text(encoding="utf-8") for rel, path in _scanned()}
    for rel, token in {**TOKEN_WHITELIST, **PROSE_WHITELIST}:
        assert rel in sources, f"whitelist file is gone: {rel}"
        assert token in sources[rel], f"whitelist entry is stale: {rel} {token}"


def test_guard_catches_new_york_literal():
    assert find_violations('TZ = "America/New_York"\n', "facts/x.py")
    assert not find_violations('TZ = "Asia/Shanghai"\n', "facts/x.py")


def test_guard_catches_calendars_import():
    assert find_violations("from investment_assistant.data.calendars.nyse import is_trading_day\n", "facts/x.py")
    assert find_violations("from investment_assistant.data.calendars import sse\n", "facts/x.py")
    assert find_violations("import investment_assistant.data.calendars.sse\n", "facts/x.py")
    assert not find_violations("from investment_assistant.data.calendars import sse\n", "data/calendar.py")


def test_guard_catches_nyse_holidays_use():
    assert find_violations("from investment_assistant.data.calendar import nyse_holidays\n", "facts/x.py")
    assert find_violations("x = cal.nyse_holidays(2026)\n", "facts/x.py")
    assert not find_violations("x = cal.is_trading_day(d)\n", "facts/x.py")


def test_guard_catches_standalone_market_tokens():
    for snippet in ("B = 'SPY'\n", 'B = "QQQ"\n', "U = ['nasdaq100']\n", 'T = "vs SPY today"\n'):
        assert find_violations(snippet, "facts/x.py"), snippet
    for snippet in ("F = 'spy_ret20'\n", "F = 'SPYDER'\n", "B = benchmark\n", '"""SPY in a docstring"""\n'):
        assert not find_violations(snippet, "facts/x.py"), snippet
