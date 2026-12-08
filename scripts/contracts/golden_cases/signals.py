"""domain/signals: analysis/signals.py on the fixtures of tests/bars_support.py, test_signals.py and real bars."""
from __future__ import annotations

from dataclasses import asdict

from investment_assistant.analysis.signals import (
    BUY_KINDS, HOLD_KINDS, SIGNAL_TEXT, Series, SignalParams, signals_at, signals_on,
)

from scripts.contracts.golden_inputs import whole_volume, yahoo_bars

import bars_support

BASE = 'investment_assistant.analysis.signals'


def _on(name, bars, *, overrides=None, repeat_since=None):
    params = SignalParams(**(overrides or {}))
    return {'source': f'{BASE}.signals_on', 'case': f'signals.on.{name}',
            'input': {'bars': bars, 'overrides': overrides or {}, 'repeat_since': repeat_since},
            'output': signals_on(bars, params=params, repeat_since=repeat_since)}


def _every_session(name, bars, first):
    """What signals_at and trend say on every session from ``first``: the broad check of every branch."""
    series = Series(bars, SignalParams())
    found = [{'t': t, 'signals': signals_at(series, t)} for t in range(first, len(bars))]
    return {'source': f'{BASE}.signals_at', 'case': f'signals.every_session.{name}',
            'input': {'bars': bars, 'first': first},
            'output': {'trend': ''.join(series.trend(t)[0] for t in range(first, len(bars))),
                       'found': [item for item in found if item['signals']]}}


def cases():
    shapes = {
        'pullback_end': bars_support.pullback_bars(),
        'pullback_end_waited': bars_support.pullback_bars(wait=4),
        'pullback_end_low_too_old': bars_support.pullback_bars(wait=5),
        'range_breakout': bars_support.breakout_bars(),
        'range_breakout_far_stop': bars_support.breakout_bars(drift=3, close=108),
        'oversold_base': bars_support.oversold_bars(),
        'weakening': bars_support.lower_high_bars()[:30],
        'weakening_heavy_volume': bars_support.lower_high_bars(run_up_volume=1600)[:30],
    }
    out = [_on(name, whole_volume(bars)) for name, bars in shapes.items()]
    falling = whole_volume(bars_support.make_bars(bars_support.ramp(
        *bars_support.UPTREND_HEAD, (74, 155), (79, 135), (80, 140), (82, 142), (83, 133))))
    out.append(_on('trend_break', falling[:80]))
    out.append(_on('trend_break_repeat_swallowed', falling))
    out.append(_on('trend_break_repeat_since', falling, repeat_since=falling[80]['price_date']))
    out.append(_on('empty', []))
    out.append(_on('too_short', whole_volume(bars_support.make_bars(list(range(100, 114))))))
    out.append(_on('overrides', whole_volume(bars_support.breakout_bars(volume=1300)),
                   overrides={'breakout_volume_ratio': 1.2, 'stop_buffer_atr': '0.5', 'no_repeat_sessions': 3}))
    out.append(_every_session('walk_6', whole_volume(bars_support.walk_bars(6)), 0))
    out.append(_every_session('walk_14', whole_volume(bars_support.walk_bars(14)), 320))
    out.append(_every_session('nvda_real', yahoo_bars('NVDA', '2026-11-30', 600), 200))
    out.append({'source': f'{BASE}.SignalParams', 'case': 'signals.constants', 'input': {},
                'output': {'params': asdict(SignalParams()), 'buy': BUY_KINDS, 'hold': HOLD_KINDS, 'text': SIGNAL_TEXT}})
    return out
