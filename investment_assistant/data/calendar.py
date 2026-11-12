"""Trading-day arithmetic for the current market (``core.market.current().calendar``).

Function names and signatures are the same for every market; the per-market calendars live in ``data/calendars/``.
"""
from __future__ import annotations

from datetime import UTC, date, datetime, timedelta

import investment_assistant.core.market as market
from investment_assistant.data.calendars import nyse, sse
from investment_assistant.data.calendars.nyse import nyse_holidays  # noqa: F401 - re-exported for existing imports
from investment_assistant.data.calendars.sse import CalendarNotCovered  # noqa: F401 - re-exported

_CALENDARS = {"nyse": nyse.is_trading_day, "sse": sse.is_trading_day}


def last_completed_trading_day(now: datetime | None = None) -> date:
    """Conservative cutoff: the current market's session strictly before today's local date.

    Deliberately excludes the entire current session, even after the close. This
    needs no network/early-close schedule and never treats an intraday bar as a
    completed daily close. Early-close dates themselves remain trading sessions.
    """
    current = now if now is not None else datetime.now(UTC)
    if current.tzinfo is None or current.utcoffset() is None:
        raise ValueError("now must be timezone-aware")
    today = current.astimezone(market.tz()).date()
    return add_trading_days(today, -1)


def coverage_notice(today: date, *, warn_days: int) -> str | None:
    """A sentence when the current market's calendar table is close to its end (US: its rules never expire)."""
    if market.current().calendar != "sse":
        return None
    return sse.notice(today, sse.covered_through(), warn_days)


def covered_range() -> tuple[date, date] | None:
    """First and last day the current market's calendar table covers; ``None`` when its rules never expire (US)."""
    if market.current().calendar != "sse":
        return None
    return sse.covered_from(), sse.covered_through()


def is_trading_day(d: date) -> bool:
    return _CALENDARS[market.current().calendar](d)


def add_trading_days(d: date, n: int) -> date:
    if n == 0:
        return d
    step = 1 if n > 0 else -1
    remaining = abs(n)
    cur = d
    while remaining > 0:
        cur = cur + timedelta(days=step)
        if is_trading_day(cur):
            remaining -= 1
    return cur


def trading_days_between(start: date, end: date) -> list[date]:
    if end < start:
        return []
    out: list[date] = []
    cur = start
    while cur <= end:
        if is_trading_day(cur):
            out.append(cur)
        cur += timedelta(days=1)
    return out
