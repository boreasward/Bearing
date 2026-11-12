"""The US golden baseline: the 35 chat-tool payloads and the offline draft brief must stay byte-identical
while the market refactoring (v3.4) moves code around. Re-record only on purpose:
``.venv/bin/python -m tests.golden_support --write`` (see tests/golden/us/README.md)."""

import json

import conftest
import golden_support
import pytest

GOLDEN = golden_support.GOLDEN
MIGRATIONS = ("014_us_research.sql", *conftest.WORKBENCH_MIGRATIONS)


@pytest.fixture
def v3_db_factory():
    """Each call yields a fresh throwaway schema (014 + the workbench migrations, as the fixture exporter uses;
    the plain ``v3_db`` lacks 014 and get_fundamentals needs its table); all are dropped when the test ends."""
    generators = []

    def make():
        generator = conftest._workbench_schema(MIGRATIONS)
        generators.append(generator)
        return next(generator)

    yield make
    for generator in reversed(generators):
        generator.close()


def _dump(value):
    return json.dumps(value, sort_keys=True, ensure_ascii=False)


def test_two_builds_are_identical_after_normalization(v3_db_factory, tmp_path):
    first = golden_support.build(v3_db_factory(), tmp_path / "a")
    second = golden_support.build(v3_db_factory(), tmp_path / "b")
    assert _dump(first) == _dump(second)


def test_us_tools_match_golden(v3_db_factory, tmp_path):
    built = golden_support.build(v3_db_factory(), tmp_path)
    golden = {p.stem: p.read_text(encoding="utf-8") for p in sorted(GOLDEN.glob("tools/*.json"))}
    assert sorted(built["tools"]) == sorted(golden)
    for name in sorted(golden):
        # exact text, so 1 vs 1.0 or a changed key order cannot hide behind dict equality
        assert golden_support.dump_tool(built["tools"][name]) == golden[name], name


def test_us_draft_matches_golden(v3_db_factory, tmp_path):
    assert golden_support.build(v3_db_factory(), tmp_path)["draft"] == (GOLDEN / "draft.md").read_text(encoding="utf-8")
