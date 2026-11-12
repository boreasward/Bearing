"""Eastmoney (东方财富) as an A-share data source: news search, earnings schedule, three statements, treasury yields,
announcement list and the suspension table.

Parsers are pure functions of the decoded response. The fetchers take an injectable ``fetch`` with the signature of
``data.cn.net.get_bytes`` (``fetch(url, *, params, headers, target) -> Fetched[bytes] | bytes``), so tests never touch
the network. Every vendor field name below is an assumption taken from the public web pages; go-live step R3
compares them with real responses and only the constants and parse functions change when they differ. These
interfaces are unofficial and may change or throttle at any time: a response that does not parse is a ``FetchError``
of kind ``parse``, never an empty result.
"""
from __future__ import annotations

import hashlib
import html
import json
import re
import time
from collections.abc import Callable, Iterable
from datetime import UTC, date, datetime, timedelta
from decimal import Decimal
from functools import partial
from zoneinfo import ZoneInfo

from investment_assistant.data.adapter_types import Rows
from investment_assistant.data.calendars import sse
from investment_assistant.data.cn import net
from investment_assistant.data.fetch_policy import FetchError

SHANGHAI = ZoneInfo("Asia/Shanghai")
MIN_INTERVAL = 0.5                      # seconds between two requests to one eastmoney host
HEADERS = {"User-Agent": ("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 "
                          "(KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36"),
           "Referer": "https://data.eastmoney.com/", "Accept": "application/json, text/javascript, */*"}

NEWS_URL = "https://search-api-web.eastmoney.com/search/jsonp"
DATACENTER_URL = "https://datacenter-web.eastmoney.com/api/data/v1/get"
ANNOUNCEMENT_URL = "https://np-anotice-stock.eastmoney.com/api/security/ann"
ANNOUNCEMENT_LINK = "https://data.eastmoney.com/notices/detail/{code}/{art_code}.html"
PAGE_SIZE = 500
MAX_PAGES = 20
ANNOUNCEMENT_PAGE_SIZE = 100
ANNOUNCEMENT_MAX_PAGES = 5

# (statement kind, datacenter report name, vendor field -> metric key of data.cn.financials)
STATEMENT_REPORTS = (
    ("income", "RPT_DMSK_FN_INCOME", {"TOTAL_OPERATE_INCOME": "revenue", "OPERATE_PROFIT": "operating_income",
                                      "NETPROFIT": "net_income", "PARENT_NETPROFIT": "net_income_parent"}),
    ("balance", "RPT_DMSK_FN_BALANCE", {"TOTAL_ASSETS": "assets", "TOTAL_LIABILITIES": "liabilities",
                                        "TOTAL_PARENT_EQUITY": "equity_parent", "MONETARYFUNDS": "cash",
                                        "LONG_LOAN": "long_term_debt", "BOND_PAYABLE": "bonds_payable"}),
    ("cashflow", "RPT_DMSK_FN_CASHFLOW", {"NETCASH_OPERATE": "operating_cash_flow",
                                          "NETCASH_INVEST": "investing_cash_flow",
                                          "NETCASH_FINANCE": "financing_cash_flow"}),
)
SCHEDULE_REPORT = "RPT_PUBLIC_BS_APPOIN"
YIELD_REPORT = "RPTA_WEB_TREASURYYIELD"
YIELD_2Y, YIELD_10Y = "EMM00588704", "EMM00166466"          # the 2-year and 10-year columns of the yield table
SUSPEND_REPORT = "RPT_CUSTOM_SUSPEND_DATA_INTERFACE"        # checked 2026-11-12: the report answers per DATETIME only
EMPTY_RESULT_CODE = 9201                                      # "返回数据为空": a table with no row, not an error

_MAIN_BOARD = {"600": "SH", "601": "SH", "603": "SH", "605": "SH", "000": "SZ", "001": "SZ", "002": "SZ", "003": "SZ"}
_JSONP = re.compile(r"^\s*[\w$.]+\s*\((.*)\)\s*;?\s*$", re.DOTALL)
_HIGHLIGHT = re.compile(r"</?em>", re.IGNORECASE)


def main_board_ticker(code) -> str | None:
    """``600089`` -> ``600089.SH`` for a main-board code (Shanghai 600/601/603/605, Shenzhen 000/001/002/003);
    anything else (ChiNext, STAR, Beijing, malformed) is ``None``."""
    text = str(code or "").strip()
    suffix = _MAIN_BOARD.get(text[:3]) if re.fullmatch(r"\d{6}", text) else None
    return f"{text}.{suffix}" if suffix else None


def _fetcher(fetch: Callable | None) -> Callable:
    return fetch if fetch is not None else partial(net.get_bytes, min_interval=MIN_INTERVAL)


