"""A-share next report date from the disclosure appointment tables (Eastmoney, backup Cninfo).

The whole table of a report period comes back in one download and is kept in the process by ``(source, report period,
session)``, so asking for every ticker does not download it again. A missing or all-past answer is ``unknown``, never a
fabricated date; the backup only counts when it knows a date (an ``unknown`` from it says nothing about the primary's
failure and must not overwrite a stored date)."""
from __future__ import annotations

import dataclasses

import threading
import time
from datetime import date

from investment_assistant.data import repo
from investment_assistant.data.adapter_support import ONCE, cn_source, make_adapter
from investment_assistant.data.adapter_types import DEFAULT_FALLBACK_KINDS, Source
from investment_assistant.data.fetch_policy import FetchError

_PERIOD_ENDS = ((3, 31), (6, 30), (9, 30), (12, 31))
SUCCESS_TTL_S = 3600        # a downloaded table is reused this long (and only within one session)
FAILURE_TTL_S = 120         # a failed download is not retried by every ticker, but a later manual run retries
_CACHE: dict[tuple, tuple[float, dict | FetchError]] = {}
_LOCK = threading.Lock()
_clock = time.monotonic     # tests replace it


def next_report_periods(session: date) -> list[date]:
    """The latest report period end not after ``session`` and the first strictly after it."""
    ends = sorted(date(year, month, day) for year in (session.year - 1, session.year, session.year + 1)
                  for month, day in _PERIOD_ENDS)
    return [max(d for d in ends if d <= session), min(d for d in ends if d > session)]


def pick_date(schedules: list[dict[str, date]], ticker: str, session: date) -> dict:
    """The earliest scheduled date not before ``session`` across the periods' tables."""
    upcoming = sorted(day for table in schedules if (day := table.get(ticker)) is not None and day >= session)
    if not upcoming:
        return {'status': 'unknown', 'earnings_date': None}
    return {'status': 'known', 'earnings_date': upcoming[0]}


def clear_cache() -> None:
    with _LOCK:
        _CACHE.clear()


def _table(deps, source_name: str, period: date, session: date) -> dict[str, date]:
    key = (source_name, period, session)
    with _LOCK:                 # held while downloading: concurrent tickers wait here and then hit the cache
        hit = _CACHE.get(key)
        if hit is not None and _clock() < hit[0]:
            if isinstance(hit[1], FetchError):
                err = hit[1]
                raise FetchError(str(err), kind=err.kind, status=err.status, attempts=err.attempts, target=err.target)
            return hit[1]
        try:
            table = cn_source(deps, source_name).fetch_earnings_schedule(period)
        except FetchError as exc:
            _CACHE[key] = (_clock() + FAILURE_TTL_S, exc)
            raise
        _CACHE[key] = (_clock() + SUCCESS_TTL_S, table)
        return table


def _answer(source_name, target, session, deps) -> dict:
    return pick_date([_table(deps, source_name, period, session) for period in next_report_periods(session)],
                     target, session)


def _fetch(target, *, session, start, end, deps, now):
    return [_answer('eastmoney', target, session, deps)]


def _cninfo(target, *, session, start, end, deps, now):
    row = _answer('cninfo', target, session, deps)
    if row['status'] != 'known':
        raise FetchError('巨潮预约披露表没有可解析的财报日', kind='empty', target=f'earnings:{target}')
    return [row]


def _store(conn, rows, *, target, source_id, now):
    result = repo.store_earnings(conn, target, rows[0], now=now, source=source_id)
    inserted = result['status'] == 'inserted'
    if inserted:
        latest = now
    else:
        prior = repo.latest_earnings(conn, target, cutoff_at=now)
        assert prior is not None  # unchanged means store_earnings read a visible append-only row at this cutoff
        latest = prior['fetched_at']
    return {'inserted': int(inserted), 'existing': int(not inserted), 'latest': latest}


def _latest(conn, targets, *, cutoff_at):
    return {t: row['fetched_at'] for t in targets
            if (row := repo.latest_earnings(conn, t, cutoff_at=cutoff_at)) is not None}


ADAPTER = dataclasses.replace(make_adapter('earnings', '财报日期', '下一财报日，未知保持unknown', 'earnings_dates',
    (Source('eastmoney', _fetch, ONCE, '东方财富预约披露时间表，整张表按报告期下载一次'),
     Source('cninfo', _cninfo, ONCE, '巨潮预约披露表；备源只在查到日期时算成功')),
    _store, _latest, days=7, coverage_note='覆盖 = 最新财报日答案在 session 前7天内采集。'),
    fallback_kinds=DEFAULT_FALLBACK_KINDS | {'parse'})      # a changed Eastmoney table reads the backup
