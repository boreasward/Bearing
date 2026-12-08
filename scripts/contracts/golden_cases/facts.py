"""research/facts: the pure parts of facts/market.py, factors.py, coverage.py and analysis/pool.py.

Outputs that the facts job stores as jsonb are written through core.dbutil._plan_json, the form that reaches the
database (a macro Decimal is normalised there)."""
from __future__ import annotations

import json
from datetime import date, timedelta
from decimal import Decimal

from test_workbench_rules import T, series

from investment_assistant.analysis import pool
from investment_assistant.config import V3Config
from investment_assistant.core.dbutil import _plan_json
from investment_assistant.facts import coverage, factors, market

BASE = 'investment_assistant'
SPY_FLAT = [100.0] * 60


def _case(name, source, given, output):
    return {'source': f'{BASE}.{source}', 'case': name, 'input': given, 'output': output}


def _stored(value):
    return json.loads(_plan_json(value))


def _ramp(target, bars=60):
    return [100.0] * (bars - 20) + [100.0 + (target - 100.0) * k / 20 for k in range(1, 21)]


def _shaped(pairs, shapes):
    """Tickers share a few price series, which the file stores once: ``[[ticker, shape index]]``."""
    out = []
    for ticker, closes in pairs:
        if closes not in shapes:
            shapes.append(closes)
        out.append([ticker, shapes.index(closes)])
    return out


def _market(name, universe, etfs, spy, macro, status):
    """``universe`` and ``etfs`` are lists of pairs: the ETF order shows in the output."""
    output = market.market_view(session=T, universe_bars={t: series(c) for t, c in universe},
                                etf_bars={t: series(c) for t, c in etfs}, spy_bars=series(spy),
                                macro_rows=dict(macro), macro_status=status)
    shapes: list = []
    given = {'session': T, 'universe': _shaped(universe, shapes), 'etfs': _shaped(etfs, shapes), 'spy': series(spy),
             'macro': macro, 'status': status}
    return _case(name, 'facts.market.market_view', {**given, 'shapes': [series(c) for c in shapes]}, _stored(output))


def _industry(name, closes, groups, spy=SPY_FLAT, min_group=3):
    cfg = V3Config(min_group=min_group)
    bars = {t: series(c) for t, c in closes.items()}
    output = factors.industry_strength(bars, series(spy), groups, session=T, cfg=cfg)
    shapes: list = []
    given = {'session': T, 'bars': _shaped(closes.items(), shapes), 'spy': series(spy), 'groups': groups,
             'min_group': min_group}
    return _case(name, 'facts.factors.industry_strength', {**given, 'shapes': [series(c) for c in shapes]},
                 _stored(output))


def _row(family, *, status='success', target_count=0, ok_count=0, failures=(), reason=None, detail=None):
    return {'family': family, 'status': status, 'target_count': target_count, 'ok_count': ok_count,
            'failures': list(failures), 'detail': {'reason': reason} if detail is None else detail}


def _coverage(name, rows, session=None):
    cov = coverage.coverage(rows, session=session)
    return _case(name, 'facts.coverage.coverage', {'rows': rows, 'session': session},
                 {'coverage': cov, 'lines': coverage.coverage_lines(cov)})


def _pool(name, rows):
    try:
        built = pool.from_watchlist(rows)
        output = {'tickers': list(built.tickers), 'core': list(built.core), 'sectors': built.sectors}
    except ValueError as exc:
        output = {'error': str(exc)}
    return _case(name, 'analysis.pool.from_watchlist', rows, output)


def _watch(ticker, status='active', tags=()):
    return {'ticker': ticker, 'status': status, 'tags': list(tags)}


