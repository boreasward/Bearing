"""Cninfo (巨潮资讯) as an A-share data source: the announcement query (primary for announcements) and the disclosure
appointment table (backup for earnings dates).

The query endpoints are POST forms. ``fetch`` is injectable with the shape ``fetch(url, *, data, headers, target) ->
Fetched[bytes] | bytes`` (tests never touch the network). Field names are assumptions taken from the public web
pages; go-live step R3 compares them with real responses, and only the constants and parse functions change if they
differ. A response that does not parse is a ``FetchError`` of kind ``parse``; "no announcement in the window" is an
empty list, which says nothing about the data being missing.
"""
from __future__ import annotations

import threading
import time
from collections.abc import Callable
from datetime import date, datetime
from zoneinfo import ZoneInfo

from investment_assistant.data import fetch_policy
from investment_assistant.data.fetch_policy import FetchError, FetchPolicy, Fetched
from investment_assistant.data.sources.cn_eastmoney import body_bytes, loads_json, main_board_ticker, to_date

SHANGHAI = ZoneInfo("Asia/Shanghai")
MIN_INTERVAL = 0.5
HEADERS = {"User-Agent": ("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 "
                          "(KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36"),
           "Referer": "http://www.cninfo.com.cn/new/commonUrl/pageOfSearch?url=disclosure/list/search",
           "Accept": "application/json, text/javascript, */*; q=0.01", "X-Requested-With": "XMLHttpRequest"}
ANNOUNCEMENT_URL = "http://www.cninfo.com.cn/new/hisAnnouncement/query"
PDF_BASE = "http://static.cninfo.com.cn/"
SCHEDULE_URL = "http://www.cninfo.com.cn/new/information/getPrbookInfo"
ANNOUNCEMENT_PAGE_SIZE = 30
ANNOUNCEMENT_MAX_PAGES = 10
SCHEDULE_PAGE_SIZE = 10          # the endpoint ignores pageSize: every page has 10 rows (checked 2026-11-12)

_LAST: dict[str, float] = {}
_LOCK = threading.Lock()


def post_bytes(url: str, *, data: dict, headers: dict | None = None, target: str,
               policy: FetchPolicy = FetchPolicy(), min_interval: float = MIN_INTERVAL) -> Fetched[bytes]:
    """POST a form under the fetch-1 policy (4xx fails at once, 429 / 5xx / timeouts retry), at least ``min_interval``
    seconds after the previous request of this process."""

    def once() -> bytes:
        with _LOCK:
            wait = _LAST.get("cninfo", 0.0) + min_interval - time.monotonic()
            _LAST["cninfo"] = max(time.monotonic(), _LAST.get("cninfo", 0.0) + min_interval)
        if wait > 0:
            time.sleep(wait)
        session = fetch_policy.policy_session(policy)
        try:
            response = session.post(url, data=data, headers=headers)
            if response.status_code >= 400:
                raise fetch_policy.http_error(response.status_code, f"HTTP {response.status_code}",
                                              retry_after=response.headers.get("Retry-After"))
            return response.content
        finally:
            session.close()

    return fetch_policy.fetch(target, once, policy=policy)


def _post(fetch: Callable | None, url: str, data: dict, *, target: str):
    send = fetch if fetch is not None else post_bytes
    return loads_json(body_bytes(send(url, data=data, headers=HEADERS, target=target)))


def _market(ticker: str) -> tuple[str, str, str]:
    """``(code, organisation id, column)``: the query names the stock as ``code,orgId``."""
    code, board = ticker.split(".")
    return code, f"gs{board.lower()}0{code}", {"SH": "sse", "SZ": "szse"}[board]


def _announced_on(milliseconds) -> date | None:
    if isinstance(milliseconds, bool) or not isinstance(milliseconds, (int, float)) or milliseconds <= 0:
        return None
    return datetime.fromtimestamp(milliseconds / 1000, SHANGHAI).date()


def parse_announcements(payload, *, ticker: str) -> tuple[list[dict], bool]:
    """``(entries, has_more)`` of one result page, entries keyed like ``repo.store_announcements`` (``source='cninfo'``,
    ``ann_key`` = the vendor's announcement id, ``url`` = the PDF link or ``None``, ``category`` = the type name or
    ``None``)."""
    if not isinstance(payload, dict) or "announcements" not in payload:
        raise FetchError(f"巨潮公告查询的响应格式不对（{ticker}）", kind="parse")
    items = payload["announcements"] or []
    if not isinstance(items, list):
        raise FetchError(f"巨潮公告查询的响应格式不对（{ticker}）", kind="parse")
    out = []
    for item in items:
        if not isinstance(item, dict):
            continue
        key, title = str(item.get("announcementId") or "").strip(), str(item.get("announcementTitle") or "").strip()
        day = _announced_on(item.get("announcementTime"))
        if not key or not title or day is None:
            continue
        adjunct = str(item.get("adjunctUrl") or "").strip().lstrip("/")
        category = str(item.get("announcementTypeName") or "").strip()
        out.append({"ticker": ticker, "ann_key": key, "title": title, "category": category or None,
                    "announced_on": day, "url": PDF_BASE + adjunct if adjunct else None, "source": "cninfo"})
    return out, bool(payload.get("hasMore"))


