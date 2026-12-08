"""domain/indicators: derivation/indicators (price, breadth, screen metrics and the fiscal series)."""
from __future__ import annotations

from datetime import date, timedelta
from decimal import Decimal

from investment_assistant.derivation.indicators import breadth, fiscal, price, screen_metrics

from scripts.contracts.golden_inputs import yahoo_bars

import test_background
import test_workbench_agent_tools
import test_workbench_plans
import test_workbench_regime

BASE = 'investment_assistant.derivation.indicators'


def _case(source, name, given, output):
    return {'source': f'{BASE}.{source}', 'case': name, 'input': given, 'output': output}


def _indicators(name, bars, spy):
    return _case('price.indicators', name, {'bars': bars, 'spy': spy}, price.indicators(bars, spy))


def _atr(name, bars):
    return _case('price.atr14', name, {'bars': bars}, price.atr14(bars))


def _breadth(name, by_ticker, session):
    return _case('breadth.breadth', name, {'by_ticker': by_ticker, 'session': session},
                 breadth.breadth(by_ticker, session))


def _sector(name, etf, spy, session):
    return _case('breadth.sector_strength', name, {'etf': etf, 'spy': spy, 'session': session},
                 breadth.sector_strength(etf, spy, session))


def _price_cases():
    bars = test_workbench_agent_tools._bars
    ticker = bars([100 + i for i in range(300)])
    ticker[-1]['volume'] = 3000
    yield _indicators('agent.tools.indicators.full_300', ticker, bars([500.0] * 300))
    yield _indicators('agent.tools.indicators.short_120_nulls', bars([100 + i for i in range(120)]), bars([500] * 120))
    yield _indicators('indicators.agent.nvda_real', yahoo_bars('NVDA', '2026-11-30', 260),
                      yahoo_bars('KO', '2026-11-30', 260))
    yield _indicators('indicators.agent.empty', [], [])
    yield _atr('plans.atr14.constant_tr_2', test_workbench_plans._bars(15))
    yield _atr('plans.atr14.fourteen_bars_none', test_workbench_plans._bars(14))
    # _numbers_cases built this with _bars(15, flat=True), a flag the test module no longer has: no range at all.
    flat = [{**bar, 'high': bar['close'], 'low': bar['close']} for bar in test_workbench_plans._bars(15)]
    yield _atr('plans.atr14.flat_zero', flat)
    for symbol in ('AAPL', 'ARM', 'NVDA'):
        yield _atr(f'indicators.atr14.{symbol.lower()}_real', yahoo_bars(symbol, '2026-11-30', 30))


def _screen_cases():
    bars = yahoo_bars('NVDA', '2026-11-30', 260)
    bench = yahoo_bars('KO', '2026-11-30', 61)
    r20, r60 = screen_metrics._ret(bench, 20), screen_metrics._ret(bench, 60)
    yield _case('screen_metrics', 'indicators.screen.nvda_real', {'bars': bars, 'bench': bench}, {
        'ret20': screen_metrics._ret(bars, 20), 'ret60': screen_metrics._ret(bars, 60),
        'ma20': screen_metrics._ma(bars, 20), 'ma50': screen_metrics._ma(bars, 50),
        'ma200': screen_metrics._ma(bars, 200), 'dollar_volume_20': screen_metrics._dollar_volume_20(bars),
        'screen_rs': screen_metrics.screen_rs(bars, r20, r60), 'atr_pct': screen_metrics.atr_pct(bars)})


