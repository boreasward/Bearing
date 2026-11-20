"""Daily bars: fetch from yfinance without auto-adjustment and normalize for storage."""
from __future__ import annotations

import math
from datetime import date, datetime, time, timedelta
from decimal import Decimal
from typing import Any, Callable
from zoneinfo import ZoneInfo

import pandas as pd

from investment_assistant.data import fetch_policy
from investment_assistant.data.calendar import add_trading_days, is_trading_day
from investment_assistant.core.constants import BACKUP_FILL_SESSIONS
from investment_assistant.data import repo
from investment_assistant.data.adapter_types import Rows, Source
from investment_assistant.data.adapter_support import make_adapter, receipt
from investment_assistant.data.sources import stooq

NY = ZoneInfo('America/New_York')
# Daily bars settle after the 16:00 close; one hour of slack also covers 13:00 early closes.
SESSION_SETTLED = time(17, 0)
_SIX = Decimal('0.000001')

# (ticker, start, end_exclusive) -> DataFrame with Open/High/Low/Close/Adj Close/Volume/Stock Splits
HistoryFetcher = Callable[[str, date, date], pd.DataFrame]


class BarsUnavailable(RuntimeError):
    fetch_kind = 'empty'      # an empty answer is not retried (fetch-1 spec §6.1)


def _yfinance_fetcher(ticker: str, start: date, end: date) -> pd.DataFrame:
    import yfinance as yf

    # The shared curl_cffi session, so libcurl's total / connect timeouts apply to every request yfinance makes
    # (cookie, crumb, history), plus a thread-level backstop (fetch-1 spec §6.2 row 1, §6.3).
    def call() -> pd.DataFrame:
        from yfinance.exceptions import YFPricesMissingError, YFTzMissingError

        try:
            return yf.Ticker(ticker, session=fetch_policy.shared_yf_session()).history(
                start=start.isoformat(), end=end.isoformat(), auto_adjust=False, actions=True,
                timeout=fetch_policy.TOTAL_TIMEOUT_S)
        except (YFPricesMissingError, YFTzMissingError):
            # Yahoo answered and had nothing for this ticker / range (the shared session shows yfinance's
            # exceptions, so a transport failure never lands here): the caller's final ``empty``.
            return pd.DataFrame()
        finally:
            # Cached responses would pin this thread's curl handle (see drop_yf_response_cache).
            fetch_policy.drop_yf_response_cache()

    return fetch_policy.hard_deadline(call, seconds=fetch_policy.YF_HARD_DEADLINE_S)


def fetch_history(ticker: str, start: date, end: date, *, fetcher: HistoryFetcher | None = None) -> pd.DataFrame:
    """Bars for [start, end]; OHLC are split-adjusted only, Adj Close is fully adjusted."""
    df = (fetcher or _yfinance_fetcher)(ticker.upper(), start, end + timedelta(days=1))
    if df is None or df.empty:
        raise BarsUnavailable(f'no bars returned for {ticker.upper()} {start}..{end}')
    return df


def _decimal(value: Any) -> Decimal | None:
    if value is None:
        return None
    number = float(value)
    if math.isnan(number) or math.isinf(number):
        return None
    return Decimal(str(number)).quantize(_SIX)


def normalize_history(df: pd.DataFrame) -> tuple[list[dict[str, Any]], list[date]]:
    """Return (rows, skipped_dates). Incomplete rows are skipped, never filled from neighbours."""
    rows: list[dict[str, Any]] = []
    skipped: list[date] = []
    for ts, rec in df.iterrows():
        day = ts.date() if hasattr(ts, 'date') else ts
        values = {key: _decimal(rec.get(col)) for key, col in
                  (('open', 'Open'), ('high', 'High'), ('low', 'Low'), ('close', 'Close'), ('adj_close', 'Adj Close'))}
        volume = rec.get('Volume')
        if any(v is None or v <= 0 for v in values.values()) or volume is None or pd.isna(volume):
            skipped.append(day)
            continue
        split = _decimal(rec.get('Stock Splits', 0))
        rows.append({'price_date': day, **values, 'volume': int(volume),
                     'split_factor': split if split and split > 0 else Decimal('1').quantize(_SIX)})
    return rows, skipped


def latest_closed_session(now: datetime) -> date:
    """Most recent NYSE session whose daily bar has settled at ``now``."""
    if now.tzinfo is None or now.utcoffset() is None:
        raise ValueError('now must be timezone-aware')
    local = now.astimezone(NY)
    today = local.date()
    if is_trading_day(today) and local.time() >= SESSION_SETTLED:
        return today
    return add_trading_days(today, -1)


def last_n_sessions(session, n):
    end = session if is_trading_day(session) else add_trading_days(session, -1)
    return [add_trading_days(end, -offset) for offset in reversed(range(n))]


def fill_from_backup(conn, ticker, *, session, rows, store) -> dict:
    """D46: validate first, then fill only missing NYSE sessions; never revise existing dates."""
    rows = stooq.validate_rows(rows, latest_session=session)
    missing = set(repo.missing_bar_sessions(conn, ticker, last_n_sessions(session, BACKUP_FILL_SESSIONS)))
    selected = {}
    for row in rows:
        day = row['price_date']
        if day in missing:
            selected[day] = {**row, 'adj_close': row['close'] * repo.ratio_from_primary(conn, ticker, day)}
    if not selected:
        return {'inserted': 0, 'existing': 0, 'latest': None}
    return store(conn, [selected[d] for d in sorted(selected)])