def fetch_announcements(ticker: str, *, since: date, until: date, fetch: Callable | None = None) -> list[dict]:
    """Announcement list entries of ``ticker`` dated in ``[since, until]`` (primary source)."""
    code, org, column = _market(ticker)
    rows, seen = [], set()
    for number in range(1, ANNOUNCEMENT_MAX_PAGES + 1):
        data = {"stock": f"{code},{org}", "tabName": "fulltext", "pageSize": ANNOUNCEMENT_PAGE_SIZE, "pageNum": number,
                "column": column, "category": "", "plate": "", "seDate": f"{since.isoformat()}~{until.isoformat()}",
                "searchkey": "", "secid": "", "sortName": "", "sortType": "", "isHLtitle": "false"}
        page, more = parse_announcements(_post(fetch, ANNOUNCEMENT_URL, data, target=f"announcements:{ticker}"),
                                         ticker=ticker)
        for entry in page:
            if entry["ann_key"] not in seen:
                seen.add(entry["ann_key"])
                rows.append(entry)
        if not more or not page:
            break
    else:
        raise FetchError(f"巨潮公告查询超过 {ANNOUNCEMENT_MAX_PAGES} 页仍有更多，结果不完整（{ticker}）", kind="parse",
                         target=f"announcements:{ticker}")
    return rows


_SCHEDULE_MARKET = {"SH": "shmb", "SZ": "szmb"}      # main boards; the endpoint answers a system error without a ``market``
_SCHEDULE_DATE_KEYS = ("f006d_0102", "f005d_0102", "f004d_0102", "f003d_0102", "f002d_0102")   # actual, 3rd..1st change, first appointment


def parse_schedule(payload) -> tuple[dict[str, date], bool]:
    """``({ticker: latest scheduled disclosure date}, has_next_page)`` of one page of the appointment table (main board only)."""
    if not isinstance(payload, dict) or not (isinstance(payload.get("prbookinfos"), list)
                                              or (payload.get("prbookinfos") is None and "hasNextPage" in payload)):
        raise FetchError("巨潮预约披露表的响应格式不对", kind="parse")
    out = {}
    for row in payload["prbookinfos"] or []:      # a period nobody has scheduled yet answers ``null``
        if not isinstance(row, dict):
            continue
        ticker = main_board_ticker(row.get("seccode"))
        day = next((d for d in (to_date(row.get(key)) for key in _SCHEDULE_DATE_KEYS) if d), None)
        if ticker and day:
            out[ticker] = day
    return out, bool(payload.get("hasNextPage"))


def fetch_ticker_schedule(ticker: str, report_period: date, *, fetch: Callable | None = None) -> date | None:
    """The scheduled disclosure date of one ticker for one report period, or None when the table has no row for it.

    One request per ticker: the endpoint pages 10 rows at a time and ignored every page-number parameter tried on
    2026-11-12 (``pageNum`` and four other names, in the body and in the query string), so the whole table cannot be read;
    ``stockCode`` narrows it to one row."""
    code, _, board = ticker.partition(".")
    market = _SCHEDULE_MARKET.get(board)
    if market is None or main_board_ticker(code) != ticker:
        return None
    data = {"sectionTime": report_period.isoformat(), "firstTime": "", "lastTime": "", "market": market,
            "stockCode": code, "orderClos": "", "isDesc": "false", "pageSize": SCHEDULE_PAGE_SIZE, "pageNum": 1}
    page, _ = parse_schedule(_post(fetch, SCHEDULE_URL, data, target=f"earnings_schedule:{ticker}"))
    return page.get(ticker)


class PerTickerSchedule(dict):
    """A ``{ticker: date}`` view of one report period that asks the vendor per ticker on first use (and remembers the
    answer), so the earnings adapter can treat this backup like a downloaded table."""

    def __init__(self, report_period: date, fetch: Callable | None = None):
        super().__init__()
        self._period, self._fetch, self._asked = report_period, fetch, set()

    def get(self, ticker, default=None):
        if ticker not in self._asked:
            day = fetch_ticker_schedule(ticker, self._period, fetch=self._fetch)
            self._asked.add(ticker)
            if day is not None:
                self[ticker] = day
        return super().get(ticker, default)


def fetch_earnings_schedule(report_period: date, *, fetch: Callable | None = None) -> dict[str, date]:
    """The disclosure appointment table of one report period (backup source), read lazily per ticker."""
    return PerTickerSchedule(report_period, fetch)
