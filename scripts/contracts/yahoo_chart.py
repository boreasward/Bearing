"""Run a raw Yahoo chart answer through the code the live collector runs: yfinance's history, then normalize_history.

Nothing is fetched. yfinance's data getter is replaced for the duration of one call, so the answer under test is the
given JSON. Used to write the expected output of the Go parser:

    .venv/bin/python -m scripts.contracts.yahoo_chart <chart.json> <expected.json>
"""
from __future__ import annotations

import json
import sys
from datetime import date, timedelta
from pathlib import Path


class _Answer:
    def __init__(self, body: str) -> None:
        self.text = body
        self.status_code = 200

    def json(self):
        return json.loads(self.text)


def history_frame(body: str, *, ticker: str, start: date, end: date):
    """The DataFrame ``bars._yfinance_fetcher`` would get for ``body``; ``end`` is exclusive as there."""
    import yfinance as yf
    from yfinance.base import TickerBase
    from yfinance.data import YfData

    answer = _Answer(body)
    saved = (TickerBase._get_ticker_tz, YfData.get, YfData.cache_get)
    TickerBase._get_ticker_tz = lambda self, *a, **k: 'America/New_York'
    YfData.get = lambda self, *a, **k: answer
    YfData.cache_get = lambda self, *a, **k: answer
    try:
        return yf.Ticker(ticker).history(start=start.isoformat(), end=end.isoformat(), auto_adjust=False, actions=True)
    finally:
        TickerBase._get_ticker_tz, YfData.get, YfData.cache_get = saved


def normalized(body: str, *, ticker: str, start: date, end: date) -> dict:
    """``{"bars": [...], "skipped": [...]}`` in the shape of contracts/yahoo; ``end`` is inclusive."""
    from investment_assistant.data.adapters import bars

    frame = history_frame(body, ticker=ticker, start=start, end=end + timedelta(days=1))
    rows, skipped = bars.normalize_history(frame)
    return {
        'ticker': ticker,
        'start': start.isoformat(),
        'end': end.isoformat(),
        'bars': [{'date': r['price_date'].isoformat(),
                  **{k: f"{r[k]:f}" for k in ('open', 'high', 'low', 'close', 'adj_close')},
                  'volume': r['volume'], 'split_factor': f"{r['split_factor']:f}"} for r in rows],
        'skipped': [day.isoformat() for day in skipped],
    }


def main(argv: list[str]) -> int:
    source, target = Path(argv[0]), Path(argv[1])
    case = json.loads(source.read_text())
    out = normalized(json.dumps(case['answer']), ticker=case['ticker'],
                     start=date.fromisoformat(case['start']), end=date.fromisoformat(case['end']))
    target.write_text(json.dumps(out, indent=2, ensure_ascii=False) + '\n')
    return 0


if __name__ == '__main__':
    raise SystemExit(main(sys.argv[1:]))
