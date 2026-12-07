"""The golden exporter: offline, deterministic, and complete."""
from __future__ import annotations

import json
from datetime import date, datetime, timezone
from decimal import Decimal

from scripts.contracts import export_golden

GOLDEN = export_golden.GOLDEN


def test_normalize_keeps_decimal_text_and_float_numbers():
    value = {'d': Decimal('1.500000'), 'f': 1.5, 'day': date(2026, 1, 2),
             'at': datetime(2026, 1, 2, 3, tzinfo=timezone.utc), 't': (1, 2), 'none': None}
    assert export_golden.normalize(value) == {
        'd': '1.500000', 'f': 1.5, 'day': '2026-01-02', 'at': '2026-01-02T03:00:00+00:00', 't': [1, 2], 'none': None}


def test_dumps_is_valid_json_and_keeps_short_objects_on_one_line():
    value = {'b': [{'price_date': '2026-01-02', 'close': '1'}] * 6, 'a': {'long': ['x' * 80, 'y' * 80]}}
    text = export_golden.dumps(value)
    assert json.loads(text) == value
    assert text.endswith('\n')
    assert '  {"close": "1", "price_date": "2026-01-02"},' in text.splitlines()
    assert text.index('"a"') < text.index('"b"')


def test_export_writes_the_committed_files(tmp_path):
    export_golden.export(tmp_path)
    produced = sorted(str(p.relative_to(tmp_path)) for p in tmp_path.rglob('*.json'))
    committed = sorted(str(p.relative_to(GOLDEN)) for p in GOLDEN.rglob('*.json')
                       if p.relative_to(GOLDEN).parts[0] != 'adapters')
    assert produced == committed
    changed = [name for name in produced if (tmp_path / name).read_text() != (GOLDEN / name).read_text()]
    assert changed == []
