"""domain/checkup: analysis/checkup.py and analysis/background.py on the fixtures of their tests and real bars."""
from __future__ import annotations

from datetime import date
from decimal import Decimal

from investment_assistant.analysis import background, checkup as module
from investment_assistant.analysis.signals import SignalParams
from investment_assistant.analysis.swings import swing_points
from investment_assistant.derivation.indicators.fiscal import financial_series

from scripts.contracts.golden_inputs import whole_volume, yahoo_bars

import bars_support
import test_background
import test_checkup
import test_signals

BASE = 'investment_assistant.analysis'


def _case(source, name, given, output):
    return {'source': f'{BASE}.{source}', 'case': f'checkup.{name}', 'input': given, 'output': output}


def _check(name, bars):
    return _case('checkup.checkup', f'run.{name}', {'bars': bars}, module.checkup(bars))


def _walk(name, bars, first, step):
    """Trend, sentences and nearest levels every ``step`` sessions: the levels and merges on many shapes."""
    out = []
    for end in range(first, len(bars) + 1, step):
        result = module.checkup(bars[:end])
        out.append({'end': end, 'status': result['status'], 'trend': result['trend'], 'prev': result['prev_trend'],
                    'reasons': result['reasons'], 'nearest': module.nearest(result['levels'], result['close'])})
    return _case('checkup.checkup', f'walk.{name}', {'bars': bars, 'first': first, 'step': step}, out)


def _run_cases():
    make = lambda *a, **kw: whole_volume(bars_support.make_bars(*a, **kw))  # noqa: E731
    shapes = {
        'pullback': whole_volume(bars_support.pullback_bars()),
        'breakout': whole_volume(bars_support.breakout_bars()),
        'oversold': whole_volume(bars_support.oversold_bars()),
        'weakening': whole_volume(bars_support.lower_high_bars()[:30]),
        'break_swing_low': whole_volume(test_signals._break_below_swing_low()[:80]),
        'break_ma50': whole_volume(test_signals._break_below_ma50(3000)[:71]),
        'short_history': make(bars_support.uptrend_closes()[:30]),
        'no_swings': make(bars_support.ramp((0, 100), (70, 170))),
        'empty': [],
        'flat': make(bars_support.uptrend_closes((74, 143), (80, 138))),
        'nvda_real': yahoo_bars('NVDA', '2026-11-30', 260),
        'ko_real': yahoo_bars('KO', '2026-11-30', 260),
    }
    yield from (_check(name, bars) for name, bars in shapes.items())
    yield _walk('walk_6', whole_volume(bars_support.walk_bars(6)), 40, 17)
    yield _walk('aapl_real', yahoo_bars('AAPL', '2026-11-30', 600), 200, 11)


def _level_cases():
    bars = whole_volume(test_checkup._levels_bars())
    levels = module.key_levels(bars, swing_points(bars), atr=Decimal(1), params=SignalParams())
    yield _case('checkup.key_levels', 'levels.gaps_and_big_bar', {'bars': bars, 'atr': Decimal(1), 'close': Decimal(24)},
                {'levels': levels, 'nearest': module.nearest(levels, Decimal(24))})
    unmerged = module.key_levels(bars, swing_points(bars), atr=None, params=SignalParams())
    yield _case('checkup.key_levels', 'levels.no_atr', {'bars': bars, 'atr': None, 'close': Decimal(24)},
                {'levels': unmerged, 'nearest': module.nearest(unmerged, Decimal(24), n=2)})


def _background(name, rows, bars, close):
    quarters = financial_series(rows)
    return _case('background', f'background.{name}', {'rows': rows, 'bars': bars, 'close': close}, {
        'pe': background.ttm_pe(quarters, close=close), 'range': background.pe_range(quarters, bars),
        'growth': background.yoy_growth(quarters)})


def _background_cases():
    year = test_background.fiscal_year
    make = lambda closes, start: whole_volume(bars_support.make_bars(closes, start=start))  # noqa: E731
    two = year(2024, (20, 20, 20, 20), shares=(100, 100, 100)) + year(2025, (25, 25, 25, 25), shares=(100, 100, 100))
    yield _background('range', two, make([15, 16, 17, 18], date(2025, 3, 27)), Decimal(18))
    yield _background('ok', year(2025, (10, 20, 30, 40), shares=(10, 11, 12.5)),
                      make([20, 22, 24], date(2026, 1, 5)), Decimal('50'))
    yield _background('loss', year(2025, (10, -20, 30, -60), shares=(10, 11, 12)),
                      make([20, 22], date(2026, 1, 5)), Decimal('50'))
    yield _background('three_quarters', year(2025, (10, 20, 30, 40), shares=(10, 11, 12), annual=False), [],
                      Decimal('50'))
    yield _background('no_rows', [], [], Decimal('50'))
    growth = (year(2024, (-10, 12, 14, 16), revenue=(100, 110, 120, 130), shares=(7, 7, 7))
              + year(2025, (20, 18, 28, 24), revenue=(150, 121, 180, 169), shares=(7, 7, 3)))
    yield _background('growth', growth, make([31.5, 30.25, 33.75], date(2025, 12, 29)), Decimal('33.75'))


def cases():
    constants = _case('checkup', 'constants', {}, {'trend': module.TREND_TEXT, 'level': module.LEVEL_TEXT,
                                                  'min_bars': module.MIN_BARS})
    return [constants, *_run_cases(), *_level_cases(), *_background_cases()]
