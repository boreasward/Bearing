"""Process code must read the market profile instead of hard-coding the US market (v3.4, spec §12.1)."""

import ast
import re
from pathlib import Path

PACKAGE = Path(__file__).resolve().parents[1] / "investment_assistant"

# Modules and directories that may name the US market: the profile itself, the per-market calendars, US-only data
# sources and adapters, the SEC downloader, and config (market defaults).
EXCLUDED = ("core/market.py", "config.py", "data/calendars/", "data/sources/", "data/adapters/", "data/sec/")

# (relative path, token): (expected number of standalone occurrences in string literals, why they may stay).
# Pinning the count means one more 'SPY' written in these files is caught.
TOKEN_WHITELIST = {
    ("core/constants.py", "SPY"): (1, "BENCHMARK keeps the US benchmark value; existing tests import it"),
    ("analysis/screen_rules.py", "QQQ"): (1, "BENCHMARK keeps the US relative-strength benchmark; existing tests import it"),
    ("data/market_constants.py", "QQQ"): (1, "SECTOR_ETFS is the existing US collection universe constant"),
}
# Standalone-word hits that are prose or field names, not market logic; phase 2 (spec §12.1) rewrites them per market.
PROSE_WHITELIST = {
    ("derivation/indicators/registry.py", "SPY"): (2, "indicator titles 'vs SPY' are display text; per-market titles are phase 2"),
    ("derivation/indicators/registry.py", "QQQ"): (1, "indicator title 'vs QQQ' is display text; per-market titles are phase 2"),
    ("toolsurface/dispatch.py", "SPY"): (1, "get_market tool description for the agent; per-market descriptions are phase 2"),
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


def token_counts(source: str, rel: str) -> dict[str, int]:
    """Standalone SPY / QQQ / nasdaq100 words in non-docstring string literals, counted per token."""
    tree = ast.parse(source)
    docstrings = _docstring_nodes(tree)
    counts: dict[str, int] = {}
    for node in ast.walk(tree):
        if isinstance(node, ast.Constant) and isinstance(node.value, str) and id(node) not in docstrings:
            for token in TOKEN_RE.findall(node.value):
                counts[token] = counts.get(token, 0) + 1
    return counts


def find_violations(source: str, rel: str) -> list[str]:
    tree = ast.parse(source)
    docstrings = _docstring_nodes(tree)
    found: list[str] = []
    for token, count in sorted(token_counts(source, rel).items()):
        expected = {**TOKEN_WHITELIST, **PROSE_WHITELIST}.get((rel, token), (0, ""))[0]
        if count > expected:
            found.append(f"{rel}: standalone {token!r} in strings {count} times, whitelist allows {expected}")
    for node in ast.walk(tree):
        if isinstance(node, ast.Constant) and isinstance(node.value, str) and id(node) not in docstrings:
            if "America/New_York" in node.value:
                found.append(f"{rel}:{node.lineno}: America/New_York literal")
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
    for (rel, token), (expected, _why) in {**TOKEN_WHITELIST, **PROSE_WHITELIST}.items():
        assert rel in sources, f"whitelist file is gone: {rel}"
        actual = token_counts(sources[rel], rel).get(token, 0)
        assert actual == expected, f"whitelist count is stale: {rel} {token} has {actual}, registered {expected}"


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


def test_guard_catches_an_extra_token_in_a_whitelisted_file():
    one = "BENCHMARK = 'SPY'\n"
    two = "BENCHMARK = 'SPY'\nOTHER = 'SPY'\n"
    assert not find_violations(one, "core/constants.py")
    assert find_violations(two, "core/constants.py")
    assert find_violations("X = 'QQQ'\n", "core/constants.py")   # a different token in the same file
