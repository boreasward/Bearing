"""The brief cases the Go renderer is checked against."""
from __future__ import annotations

from scripts.contracts import export_brief_cases


def test_export_writes_the_committed_files(tmp_path):
    export_brief_cases.export(tmp_path)
    produced = sorted(p.name for p in tmp_path.glob('*.json'))
    assert produced == sorted(p.name for p in export_brief_cases.TARGET.glob('*.json'))
    assert [n for n in produced if (tmp_path / n).read_text() != (export_brief_cases.TARGET / n).read_text()] == []
