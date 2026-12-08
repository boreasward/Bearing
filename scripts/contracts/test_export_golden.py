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
                       if p.relative_to(GOLDEN).parts[0] not in {'adapters', *export_golden.EXECUTION})
    assert produced == committed
    changed = [name for name in produced if (tmp_path / name).read_text() != (GOLDEN / name).read_text()]
    assert changed == []


# The 24 numbers_snapshot.json keys whose Python function still exists and belongs to the analysis side
# (contracts/README.md lists where the other 35 went).
SNAPSHOT_CASES = (
    [f'agent.tools.indicators.{n}' for n in ('full_300', 'short_120_nulls')]
    + [f'plans.atr14.{n}' for n in ('constant_tr_2', 'flat_zero', 'fourteen_bars_none')]
    + [f'rules.precondition.{n}' for n in ('ok_none', 'insufficient_history', 'missing_signal_bar',
                                           'adjustment_anomaly')]
    + [f'rules.evaluate.{n}' for n in ('abnormal_move', 'earnings_gap_down', 'earnings_gap_up', 'new_filing',
                                       'plan_stop', 'plan_target', 'position_drawdown', 'trend_break')]
    + [f'regime.breadth.{n}' for n in ('eligibility_by_history', 'excludes_stale_ticker', 'new_high_and_low')]
    + [f'regime.sector_strength.{n}' for n in ('mixed', 'short_history_none', 'strong', 'weak')]
)


def test_every_listed_case_has_a_golden_file():
    files = {p.stem: p.parent.name for p in GOLDEN.rglob('*.json')}
    assert len(SNAPSHOT_CASES) == len(set(SNAPSHOT_CASES)) == 24
    assert [name for name in SNAPSHOT_CASES if name not in files] == []
    for module in ('signals', 'checkup', 'swings', 'backtest'):
        assert len(list((GOLDEN / module).glob('*.json'))) >= 3, module


def analysis_files():
    """The analysis packages' files. The execution packages (export_golden_execution) are about the account by nature;
    their inputs are made-up fixtures, which test_export_golden_execution covers."""
    return [p for p in GOLDEN.rglob('*.json') if p.relative_to(GOLDEN).parts[0] not in export_golden.EXECUTION]


def test_golden_files_carry_no_account_data():
    """No cash, equity or trade records anywhere. The only holding is the made-up one of the rule tests (10 shares at
    100), which rules.evaluate takes as an argument."""
    words = ('"cash_flow', '"equity"', '"positions"', '"executed_at"', '"realized_pnl"', '"account"')
    found = [(p.name, word) for p in analysis_files() for word in words if word in p.read_text()]
    assert found == []
    for path in analysis_files():
        position = json.loads(path.read_text()).get('input')
        position = position.get('position') if isinstance(position, dict) else None
        if '"avg_cost"' in path.read_text():
            assert path.parent.name == 'rules'
            assert (position['quantity'], position['avg_cost']) == ('10', '100'), path.name
