"""The database scenarios the Go facts job is checked against (needs a throwaway database)."""
from __future__ import annotations

import os

import pytest

from scripts.contracts import export_scenario_cases

pytestmark = pytest.mark.skipif(not os.environ.get('INVESTMENT_ASSISTANT_TEST_DATABASE_URL'),
                                reason='explicit test database URL required; disposable schema only')


def test_export_writes_the_committed_files(tmp_path):
    export_scenario_cases.export(tmp_path)
    produced = sorted(p.name for p in tmp_path.glob('*.json'))
    assert produced == sorted(p.name for p in export_scenario_cases.TARGET.glob('*.json'))
    committed = export_scenario_cases.TARGET
    assert [n for n in produced if (tmp_path / n).read_text() != (committed / n).read_text()] == []