def cases():
    spy = [400.0 + i for i in range(80)]
    rising = [100.0 * 1.01 ** i for i in range(80)]
    falling = [100.0 * 0.99 ** i for i in range(80)]
    short = [50.0 + i * 0.1 for i in range(40)]
    macro = [['T10Y2Y', [{'obs_date': date(2026, 1, 1) + timedelta(days=i), 'value': Decimal('4.100000') + i}
                         for i in range(25)]],
             ['BAMLH0A0HYM2', []]]
    out = [
        _market('facts.market.etf_table', [['U1', [100.0] * 80], ['U2', rising]],
                [['ETF3', short], ['ETF2', falling], ['ETF1', rising], ['ETF0', short[:10]]], spy, macro,
                {'T10Y2Y': 'ok', 'BAMLH0A0HYM2': 'not_configured'}),
        _market('facts.market.risk_on', [[f'U{i:02d}', [100.0 + k * 0.1 for k in range(210)]] for i in range(20)],
                [['QQQ', spy]], spy, [], None),
        _market('facts.market.empty', [], [], [100.0] * 10, [], {}),
    ]
    plan = {'g1': [110.0] * 3, 'g2': [108.0] * 3, 'g3': [106.0, 106.0, 99.0], 'g4': [104.0, 99.0, 99.0],
            'g5': [99.0] * 3, 'g6': [98.0] * 3}
    closes = {f'{g}{i}': _ramp(target) for g, targets in plan.items() for i, target in enumerate(targets)}
    out.append(_industry('facts.factors.six_groups', closes, {ticker: ticker[:2] for ticker in closes}))
    small = {'a1': _ramp(110.0), 'a2': _ramp(109.0), 'b1': _ramp(108.0), 'b2': _ramp(107.0), 'b3': _ramp(106.0),
             'n1': _ramp(105.0)}
    out.append(_industry('facts.factors.small_and_unclassified', small,
                         {'a1': 'small', 'a2': 'small', 'b1': 'big', 'b2': 'big', 'b3': 'big', 'n1': None,
                          'gone': 'big'}))
    tiny = {'t1': _ramp(110.0), 't2': _ramp(109.0), 't3': _ramp(108.0), 't4': [100.0] * 10}
    out.append(_industry('facts.factors.short_member', tiny, {t: 'tiny' for t in tiny}))
    out.append(_industry('facts.factors.short_spy_ties', closes, {ticker: ticker[:2] for ticker in closes},
                         spy=[100.0] * 15))
    out.append(_case('facts.factors.regime_tier', 'facts.factors.regime_tier',
                     ['risk_on', 'neutral', 'risk_off', 'insufficient', 'other'],
                     [factors.regime_tier(x) for x in ('risk_on', 'neutral', 'risk_off', 'insufficient', 'other')]))

    failed = ['AAPL', 'MSFT', 'NVDA', 'TSLA', 'AMD', 'INTC', 'AMZN', 'XLE']
    many = [f'T{i:02d}' for i in range(15)]
    out += [
        _coverage('facts.coverage.merge', [
            _row('bars', target_count=130, ok_count=122, failures=[{'target': t, 'reason': 'timeout'} for t in failed]),
            _row('bars', target_count=8, ok_count=8),
            _row('news', target_count=3, ok_count=1, failures=[{'target': 'NVDA', 'reason': 'timeout'}]),
            _row('news', target_count=1, failures=[{'target': 'NVDA', 'reason': 'again'}])]),
        _coverage('facts.coverage.whole_and_skipped', [
            _row('sec_filings', status='failed', failures=[{'target': '*', 'reason': '登录过期'}]),
            _row('fred', status='skipped', reason='FRED 未配置'),
            _row('universe', status='skipped'),
            _row('zzz', status='skipped', reason=''),
            _row('aaa', target_count=2, ok_count=2),
            _row('fundamentals', target_count=15, failures=[{'target': t, 'reason': 'x'} for t in many]),
            _row('bars', status='failed', failures=[{'target': '*', 'reason': 'down'}])]),
        _coverage('facts.coverage.stale_bars', [
            _row('bars', target_count=4, ok_count=3, failures=[{'target': 'ZZZ', 'reason': 'boom'}], detail={
                'targets': [{'target': 'AAPL', 'ok': True, 'latest': '2026-11-19'},
                            {'target': 'FER', 'ok': True, 'latest': '2026-11-18'},
                            {'target': 'GOOG', 'ok': True, 'latest': '2026-11-18'},
                            {'target': 'ZZZ', 'ok': False, 'latest': None}]})], session=date(2026, 11, 19)),
        _coverage('facts.coverage.none', []),
    ]

    out += [
        _pool('facts.pool.tiers', [_watch('nvda', tags=['Core', ' sector:smh ']), _watch('KO'),
                                   _watch('AMD', status='paused'), _watch('600000.SH'), _watch('NVDA'),
                                   _watch('MSFT', tags=['', 'sector:XLK'])]),
        _pool('facts.pool.empty', [_watch('AMD', status='archived')]),
        _pool('facts.pool.two_sectors', [_watch('A', tags=['sector:XLK', 'sector:QQQ'])]),
        _pool('facts.pool.unknown_sector', [_watch('A', tags=['sector:XLE'])]),
        _pool('facts.pool.too_many', [_watch(f'T{i}') for i in range(101)]),
        _pool('facts.pool.too_many_core', [_watch(f'T{i}', tags=['core']) for i in range(16)]),
    ]
    return out