def _breadth_cases():
    session = test_workbench_regime.SESSION
    _bars = test_workbench_regime._bars
    yield _breadth('regime.breadth.eligibility_by_history',
                   {'A': _bars(120), 'B': _bars(300, closes=[100] * 299 + [50])}, session)
    yield _breadth('regime.breadth.excludes_stale_ticker',
                   {'STALE': _bars(60, end=session - timedelta(days=1)), 'FRESH': _bars(60)}, session)
    yield _breadth('regime.breadth.new_high_and_low',
                   {'H': _bars(300, closes=list(range(1, 301))), 'L': _bars(300, closes=list(range(300, 0, -1)))},
                   session)
    yield _breadth('indicators.breadth.empty', {}, session)
    yield _breadth('indicators.breadth.flat_decimals', {'F': _bars(210, closes=[100.1] * 210)}, session)
    spy_flat = _bars(70, closes=[100] * 70)
    yield _sector('regime.sector_strength.weak', _bars(70, closes=list(range(140, 70, -1))), spy_flat, session)
    yield _sector('regime.sector_strength.strong', _bars(70, closes=list(range(70, 140))), spy_flat, session)
    yield _sector('regime.sector_strength.mixed', _bars(70, closes=[90] * 40 + [100] * 30), spy_flat, session)
    yield _sector('regime.sector_strength.short_history_none', _bars(60), spy_flat, session)


def _macro_cases():
    rows = [{'obs_date': date(2026, 10, 1) + timedelta(days=i), 'value': Decimal('4.10') + Decimal('0.01') * i}
            for i in range(25)]
    for name, given in (('indicators.macro.with_change', list(reversed(rows))),
                        ('indicators.macro.short', rows[:20]), ('indicators.macro.empty', [])):
        yield _case('breadth.macro_view', name, {'rows': given}, breadth.macro_view(given))


def _compact(series):
    """The series without each metric's evidence lists (checked in full by the small cases)."""
    keep = ('value', 'unit', 'basis', 'method', 'missing_reason')
    return [{**row, **{part: {name: {k: m[k] for k in keep} for name, m in row[part].items()}
                       for part in ('metrics', 'ttm')}} for row in series]


def _fiscal_cases():
    year = test_background.fiscal_year
    rows = (year(2024, (10, 12, 14, 16), revenue=(100, 110, 120, 130), shares=(10, 11, 12.5))
            + year(2025, (20, 18, 28, 24), revenue=(150, 121, 180, 169), shares=(10, 11, 12)))
    yield _case('fiscal.financial_series', 'indicators.fiscal.two_years', {'rows': rows, 'limit': 12},
                _compact(fiscal.financial_series(rows)))

    # One quarter with every kind of input: balances, debt components, a restated cumulative figure, an alias
    # conflict. Kept small so that the evidence lists (ids and sources) are compared in full.
    fact = test_background.fact
    small = [fact('revenue', 100, '2025-01-01', '2025-03-31', form='10-Q'),
             fact('revenue', 230, '2025-01-01', '2025-06-30', form='10-Q'),
             fact('revenue', 125, '2025-04-01', '2025-06-30', form='10-Q'),
             fact('cost_of_revenue', 40.5, '2025-04-01', '2025-06-30', form='10-Q'),
             fact('cfo', 30, '2025-01-01', '2025-03-31', form='10-Q'),
             fact('cfo', 70, '2025-01-01', '2025-06-30', form='10-Q'),
             fact('cash_capex', 10, '2025-04-01', '2025-06-30', form='10-Q'),
             fact('operating_income', 25, '2025-04-01', '2025-06-30', form='10-Q'),
             {**fact('operating_income', 26, '2025-04-01', '2025-06-30', form='10-Q'), 'concept': 'Other'},
             fact('eps_diluted', 1.25, '2025-04-01', '2025-06-30', form='10-Q', unit='USD/shares')]
    for metric, opening, closing in (('receivables', 50, 60), ('inventory', 20, 30), ('long_term_debt', 5, 6),
                                     ('short_term_debt', 1, 2), ('short_term_borrowings', 3, 4)):
        for end, value in (('2025-03-31', opening), ('2025-06-30', closing)):
            small.append({**fact(metric, value, None, end, form='10-Q'), 'period_kind': 'instant'})
    yield _case('fiscal.financial_series', 'indicators.fiscal.evidence', {'rows': small, 'limit': 12},
                fiscal.financial_series(small))
    yield _case('fiscal.financial_series', 'indicators.fiscal.empty', {'rows': [], 'limit': 12},
                fiscal.financial_series([]))
    yield _case('fiscal.financial_series', 'indicators.fiscal.limit', {'rows': rows, 'limit': 2},
                _compact(fiscal.financial_series(rows, limit=2)))

    series = fiscal.financial_series(rows)
    quote = {'market_cap': 5000, 'market_cap_verified': True, 'share_class_basis': 'all_common_equity',
             'date': '2027-02-01', 'currency': 'USD', 'source_url': 'https://example.test/quote', 'source_hash': 'q'}
    for name, market in (('indicators.valuation.verified', {'quote': quote}),
                         ('indicators.valuation.unverified', {'quote': {**quote, 'market_cap_verified': False}}),
                         ('indicators.valuation.early_quote', {'quote': {**quote, 'date': '2025-01-01'}})):
        view = fiscal.valuation_view(series, market)
        view = {key: {**value, 'input_ids': len(value['input_ids']), 'sources': len(value['sources'])}
                for key, value in view.items()}
        yield _case('fiscal.valuation_view', name, {'rows': rows, 'market': market}, view)