def _session_alone(target, session, deps) -> dict | None:
    """The session's bar fetched on its own, or None when that answer is empty or still incomplete."""
    try:
        rows, _ = normalize_history(fetch_history(target, session, session, fetcher=deps.bar_fetcher))
    except BarsUnavailable:
        return None
    return next((row for row in rows if row['price_date'] == session), None)


def _fetch(target, *, session, start, end, deps, now):
    rows, skipped = normalize_history(fetch_history(target, start, end, fetcher=deps.bar_fetcher))
    if start < session <= end and not any(row['price_date'] == session for row in rows):
        # 2026-11-20：多日窗口里最后一天的收盘价偶尔是空的（29 只股票同时出现），单取那一天却是完整的。
        # 只为当天补取一次；仍不完整就照旧缺着，不拿邻日填。
        alone = _session_alone(target, session, deps)
        if alone is not None:
            rows = [*rows, alone]
            skipped = [day for day in skipped if day != session]
    if not rows:
        raise fetch_policy.FetchError('no valid bars', kind='empty')
    older, older_skipped = _older_bars_in_the_new_basis(target, rows, start=start, deps=deps)
    return Rows([*older, *rows], skipped=[*older_skipped, *skipped])


def basis_change(rows, *, known_splits, anchor) -> str | None:
    """Why the bars stored for this ticker are in another share basis than the fetched ``rows``; None when
    they agree.

    ``known_splits`` are the ``(day, factor)`` split events the stored bars already carry; ``anchor`` is the
    stored bar (latest revision) of the oldest fetched date that is stored at all. Two signs, either is enough:

    - a split row the store does not know: the usual shape, the event and the adjusted history arrive together;
    - the anchor's prices, volume or split factor changed: Yahoo adjusts history the evening *before* the split
      takes effect and gives the split row only a day later (SNDK 8-for-1, 2026-11-20). ``adj_close`` alone
      does not count: a dividend rewrites it and leaves the share basis alone.

    With no stored bar to compare with (the ticker comes back after a gap longer than the window) nothing shows
    that the two agree, which is reason enough."""
    for row in rows:
        if row['split_factor'] != 1 and (row['price_date'], row['split_factor']) not in known_splits:
            return f"{row['price_date']} 有库里还没有的拆股行（比例 {row['split_factor'].normalize():f}）"
    if anchor is None:
        return '取回的日期里没有一天是库里已有的，无法核对口径'
    fetched = next(row for row in rows if row['price_date'] == anchor['price_date'])
    if repo.raw_bar_differs(anchor, fetched):
        return f"{anchor['price_date']} 的已存日线与这次取回的不同（开高低收、成交量或拆股比例）"
    return None


def _older_bars_in_the_new_basis(target, rows, *, start, deps):
    """The bars stored before ``start``, fetched again when ``rows`` moved the share basis: ``(rows, skipped)``.

    The daily window only reaches ``HISTORY_DAYS`` back; a split rewrites every earlier date, so the stored
    dates the window no longer covers have to follow in the same store transaction — a read of more bars than
    the window holds (the check-up's 320, the review's 400) would otherwise mix two bases. All or nothing:
    when the older range cannot be had, or comes back without a date that is stored, this raises and the
    target stores nothing at all, so the next run sees the same change and tries again. (Inside the window a
    date Yahoo leaves out one day is fetched again the next; out here this is the only pass.)"""
    with deps.transaction() as conn:
        stored = repo.bar_dates_before(conn, target, start)
        if not stored:
            return [], []
        known = set(repo.split_events(conn, target))
        anchor = repo.oldest_stored_bar(conn, target, [row['price_date'] for row in rows])
    reason = basis_change(rows, known_splits=known, anchor=anchor)
    if reason is None:
        return [], []
    last = start - timedelta(days=1)
    try:
        older, skipped = normalize_history(fetch_history(target, stored[0], last, fetcher=deps.bar_fetcher))
    except BarsUnavailable:
        older, skipped = [], []
    missing = sorted(set(stored) - {row['price_date'] for row in older})
    if missing:
        days = '、'.join(day.isoformat() for day in missing[:5]) + (' 等' if len(missing) > 5 else '')
        raise fetch_policy.FetchError(
            f'重取 {stored[0]}..{last} 缺 {len(missing)} 天（{days}），本次不入库：{reason}', kind='empty')
    return older, skipped


def fetch_backup(target, *, session, start, end, deps, now):
    """Testable D46 source wrapper; intentionally absent from the official sources tuple."""
    with deps.transaction() as conn:
        missing = repo.missing_bar_sessions(conn, target, last_n_sessions(session, BACKUP_FILL_SESSIONS))
    if not missing:
        return []
    rows = stooq.fetch_bars(target, start=min(missing), end=session)
    return [r for r in rows if r['price_date'] in missing]


def _store(conn, rows, *, target, source_id, now):
    return receipt(repo.store_bars(conn, target, rows, now=now, source=source_id), rows, 'price_date')


ADAPTER = make_adapter('bars', '日线', '日线价格与复权数据', 'price_bars',
    (Source('yfinance', _fetch, fetch_policy.FetchPolicy(), '主源复权日线；Stooq spike不可用，未注册'),),
    _store, repo.latest_bar_dates,
    coverage_note='覆盖 = 目标中最新日线等于最近已收盘交易日的数量，其余列为滞后。')
