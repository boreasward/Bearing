"""Golden cases of backend/internal/domain/backtest: analysis/backtest.py and analysis/backtest_stats.py.

The backtest reads v3_backtest_bars, whose columns are NUMERIC, so the bars here carry Decimal prices."""
from __future__ import annotations

import random
from datetime import date
from decimal import Decimal

from investment_assistant.analysis import backtest, backtest_stats
from investment_assistant.analysis.signals import SignalParams
from investment_assistant.data.calendar import add_trading_days
from scripts.contracts.golden_inputs import yahoo_bars

_PRICES = ('open', 'high', 'low', 'close', 'adj_close')


def _bars(ticker: str, end: str, count: int) -> list[dict]:
    return [{'price_date': row['price_date'], 'volume': row['volume'], **{k: Decimal(str(row[k])) for k in _PRICES}}
            for row in yahoo_bars(ticker, end, count)]


def _params(**changes) -> tuple[dict, backtest.BacktestParams]:
    params = backtest.BacktestParams(**changes)
    return ({'slippage': params.slippage, 'hold_cap': params.hold_cap, 'control_per_year': params.control_per_year,
             'control_stop_atr': params.control_stop_atr, 'control_seed': params.control_seed,
             'valid_sessions': params.valid_sessions, 'window': params.window}, params)


def _run(ticker: str, bars: list[dict], params: backtest.BacktestParams, start: date | None) -> dict:
    signal_params = SignalParams()
    trades = backtest.ticker_trades(bars, ticker=ticker, signal_params=signal_params, params=params, start=start)
    controls = backtest.control_trades(bars, ticker=ticker, signal_days={row['session'] for row in trades},
                                       signal_params=signal_params, params=params, start=start)
    return {'signal_trades': trades, 'controls': controls}


def _trades(name: str, ticker: str, end: str, count: int, start: date | None = None, **changes) -> dict:
    bars = _bars(ticker, end, count)
    given, params = _params(**changes)
    return {'source': 'analysis.backtest.ticker_trades, control_trades', 'case': name,
            'input': {'ticker': ticker, 'bars': bars, 'params': given, 'start': start},
            'output': _run(ticker, bars, params, start)}


def _draws() -> dict:
    asked = [{'seed': f'20261120:{ticker}:{year}', 'n': n, 'k': k}
             for ticker, year, n, k in (('NVDA', 2024, 200, 4), ('KO', 2025, 22, 4), ('AAPL', 2026, 21, 4),
                                        ('ARM', 2023, 5, 4), ('BRK-B', 2024, 1, 1), ('SPY', 2025, 3, 0),
                                        ('MSFT', 2022, 100, 12), ('JPM', 2021, 70, 12), ('XOM', 2020, 4096, 6))]
    return {'source': 'random.Random(str).sample', 'case': 'backtest.sample.draws', 'input': asked,
            'output': [random.Random(a['seed']).sample(range(a['n']), a['k']) for a in asked]}


def _pool_closes(index: int, length: int) -> list[Decimal]:
    """A made-up series that rises, turns (earlier for the later tickers) and wiggles, so labels and tiers move."""
    out, price = [], Decimal(100 + index)
    for t in range(length):
        step = Decimal('0.30') if t < 225 - index else Decimal(-(index % 5 + 1)) / 4
        price += step + Decimal((t * (index + 3)) % 11 - 5) / 10
        out.append(max(price, Decimal(5)))
    return out


def _market() -> dict:
    length = 270
    days = [date(2025, 6, 2)]
    while len(days) < length:
        days.append(add_trading_days(days[-1], 1))
    industries = ('电子', '消费', '金融', '能源', '材料', None)
    pool = {f'T{i:02d}': _pool_closes(i, length if i % 9 else length - 30) for i in range(24)}
    groups = {f'T{i:02d}': industries[i % 6] for i in range(24)}
    groups['ZZZ'] = '公用'  # a member with no bars at all
    spy = _pool_closes(2, length)
    pool_bars = {t: [{'price_date': d, 'adj_close': c} for d, c in zip(days[length - len(v):], v)]
                 for t, v in pool.items()}
    spy_bars = [{'price_date': d, 'adj_close': c} for d, c in zip(days, spy)]
    asked = [days[i] for i in (5, 25, 60, 120, 199, 205, 225, 232, 240, 248, 256, 262, 269)]
    tiers = backtest.industry_tiers_by_day(pool_bars, spy_bars, groups, asked, min_group=3)
    return {
        'source': 'analysis.backtest.regime_by_day, industry_tiers_by_day', 'case': 'backtest.market.regime_and_tiers',
        'input': {'dates': days, 'pool': pool, 'spy': spy, 'groups': groups, 'days': asked, 'min_group': 3},
        'output': {'regime': backtest.regime_by_day(pool_bars, asked), 'tiers': tiers},
    }


# The columns the statistics read.
_STAT_KEYS = ('ticker', 'session', 'kinds', 'status', 'fill_session', 'exit_reason', 'sessions_held', 'stage', 'r_net',
              'ret5', 'ret10', 'ret20')


def _summary() -> list[dict]:
    trades, controls = [], []
    for ticker, industry in (('NVDA', '电子'), ('AAPL', '电子'), ('KO', '消费'), ('ARM', None)):
        found = _run(ticker, _bars(ticker, '2026-12-04', 2747), _params()[1], None)
        for rows, into in ((found['signal_trades'], trades), (found['controls'], controls)):
            for row in rows:
                # The caller adds the market label and the industry; cycle through every kind of label here.
                regime = ('risk_on', 'neutral', 'risk_off', 'insufficient', None)[(row['session'].day) % 5]
                into.append({**{k: row[k] for k in _STAT_KEYS}, 'regime': regime, 'industry': industry})
    out = []
    for name, minimum in (('backtest.summary.min3', 3), ('backtest.summary.min30', 30),
                          ('backtest.summary.min1000_empty', 1000)):
        summary = backtest_stats.summarize(trades, controls, min_sample=minimum)
        kinds = ('pullback_end', 'range_breakout', 'oversold_base', 'no_such_kind')
        asked = [{'kind': kind, 'regime': regime, 'industry': industry}
                 for kind in kinds
                 for regime in ('risk_on', 'neutral', 'risk_off', 'insufficient', None)
                 for industry in ('电子', '消费', '金融', None)]
        out.append({
            'source': 'analysis.backtest_stats.summarize, pick', 'case': name,
            'input': {'signal_trades': trades, 'controls': controls, 'min_sample': minimum, 'picks': asked},
            'output': {'summary': summary, 'picks': [backtest_stats.pick(summary, **query) for query in asked]},
        })
    return out


def cases() -> list[dict]:
    return [
        _trades('backtest.replay.nvda_2y', 'NVDA', '2026-12-04', 800),
        _trades('backtest.replay.ko_cap_and_start', 'KO', '2025-12-31', 640, start=date(2025, 3, 3), hold_cap=15,
                window=250, control_per_year=12),
        _trades('backtest.replay.short_history_empty', 'ARM', '2024-02-29', 100),
        _trades('backtest.replay.aapl_2020_unfilled_and_skipped', 'AAPL', '2020-12-31', 900),
        # A window this short makes swing points older than the window matter if they were not cut off.
        _trades('backtest.replay.arm_short_window', 'ARM', '2025-06-30', 440, window=65),
        _draws(),
        _market(),
        *_summary(),
    ]