def _performance_cases():
    def points(start, step, count, level, rise):
        return [{'date': (start + timedelta(days=step * i)).isoformat(), 'adjusted_close': level + rise * i,
                 'source_url': 'https://example.test/bars', 'source_hash': 'b'} for i in range(count)]

    bars = points(date(2025, 6, 1), 5, 80, 100, 0.5)
    bench = points(date(2025, 6, 1), 5, 80, 200, -0.25)
    for name, given, marks in (('indicators.performance.year', bars, {'SPY': bench}),
                               ('indicators.performance.sparse', points(date(2025, 6, 1), 40, 11, 100, 1), {}),
                               ('indicators.performance.empty', [], {})):
        view = fiscal.performance_view(given, marks)
        for window in view['windows'].values():
            for metric in (window['return'], window['max_drawdown'], *window['relative'].values()):
                metric['sources'] = len(metric['sources'])
                metric['input_ids'] = metric['input_ids'][:2]
        yield _case('fiscal.performance_view', name, {'bars': given, 'benchmarks': marks}, view)


def _decimal_cases():
    """The 28-digit Decimal context itself: division, rounded sums and products, quantize and str."""
    pairs = [('28', '14'), ('1', '3'), ('2', '3'), ('100.0', '12.5'), ('50', '8'), ('50', '0.8'), ('-7', '3'),
             ('1', '7'), ('0', '3.50'), ('0.00000012', '3'), ('123456789012345678901234567890', '1'),
             ('9999999999999999999999999999.5', '1'), ('1E+3', '4'), ('12', '1E+2'), ('0.5', '-2'), ('1', '1024'),
             ('316.000000', '100.0'), ('1234567.89', '0.000007')]
    for name, op in (('div', lambda a, b: a / b), ('add', lambda a, b: a + b), ('sub', lambda a, b: a - b),
                     ('mul', lambda a, b: a * b)):
        given = pairs + [('0.3333333333333333333333333333', '13'), ('1234567890123456.789012', '9876543210.987654321')]
        yield _case('_price_math', f'indicators.decimal.{name}', given,
                    [op(Decimal(a), Decimal(b)) for a, b in given])
    quantized = [(value, places) for value in ('1.005', '1.015', '1.025', '-1.005', '-1.025', '2', '2.5', '3.5',
                                               '-0.001', '-0.005', '0.0000005', '10.005', '94.004999', '1E+3')
                 for places in (0, 2, 6)]
    yield _case('_price_math', 'indicators.decimal.quantize', quantized, [
        [Decimal(v).quantize(Decimal(1).scaleb(-p)), Decimal(v).quantize(Decimal(1).scaleb(-p), rounding='ROUND_HALF_UP')]
        for v, p in quantized])
    floats = [0.0, 1.0, 100.0, -2.5, 0.1, 100.1, 1e-4, 1.5e-5, 1e16, 1.2345e17, 123456789.123456, 3.0e-7, 1e15]
    yield _case('_price_math', 'indicators.decimal.from_float', [repr(f) for f in floats],
                [str(Decimal(str(f))) for f in floats])


def cases():
    return [*_decimal_cases(), *_price_cases(), *_screen_cases(), *_breadth_cases(), *_macro_cases(), *_fiscal_cases(),
            *_performance_cases()]