def body_bytes(result) -> bytes:
    value = getattr(result, "value", result)
    return value.encode("utf-8") if isinstance(value, str) else value


def _get(fetch: Callable | None, url: str, params: dict, *, target: str) -> bytes:
    return body_bytes(_fetcher(fetch)(url, params=params, headers=HEADERS, target=target))


def loads_json(raw: bytes | str):
    text = raw if isinstance(raw, str) else net.decode(raw)
    try:
        return json.loads(text, parse_float=Decimal)
    except ValueError:
        raise FetchError("东方财富的响应不是 JSON", kind="parse") from None


def to_date(value) -> date | None:
    try:
        return date.fromisoformat(str(value)[:10])
    except ValueError:
        return None


def _iso(value) -> str | None:
    day = to_date(value)
    return day.isoformat() if day else None


# ---------------------------------------------------------------- data center tables

def parse_table(payload) -> tuple[list[dict], int]:
    """``(rows, pages)`` of one datacenter response; a table with no row (the vendor's "返回数据为空") is ``([], 0)``."""
    if not isinstance(payload, dict):
        raise FetchError("东方财富数据中心的响应格式不对", kind="parse")
    result = payload.get("result")
    if result is None:
        if payload.get("code") == EMPTY_RESULT_CODE:
            return [], 0
        raise FetchError(f"东方财富数据中心报错：{str(payload.get('message') or payload.get('code'))[:80]}", kind="parse")
    data = result.get("data") if isinstance(result, dict) else None
    if not isinstance(data, list):
        raise FetchError("东方财富数据中心的响应缺少 data", kind="parse")
    pages = result.get("pages")
    return [row for row in data if isinstance(row, dict)], pages if isinstance(pages, int) else 1


def _table(fetch, report: str, *, target: str, flt: str | None, sort: str, order: int = -1,
           extra: dict | None = None) -> tuple[list[dict], list[bytes]]:
    """Every page of one report as ``(rows, raw page bytes)``."""
    rows, raws = [], []
    for number in range(1, MAX_PAGES + 1):
        params = {"reportName": report, "columns": "ALL", "pageNumber": number, "pageSize": PAGE_SIZE,
                  "sortColumns": sort, "sortTypes": order, "source": "WEB", "client": "WEB", **(extra or {})}
        if flt:
            params["filter"] = flt
        raw = _get(fetch, DATACENTER_URL, params, target=target)
        page, pages = parse_table(loads_json(raw))
        raws.append(raw)
        rows.extend(page)
        if number >= pages:
            break
    else:
        raise FetchError(f"东方财富 {report} 超过 {MAX_PAGES} 页仍未取完，结果不完整", kind="parse", target=target)
    return rows, raws


# ---------------------------------------------------------------- news

def parse_news(text: str, *, ticker: str) -> tuple[list[dict], int]:
    """The search endpoint's JSONP -> ``(items, skipped)``. Highlight markup is removed from the title, the time (Shanghai
    wall clock) becomes an aware UTC datetime, an item without title or link is skipped (and counted)."""
    found = _JSONP.match(text or "")
    if found is None:
        raise FetchError(f"东方财富搜索的响应不是 JSONP（{ticker}）", kind="parse")
    payload = loads_json(found.group(1))
    if not isinstance(payload, dict) or payload.get("code") not in (0, None):
        raise FetchError(f"东方财富搜索报错（{ticker}）", kind="parse")
    articles = (payload.get("result") or {}).get("cmsArticleWebOld") if isinstance(payload.get("result"), dict) else None
    if not isinstance(articles, list):
        raise FetchError(f"东方财富搜索的响应缺少文章列表（{ticker}）", kind="parse")
    items, skipped = [], 0
    for entry in articles:
        title = html.unescape(_HIGHLIGHT.sub("", str(entry.get("title") or ""))).strip() if isinstance(entry, dict) else ""
        url = str(entry.get("url") or "").strip() if isinstance(entry, dict) else ""
        if not title or not url.startswith(("http://", "https://")):
            skipped += 1
            continue
        media = entry.get("mediaName")
        items.append({"source": "eastmoney", "title": title, "url": url,
                      "publisher": media.strip() if isinstance(media, str) and media.strip() else None,
                      "published_at": _news_time(entry.get("date"))})
    return items, skipped


def _news_time(value) -> datetime | None:
    text = str(value or "").strip()
    for pattern in ("%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M"):
        try:
            return datetime.strptime(text, pattern).replace(tzinfo=SHANGHAI).astimezone(UTC)
        except ValueError:
            continue
    return None


