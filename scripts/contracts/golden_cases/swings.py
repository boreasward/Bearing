"""domain/swings: analysis/swings.py on the fixtures of tests/test_swings.py and real bars."""
from __future__ import annotations

from investment_assistant.analysis.swings import swing_low_since, swing_points

from scripts.contracts.golden_inputs import whole_volume, yahoo_bars

import bars_support

BASE = 'investment_assistant.analysis.swings'


def _points(name, bars, k=3):
    return {'source': f'{BASE}.swing_points', 'case': f'swings.points.{name}', 'input': {'bars': bars, 'k': k},
            'output': swing_points(bars, k=k)}


def cases():
    make = lambda **kw: whole_volume(bars_support.make_bars(**kw))  # noqa: E731
    one_high = make(highs=[10, 11, 12, 15, 12, 11, 10])
    out = [
        _points('single_high', one_high),
        _points('unconfirmed', one_high[:6]),
        _points('equal_adjacent_highs', make(highs=[10, 11, 12, 15, 15, 12, 11, 10])),
        _points('single_low', make(lows=[10, 9, 8, 5, 8, 9, 10], highs=[11, 10, 9, 6, 9, 10, 11],
                                   closes=[10.5, 9.5, 8.5, 5.5, 8.5, 9.5, 10.5])),
        _points('k2', make(highs=[10, 11, 12, 15, 12, 11, 10, 11, 12, 14, 12, 11, 10]), k=2),
        _points('empty', []),
        _points('nvda_real', yahoo_bars('NVDA', '2026-11-30', 130)),
    ]
    history = yahoo_bars('AAPL', '2026-11-30', 130)
    asked = [{'since': None, 'k': 3}, {'since': history[0]['price_date'], 'k': 3},
             {'since': history[-40]['price_date'], 'k': 3}, {'since': history[-1]['price_date'], 'k': 3},
             {'since': history[-60]['price_date'], 'k': 2}]
    out.append({'source': f'{BASE}.swing_low_since', 'case': 'swings.low_since', 'input': {'bars': history, 'asked': asked},
                'output': [swing_low_since(history, a['since'], a['k']) for a in asked]})
    return out
