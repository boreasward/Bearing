"""domain/regime: analysis/regime.py (label and the frozen snapshot)."""
from __future__ import annotations

from datetime import date, timedelta
from decimal import Decimal

from investment_assistant.analysis import regime

BASE = 'investment_assistant.analysis.regime'
SESSION = date(2026, 11, 30)


def _bars(closes, end=SESSION):
    n = len(closes)
    return [{'price_date': end - timedelta(days=n - 1 - i), 'adj_close': c} for i, c in enumerate(closes)]


def _snapshot(name, pool, etfs, spy, macro, status):
    """``pool``, ``etfs`` and ``macro`` are lists of pairs: their order shows in ``inputs``. Pool tickers share a few
    price series, which the file stores once."""
    output = regime.snapshot(session=SESSION, pool_bars=dict(pool), etf_bars=dict(etfs), spy_bars=spy,
                             macro_rows=dict(macro), macro_status=status)
    shapes: list = []
    for _, bars in pool:
        if bars not in shapes:
            shapes.append(bars)
    return {'source': f'{BASE}.snapshot', 'case': f'regime.snapshot.{name}',
            'input': {'session': SESSION, 'shapes': shapes,
                      'pool': [[ticker, shapes.index(bars)] for ticker, bars in pool],
                      'etfs': etfs, 'spy': spy, 'macro': macro, 'status': status},
            'output': output}


def cases():
    labels = [{'eligible_200': e, 'pct_200': p200, 'pct_50': p50}
              for e, p200, p50 in ((19, 0.9, 0.9), (20, 0.60, 0.50), (20, 0.60, 0.49), (25, 0.39, 0.29),
                                   (25, 0.39, 0.30), (25, 0.40, 0.10), (40, 0.59, 0.80))]
    out = [{'source': f'{BASE}.label', 'case': 'regime.label', 'input': labels,
            'output': [regime.label(b) for b in labels]}]
    spy = _bars([100.0] * 70)
    rows = [{'obs_date': date(2026, 10, 1) + timedelta(days=i), 'value': Decimal('4.00') + Decimal('0.02') * i}
            for i in range(30)]
    rising = [[f'U{i:02d}', _bars([100.0 + d * 0.1 for d in range(201)])] for i in range(14)]
    falling = [[f'D{i:02d}', _bars([100.0 - d * 0.1 for d in range(201)])] for i in range(8)]
    etfs = [['XLK', _bars([100.0 + d for d in range(70)])], ['XLE', _bars([200.0 - d for d in range(70)])],
            ['XLU', _bars([50.0] * 30)]]
    out.append(_snapshot('risk_on', rising + falling[:6], etfs, spy, [['DGS10', rows], ['DGS2', []]],
                         {'DGS10': 'ok', 'DGS2': 'not_configured'}))
    out.append(_snapshot('risk_off', falling + [[f'E{i:02d}', falling[0][1]] for i in range(12)], etfs, spy, [], None))
    out.append(_snapshot('neutral', rising[:10] + falling[:8] + [['F', rising[0][1]], ['G', falling[0][1]]], [], spy,
                         [], {}))
    out.append(_snapshot('insufficient', rising[:3], etfs, [], [['DGS10', rows[:5]]], None))
    return out