def fetch_news(ticker: str, *, count: int = 20, fetch: Callable | None = None) -> Rows:
    """The news items of ``ticker`` as ``Rows`` (``facts``: raw item count and skipped count)."""
    code = ticker.split(".")[0]
    param = {"uid": "", "keyword": code, "type": ["cmsArticleWebOld"], "client": "web", "clientType": "web",
             "clientVersion": "curr", "param": {"cmsArticleWebOld": {
                 "searchScope": "default", "sort": "default", "pageIndex": 1, "pageSize": count,
                 "preTag": "<em>", "postTag": "</em>"}}}
    raw = _get(fetch, NEWS_URL, {"cb": "jQuery", "param": json.dumps(param, ensure_ascii=False, separators=(",", ":"))},
               target=f"news:{ticker}")
    items, skipped = parse_news(net.decode(raw), ticker=ticker)
    return Rows(items, fetched=len(items) + skipped, skipped=skipped)


# ---------------------------------------------------------------- earnings schedule

def parse_schedule(payload) -> dict[str, date]:
    """The appointment table -> ``{ticker: first scheduled disclosure date}`` for main-board codes with a date."""
    rows, _ = parse_table(payload)
    out = {}
    for row in rows:
        ticker, day = main_board_ticker(row.get("SECURITY_CODE")), to_date(row.get("FIRST_APPOINT_DATE"))
        if ticker and day:
            out[ticker] = day
    return out


def fetch_earnings_schedule(report_period: date, *, fetch: Callable | None = None) -> dict[str, date]:
    """The whole disclosure-appointment table of one report period, fetched in one go (empty when none is scheduled yet)."""
    rows, _ = _table(fetch, SCHEDULE_REPORT, target=f"earnings_schedule:{report_period.isoformat()}",
                     flt=f"(REPORT_DATE='{report_period.isoformat()}')", sort="FIRST_APPOINT_DATE", order=1)
    return parse_schedule({"result": {"data": rows}})


# ---------------------------------------------------------------- statements

def _normalise_statement(rows: list[dict], fields: dict[str, str]) -> list[dict]:
    out = []
    for row in rows:
        report = _iso(row.get("REPORT_DATE"))
        if report is None:
            continue
        entry = {"report_date": report, "notice_date": _iso(row.get("NOTICE_DATE")),
                 "report_type": row.get("REPORT_TYPE")}
        for field, metric in fields.items():
            value = row.get(field)
            if value is not None and not isinstance(value, bool):
                entry[metric] = str(value)
        out.append(entry)
    return sorted(out, key=lambda e: e["report_date"])


def fetch_statements(ticker: str, *, fetch: Callable | None = None) -> dict:
    """The three statements of ``ticker`` as ``{"income", "balance", "cashflow", "source_url", "source_hash"}``;
    ``source_hash`` covers every response byte, so any change in the vendor data changes it."""
    code = ticker.split(".")[0]
    statements, raws = {}, []
    for kind, report, fields in STATEMENT_REPORTS:
        rows, pages = _table(fetch, report, target=f"fundamentals:{ticker}", flt=f'(SECURITY_CODE="{code}")',
                             sort="REPORT_DATE")
        statements[kind] = _normalise_statement(rows, fields)
        raws.extend(pages)
    if not any(statements.values()):
        raise FetchError(f"东方财富没有 {ticker} 的财报数据", kind="empty", target=f"fundamentals:{ticker}")
    digest = hashlib.sha256(b"\n".join(raws)).hexdigest()
    reports = ",".join(report for _, report, _ in STATEMENT_REPORTS)
    return {**statements, "source_url": f"{DATACENTER_URL}?reportName={reports}&code={code}", "source_hash": digest}


# ---------------------------------------------------------------- treasury yields

def fetch_term_spread(*, start: date, end: date, fetch: Callable | None = None) -> list[dict]:
    """``[{"obs_date", "value"}]`` ascending, ``value`` = 10-year minus 2-year yield in percentage points; a day with
    either end missing is skipped."""
    rows, _ = _table(fetch, YIELD_REPORT, target="macro:CN10Y2Y", sort="SOLAR_DATE",
                     flt=f"(SOLAR_DATE>='{start.isoformat()}')(SOLAR_DATE<='{end.isoformat()}')")
    out = {}
    for row in rows:
        day = to_date(row.get("SOLAR_DATE"))
        two, ten = row.get(YIELD_2Y), row.get(YIELD_10Y)
        if day is None or two is None or ten is None or isinstance(two, bool) or isinstance(ten, bool):
            continue
        out[day] = Decimal(str(ten)) - Decimal(str(two))
    return [{"obs_date": day, "value": out[day]} for day in sorted(out)]


# ---------------------------------------------------------------- announcements (backup of cninfo)

