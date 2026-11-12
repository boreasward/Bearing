"""Cross-check of the hand-kept SSE calendar against baostock's trading-day calendar (extra information only).

Runs under the A-share market: ``data.calendar`` answers for the current market's table."""
from __future__ import annotations

import logging
from collections.abc import Callable
from datetime import date, datetime, timedelta

import investment_assistant.core.market as market
from investment_assistant.data import calendar

logger = logging.getLogger(__name__)
LOOKBACK_DAYS = 30      # older days have already shaped the stored history; what matters is recent and coming days


def compare_calendars(local: Callable[[date], bool], remote: dict[date, bool], *, start: date, end: date) -> list[date]:
    """The dates in ``[start, end]`` that ``remote`` knows and ``local`` answers differently, ascending."""
    return sorted(day for day, trading in remote.items() if start <= day <= end and local(day) != trading)


def check(now: datetime, *, query: Callable | None = None) -> list[str]:
    """One sentence when baostock and the hand table disagree inside the table's range, else ``[]``. A failure of
    any kind says nothing (and logs one warning): the check must never stop the daily job."""
    try:
        if query is None:
            from investment_assistant.data.cn import baostock_client
            query = baostock_client.query
        covered = calendar.covered_range()
        if covered is None:
            return []
        first, last = covered
        start = max(first, now.astimezone(market.tz()).date() - timedelta(days=LOOKBACK_DAYS))
        rows = query('query_trade_dates', start_date=start.isoformat(), end_date=last.isoformat())
        remote = {date.fromisoformat(row['calendar_date']): row['is_trading_day'] == '1' for row in rows}
        remote = {day: trading for day, trading in remote.items() if first <= day <= last}
        differing = compare_calendars(calendar.is_trading_day, remote, start=start, end=last)
    except Exception as exc:        # noqa: BLE001 - additional information, never a reason to fail
        logger.warning('trading calendar cross-check skipped: %s', type(exc).__name__)
        return []
    if not differing:
        return []
    return [f'交易日历核对：baostock 与手工表在 {differing[0]:%Y-%m-%d} 等 {len(differing)} 天不一致，以手工表为准']
