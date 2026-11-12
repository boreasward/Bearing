"""baostock A-share data: unadjusted daily rows (with the previous close and trading status), forward-adjusted closes
and split / dividend events. Every call goes through ``baostock_client.query`` (injectable as ``query``).

Field names of the responses are the assumed ones; compare a real response before relying on them.
"""
from __future__ import annotations

from datetime import date
from decimal import Decimal, InvalidOperation

from investment_assistant.data.cn import baostock_client
from investment_assistant.data.cn.basis import SplitEvent
from investment_assistant.data.fetch_policy import FetchError

_EXCHANGE = {"SH": "sh", "SZ": "sz"}
RAW_FIELDS = "date,open,high,low,close,preclose,volume,tradestatus"


def bs_code(ticker: str) -> str:
    """``600089.SH`` -> ``sh.600089``; any other exchange suffix is a ``ValueError``."""
    digits, _, suffix = ticker.strip().upper().partition(".")
    prefix = _EXCHANGE.get(suffix)
    if prefix is None or len(digits) != 6 or not digits.isdigit():
        raise ValueError(f"cannot map {ticker!r} to a baostock code")
    return f"{prefix}.{digits}"


def _decimal(value) -> Decimal | None:
    """``None`` for an empty field; a malformed number is a parse failure of the whole answer."""
    text = "" if value is None else str(value).strip()
    if not text:
        return None
    try:
        number = Decimal(text)
    except InvalidOperation:
        raise FetchError(f"baostock 数值无法解析：{text[:20]}", kind="parse") from None
    if not number.is_finite():
        raise FetchError(f"baostock 数值无法解析：{text[:20]}", kind="parse")
    return number


def _day(value) -> date:
    try:
        return date.fromisoformat(str(value).strip())
    except ValueError:
        raise FetchError(f"baostock 日期无法解析：{str(value)[:20]}", kind="parse") from None


def _history(ticker: str, *, start: date, end: date, fields: str, adjustflag: str, query) -> list[dict]:
    return query("query_history_k_data_plus", code=bs_code(ticker), fields=fields, start_date=start.isoformat(),
                 end_date=end.isoformat(), frequency="d", adjustflag=adjustflag)


def fetch_raw(ticker: str, *, start: date, end: date, query=baostock_client.query) -> list[dict]:
    """Unadjusted rows (``adjustflag=3``): ``price_date, open, high, low, close, volume`` (shares), ``prev_close`` and
    ``trading`` (``tradestatus == '1'``). A suspended day is kept with ``None`` in the fields baostock left empty."""
    rows = []
    for item in _history(ticker, start=start, end=end, fields=RAW_FIELDS, adjustflag="3", query=query):
        volume = _decimal(item.get("volume"))
        rows.append({"price_date": _day(item.get("date")), "open": _decimal(item.get("open")),
                     "high": _decimal(item.get("high")), "low": _decimal(item.get("low")),
                     "close": _decimal(item.get("close")),
                     "volume": None if volume is None else int(volume),
                     "prev_close": _decimal(item.get("preclose")),
                     "trading": str(item.get("tradestatus", "")).strip() == "1"})
    return rows


def fetch_fore_close(ticker: str, *, start: date, end: date, query=baostock_client.query) -> dict[date, Decimal]:
    """Forward-adjusted (``adjustflag=2``) closes by date, used as the fully adjusted close; empty closes are absent."""
    out = {}
    for item in _history(ticker, start=start, end=end, fields="date,close", adjustflag="2", query=query):
        close = _decimal(item.get("close"))
        if close is not None:
            out[_day(item.get("date"))] = close
    return out


def fetch_events(ticker: str, *, start: date, end: date, query=baostock_client.query) -> list[SplitEvent]:
    """Split / dividend events with an ex-date in ``[start, end]``, oldest first (one ``query_dividend_data`` call per
    year of the range). ``ratio = 1 + stock dividend + reserve conversion`` per share, ``cash`` the pre-tax cash
    dividend per share; a row paying nothing is dropped, an identical repeated row counts once."""
    code = bs_code(ticker)
    found: set[SplitEvent] = set()
    for year in range(start.year, end.year + 1):
        for item in query("query_dividend_data", code=code, year=str(year), yearType="operate"):
            if not str(item.get("dividOperateDate") or "").strip():
                continue
            ex_date = _day(item["dividOperateDate"])
            if not start <= ex_date <= end:
                continue
            ratio = (1 + (_decimal(item.get("dividStockPsBeforeTax")) or 0)
                     + (_decimal(item.get("dividReserveToStockPs")) or 0))
            cash = _decimal(item.get("dividCashPsBeforeTax")) or Decimal(0)
            if ratio > 1 or cash > 0:
                found.add(SplitEvent(ex_date, Decimal(ratio), cash))
    return sorted(found, key=lambda event: (event.ex_date, event.ratio, event.cash))
