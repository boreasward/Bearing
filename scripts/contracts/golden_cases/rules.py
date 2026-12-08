"""domain/rules: analysis/rules.py. The snapshot cases are built as the deleted tests/_numbers_cases.py built them,
from the constructors still in tests/test_workbench_rules.py."""
from __future__ import annotations

from datetime import date, datetime
from decimal import Decimal
from zoneinfo import ZoneInfo

from investment_assistant.analysis import rules

import test_workbench_rules as t

BASE = 'investment_assistant.analysis.rules'


def _case(function, name, given, output):
    return {'source': f'{BASE}.{function}', 'case': name, 'input': given, 'output': output}


def _precondition(name, bars):
    return _case('precondition', name, {'bars': bars, 'signal_date': t.T}, rules.precondition(bars, t.T))


def _evaluate(name, bars, filings=(), position=None, plan_state=None):
    given = {'ticker': 'NVDA', 'signal_date': t.T, 'bars': bars, 'filings': list(filings), 'position': position,
             'plan_state': plan_state}
    return _case('evaluate', name, given,
                 rules.evaluate('NVDA', t.T, bars, list(filings), position, plan_state=plan_state))


def _precondition_cases():
    yield _precondition('rules.precondition.ok_none', t.series([100] * 250))
    yield _precondition('rules.precondition.insufficient_history', t.series([100] * 150))
    yield _precondition('rules.precondition.missing_signal_bar',
                        t.series([100] * 250, end=t.add_trading_days(t.T, -1)))
    anomalous = t.series([100] * 250)
    for bar in anomalous[-5:]:
        bar['adj_close'] = bar['close'] * 0.5
    yield _precondition('rules.precondition.adjustment_anomaly', anomalous)
    yield _precondition('rules.empty_bars', [])


def _evaluate_cases():
    yield _evaluate('rules.evaluate.earnings_gap_up', t.gap_bars(103, 104),
                    filings=[t.earnings(t.ny(2026, 10, 21, 16, 20))])
    yield _evaluate('rules.evaluate.trend_break', t.series([100 + i * 0.1 for i in range(249)] + [100]))
    yield _evaluate('rules.evaluate.earnings_gap_down', t.gap_bars(97, 96.5),
                    filings=[t.earnings(t.ny(2026, 10, 22, 6, 0))])
    yield _evaluate('rules.evaluate.position_drawdown', t.series([100.0] * 249 + [91.0]), position=t.held(100))
    yield _evaluate('rules.evaluate.new_filing', t.series([100] * 10), filings=[t.earnings(t.ny(2026, 10, 22, 8))])
    yield _evaluate('rules.evaluate.abnormal_move', t.series([100 + (1 if i % 2 else -1) for i in range(249)] + [115]))
    yield _evaluate('rules.evaluate.plan_stop', t.series([100] * 249 + [92]), position=t.held(100),
                    plan_state=t.plan_state(stop=Decimal('95')))
    yield _evaluate('rules.evaluate.plan_target', t.series([100] * 249 + [113]), position=t.held(100),
                    plan_state=t.plan_state())
    # Beyond the snapshot: the branches it does not reach.
    yield _evaluate('rules.unknown_acceptance_time', t.gap_bars(104, 105), filings=[t.earnings(None)])
    yield _evaluate('rules.cost_threshold_boundary', t.series([100.0] * 249 + [92.01]), position=t.held(100))
    yield _evaluate('rules.trailing_drawdown', t.series([100.0] * 240 + [130.0] + [120.0] * 8 + [114.0]),
                    position=t.held(100, opened=date(2026, 9, 1)))
    yield _evaluate('rules.plan_target_already_reached', t.series([100] * 249 + [113]), position=t.held(100),
                    plan_state=t.plan_state(t1_reached=True, mode='trailing', stop=Decimal('111')))
    yield _evaluate('rules.two_filings_one_day', t.wobbly(115), filings=[
        t.earnings(t.ny(2026, 10, 22, 7, 0), items=('8.01',), fid=9),
        {**t.earnings(t.ny(2026, 10, 21, 17, 0), fid=3), 'form': '10-Q'},
        {**t.earnings(t.ny(2026, 10, 22, 7, 0), fid=4), 'form': '4'}])


def _session_cases():
    ny = ZoneInfo('America/New_York')
    moments = [datetime(2026, 10, 21, 16, 20, tzinfo=ny), datetime(2026, 10, 22, 7, 0, tzinfo=ny),
               datetime(2026, 10, 22, 11, 0, tzinfo=ny), datetime(2026, 10, 18, 12, 0, tzinfo=ny),
               datetime(2026, 10, 22, 9, 30, tzinfo=ny), datetime(2026, 10, 22, 16, 0, tzinfo=ny),
               datetime(2026, 11, 26, 8, 0, tzinfo=ny), datetime(2026, 10, 22, 21, 0, tzinfo=ZoneInfo('UTC'))]
    yield _case('earnings_session', 'rules.earnings_session', moments, [rules.earnings_session(m) for m in moments])
    filings = [{'accepted_at': m, 'filing_date': m.date()} for m in moments]
    filings += [{'accepted_at': None, 'filing_date': d} for d in (date(2026, 10, 22), date(2026, 10, 24))]
    yield _case('filing_session', 'rules.filing_session', filings, [rules.filing_session(f) for f in filings])


def cases():
    return [*_precondition_cases(), *_evaluate_cases(), *_session_cases()]
