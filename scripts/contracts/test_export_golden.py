"""The golden exporter: offline, deterministic, and complete."""
from __future__ import annotations

import json
from datetime import date, datetime, timezone
from decimal import Decimal

from scripts.contracts import export_golden
from scripts.contracts.common import golden_account_violations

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
    committed = sorted(str(p.relative_to(GOLDEN)) for p in GOLDEN.rglob('*.json'))
    assert produced == committed
    changed = [name for name in produced if (tmp_path / name).read_text() != (GOLDEN / name).read_text()]
    assert changed == []


def test_file_names_differ_by_more_than_case():
    names = [str(p.relative_to(GOLDEN)) for p in GOLDEN.rglob('*.json')]
    assert len(names) == len({name.lower() for name in names})


def test_the_split_eve_case_refetches_the_older_range():
    from scripts.contracts.golden_cases import adapters

    case = next(c for c in adapters.bars_cases() if c['case'] == 'bars.split_eve_rebases_older_bars')
    assert [bar['date'].isoformat() for bar in case['output']['bars']] == [
        '2026-11-16', '2026-11-17', '2026-11-18', '2026-11-19', '2026-11-20']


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


def test_golden_files_carry_no_account_data():
    """Cash, equity and trade records only in files that say their account is made up. The only other holding is the
    one of the rule tests (10 shares at 100), which rules.evaluate takes as an argument."""
    assert golden_account_violations(GOLDEN) == []
    for path in GOLDEN.rglob('*.json'):
        data = json.loads(path.read_text())
        if data.get('fictional_account') or '"avg_cost"' not in path.read_text():
            continue
        assert path.parent.name == 'rules', path
        position = data['input']['position']
        assert (position['quantity'], position['avg_cost']) == ('10', '100'), path.name


def test_account_check_rejects_undeclared(tmp_path):
    (tmp_path / 'a').mkdir()
    (tmp_path / 'a' / 'x.json').write_text('{"case": "x", "input": {"positions": []}, "output": null}')
    assert golden_account_violations(tmp_path) != []
    (tmp_path / 'a' / 'x.json').write_text(
        '{"case": "x", "fictional_account": true, "input": {"positions": []}, "output": null}')
    assert golden_account_violations(tmp_path) == []


def test_only_the_execution_packages_declare_a_made_up_account():
    declared = {p.relative_to(GOLDEN).parts[0] for p in GOLDEN.rglob('*.json')
                if json.loads(p.read_text()).get('fictional_account')}
    assert declared == {'account', 'basis', 'plan', 'retrospect', 'targets', 'weekly'}  # weekly: an invented week's report


def test_execution_cases_are_one_file_each():
    for module in ('account', 'basis', 'plan', 'retrospect', 'targets'):
        for path in (GOLDEN / module).glob('*.json'):
            data = json.loads(path.read_text())
            assert data['case'] == path.stem and data['source'].startswith('investment_assistant.'), path
            assert ('output' in data) != ('error' in data), path
