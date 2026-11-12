"""SSE (Shanghai Stock Exchange) trading calendar read from config/calendars/sse.json.

The table lists the weekday closures of the covered years only. Weekends never trade (makeup working Saturdays are not
trading days on the exchange). A date outside the covered range is neither a trading day nor a holiday: it raises
CalendarNotCovered, so callers see "the calendar needs updating" instead of a silent wrong answer.
"""
from __future__ import annotations

import json
from datetime import date
from functools import lru_cache
from pathlib import Path

TABLE_PATH = Path(__file__).resolve().parents[3] / "config" / "calendars" / "sse.json"


class CalendarNotCovered(ValueError):
    """The trading calendar does not cover the requested date."""


@lru_cache(maxsize=1)
def _table() -> tuple[date, date, frozenset[date]]:
    raw = json.loads(TABLE_PATH.read_text(encoding="utf-8"))
    return (
        date.fromisoformat(raw["covered_from"]),
        date.fromisoformat(raw["covered_through"]),
        frozenset(date.fromisoformat(day) for day in raw["closed"]),
    )


def covered_through() -> date:
    return _table()[1]


def is_trading_day(d: date) -> bool:
    first, last, closed = _table()
    if not first <= d <= last:
        raise CalendarNotCovered(f"calendar_not_covered: 交易日历未更新到 {d.year} 年")
    if d.isoweekday() >= 6:
        return False
    return d not in closed
