"""Inputs shared by several golden case modules: slices of the real Yahoo bars in contracts/yahoo (public prices)."""
from __future__ import annotations

import json
from datetime import date

from scripts.contracts.common import CONTRACTS

PRICE_FIELDS = ('open', 'high', 'low', 'close', 'adj_close', 'split_factor')


def yahoo_bars(ticker: str, end: str, count: int) -> list[dict]:
    """``count`` bars up to ``end`` in the shape data.repo.read_bars returns (floats, ascending, with ids)."""
    stored = json.loads((CONTRACTS / 'yahoo' / f'bars_{ticker}.json').read_text(encoding='utf-8'))['bars']
    rows = [row for row in stored if row['date'] <= end][-count:]
    return [{'id': i + 1, 'price_date': date.fromisoformat(row['date']), 'volume': int(row['volume']),
             **{key: float(row[key]) for key in PRICE_FIELDS}}
            for i, row in enumerate(rows)]


def whole_volume(bars: list[dict]) -> list[dict]:
    """The check-up fixtures give volume as a Decimal; price_bars.volume is an integer, and so is Go's Bar.Volume."""
    for bar in bars:
        assert bar['volume'] == int(bar['volume'])
    return [{**bar, 'volume': int(bar['volume'])} for bar in bars]
