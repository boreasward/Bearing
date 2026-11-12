"""Shenwan level-1 industry per stock: the published stock-classification workbook, downloaded once per day.

``parse_sw_table`` is pure: the level-1 industry is looked up from the leading digits of the industry code in
``config/cn/sw_industry_names.json`` (``prefix_length`` and ``level1_by_prefix``; the prefix mapping and the file's
column names are unverified assumptions, go-live step R3).
"""
from __future__ import annotations

import io
import json
import re
import threading
import time
import warnings
from datetime import date
from pathlib import Path

from urllib3.exceptions import InsecureRequestWarning

import investment_assistant.core.market as market
from investment_assistant.data import fetch_policy
from investment_assistant.data.cn import net
from investment_assistant.data.fetch_policy import FetchError

URL = 'https://www.swsresearch.com/swindex/pdf/SwClass2021/StockClassifyUse_stock.xls'     # checked 2026-11-12 (R3)
HEADERS = {'User-Agent': ('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) '
                          'Chrome/124.0.0.0 Safari/537.36'),
           'Referer': 'https://www.swsresearch.com/'}      # without a browser User-Agent the site answers HTTP 508
NAMES_PATH = Path(__file__).resolve().parents[3] / 'config' / 'cn' / 'sw_industry_names.json'
STOCK_KEY, CODE_KEY, SINCE_KEY, UPDATED_KEY = '股票代码', '行业代码', '计入日期', '更新日期'
FAILURE_MEMORY_S = 600          # a failed download is not retried by every ticker for this long

_CHINESE_HEAD = re.compile(r'^[一-鿿]+')
_CACHE: dict = {}               # {'day': date, 'table': dict} or {'day': date, 'error': FetchError, 'at': float}
_LOCK = threading.Lock()
_monotonic = time.monotonic     # tests replace it



def load_names(path: Path | None = None) -> dict:
    return json.loads(Path(path or NAMES_PATH).read_text(encoding='utf-8'))


def _stock(raw) -> str | None:
    digits = str(raw or '').strip().upper().split('.')[0]
    if digits.isdigit() and len(digits) < 6:
        digits = digits.zfill(6)
    try:
        with market.use('cn'):
            return market.normalize_ticker(digits)
    except ValueError:
        return None


def parse_sw_table(rows: list[dict], names: dict) -> dict[str, tuple[str, str]]:
    """``{ticker: (industry code, level-1 name)}`` for the main-board stocks whose current code has a known level-1 prefix.

    The real file keeps every classification a stock ever had (one row per ``计入日期``): the row with the latest
    ``计入日期`` (then the latest ``更新日期``) is the current one. Other boards, empty or unknown codes and the footnote
    rows are left out."""
    by_prefix = names['level1_by_prefix']
    length = int(names.get('prefix_length') or len(next(iter(by_prefix))))
    current: dict[str, tuple[tuple[str, str], str]] = {}
    for row in rows:
        ticker = _stock(row.get(STOCK_KEY))
        code = str(row.get(CODE_KEY) or '').strip()
        if ticker is None or not code:
            continue
        order = (str(row.get(SINCE_KEY) or '').strip(), str(row.get(UPDATED_KEY) or '').strip())
        if ticker not in current or order > current[ticker][0]:
            current[ticker] = (order, code)
    table: dict[str, tuple[str, str]] = {}
    for ticker, (_, code) in current.items():
        level1 = by_prefix.get(code[:length]) if len(code) >= length else None
        if level1 is not None:
            table[ticker] = (code, level1)
    return table


def _relaxed_session(policy):
    """A session that does not verify the certificate of this host.

    Reason: Python's requests cannot build a trusted chain for www.swsresearch.com (the certificate chain the site
    serves is not accepted by the CA bundle), so the download fails with an SSL error. Only this module uses it, and
    only for the one classification file, whose content is checked by ``parse_sw_table`` and the main-board filter.
    Checked on 2026-11-12: with certificate verification on, requests still fails with an SSL error for this host."""
    session = fetch_policy.policy_session(policy)
    session.verify = False
    return session


def _read_table(content: bytes) -> list[dict]:
    import pandas

    engine = 'openpyxl' if content[:2] == b'PK' else 'xlrd'
    try:
        frame = pandas.read_excel(io.BytesIO(content), engine=engine, dtype=str)
    except Exception as exc:        # noqa: BLE001 - xlrd / openpyxl / pandas raise many types for a file that is not a sheet
        raise FetchError(f'Shenwan table cannot be read: {type(exc).__name__}', kind='parse') from None
    frame.columns = [(_CHINESE_HEAD.match(str(c).strip()) or [str(c).strip()])[0] for c in frame.columns]
    return frame.fillna('').to_dict('records')


def fetch_sw_table(*, today: date, fetch=net.get_bytes) -> dict:
    """The parsed table (see ``parse_sw_table``), downloaded once per ``today`` for the whole process.

    Callers share one download under a lock; a failure is remembered for ``FAILURE_MEMORY_S`` so a per-ticker loop
    does not repeat it."""
    with _LOCK:
        cached = _CACHE
        if cached.get('day') == today:
            if 'table' in cached:
                return cached['table']
            if _monotonic() - cached['at'] < FAILURE_MEMORY_S:
                error = cached['error']
                raise FetchError(str(error), kind=error.kind, status=error.status, attempts=error.attempts)
        try:
            with warnings.catch_warnings():       # the unverified-request warning is silenced for this download only
                warnings.simplefilter('ignore', InsecureRequestWarning)
                content = fetch(URL, headers=HEADERS, target='sw-stock-classify', session_factory=_relaxed_session,
                                min_interval=1.0).value
            table = parse_sw_table(_read_table(content), load_names())
            if not table:
                raise FetchError('Shenwan table has no main-board stock with a known level-1 industry code', kind='parse')
        except FetchError as exc:
            _CACHE.clear()
            _CACHE.update(day=today, error=exc, at=_monotonic())
            raise
        _CACHE.clear()
        _CACHE.update(day=today, table=table)
        return table