def parse_announcements(payload, *, ticker: str) -> tuple[list[dict], int]:
    """``(entries, total_hits)`` of one page of the announcement list; entries are keyed like
    ``repo.store_announcements`` (``source='eastmoney'``, ``ann_key`` = the vendor's announcement number)."""
    data = payload.get("data") if isinstance(payload, dict) else None
    items = data.get("list") if isinstance(data, dict) else None
    if not isinstance(items, list):
        raise FetchError(f"东方财富公告列表的响应格式不对（{ticker}）", kind="parse")
    code, out = ticker.split(".")[0], []
    for item in items:
        key, day = (str(item.get("art_code") or "").strip() if isinstance(item, dict) else ""), \
            (to_date(item.get("notice_date")) if isinstance(item, dict) else None)
        title = str(item.get("title") or "").strip() if isinstance(item, dict) else ""
        if not key or not title or day is None:
            continue
        columns = item.get("columns")
        category = columns[0].get("column_name") if isinstance(columns, list) and columns and isinstance(columns[0], dict) else None
        out.append({"ticker": ticker, "ann_key": key, "title": title, "category": category or None,
                    "announced_on": day, "url": ANNOUNCEMENT_LINK.format(code=code, art_code=key), "source": "eastmoney"})
    total = data.get("total_hits")
    return out, total if isinstance(total, int) else len(out)


def fetch_announcements(ticker: str, *, since: date, until: date, fetch: Callable | None = None) -> list[dict]:
    """Announcement list entries of ``ticker`` dated in ``[since, until]``, newest first (backup source)."""
    code, rows, seen = ticker.split(".")[0], [], set()
    for number in range(1, ANNOUNCEMENT_MAX_PAGES + 1):
        raw = _get(fetch, ANNOUNCEMENT_URL, {"sr": -1, "page_size": ANNOUNCEMENT_PAGE_SIZE, "page_index": number,
                                             "ann_type": "A", "client_source": "web", "stock_list": code,
                                             "f_node": 0, "s_node": 0}, target=f"announcements:{ticker}")
        page, total = parse_announcements(loads_json(raw), ticker=ticker)
        for entry in page:
            if since <= entry["announced_on"] <= until and entry["ann_key"] not in seen:
                seen.add(entry["ann_key"])
                rows.append(entry)
        if not page or number * ANNOUNCEMENT_PAGE_SIZE >= total or min(e["announced_on"] for e in page) < since:
            break
    else:
        raise FetchError(f"东方财富公告列表超过 {ANNOUNCEMENT_MAX_PAGES} 页仍未取完（{ticker}）", kind="parse",
                         target=f"announcements:{ticker}")
    return rows


# ---------------------------------------------------------------- suspensions (backup of baostock's trade status)

def _is_trading_day(day: date) -> bool:
    """False for a day the calendar table does not cover: a suspension is never invented outside its coverage."""
    try:
        return sse.is_trading_day(day)
    except sse.CalendarNotCovered:
        return False


_SUSPEND_CACHE: dict[date, tuple[float, set[str]]] = {}      # day -> (fetched at, tickers suspended that day)
_SUSPEND_TTL_S = 3600
_monotonic = time.monotonic                                      # tests replace it


def _suspended_on(fetch, day: date) -> set[str]:
    """Main-board tickers the table lists as suspended on ``day`` (the report only answers one ``DATETIME`` at a time;
    cached in-process for an hour so a per-ticker loop asks once per day)."""
    cached = _SUSPEND_CACHE.get(day)
    if cached is not None and _monotonic() - cached[0] < _SUSPEND_TTL_S:
        return cached[1]
    rows, _ = _table(fetch, SUSPEND_REPORT, target="suspensions", sort="SUSPEND_START_DATE",
                     flt=f"(MARKET=\"全部\")(DATETIME='{day.isoformat()}')")
    tickers = set()
    for row in rows:
        ticker, first = main_board_ticker(row.get("SECURITY_CODE")), to_date(row.get("SUSPEND_START_DATE"))
        if ticker is not None and first is not None and first <= day:
            tickers.add(ticker)
    _SUSPEND_CACHE[day] = (_monotonic(), tickers)
    return tickers


def fetch_suspended_days(*, start: date, end: date, fetch: Callable | None = None) -> dict[str, set[date]]:
    """``{ticker: suspended trading days inside [start, end]}`` for main-board codes: one table query per trading day
    (days the calendar does not cover are skipped, never invented)."""
    out: dict[str, set[date]] = {}
    for day in _days(start, end):
        if _is_trading_day(day):
            for ticker in _suspended_on(fetch, day):
                out.setdefault(ticker, set()).add(day)
    return out


def _days(first: date, last: date) -> Iterable[date]:
    for offset in range((last - first).days + 1):
        yield first + timedelta(days=offset)
