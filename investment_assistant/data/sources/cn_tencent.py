"""Tencent daily bars for A-share stocks, ETFs and indices (unadjusted; volume converted from lots to shares).

Pure parsing plus one fetcher whose HTTP function is injectable. The response layout (``data[code]["day"]``, rows of
date, open, close, high, low, volume in lots) is the assumed one; compare a real response before relying on it.
"""
from __future__ import annotations

import json
import time
from datetime import date, timedelta
from decimal import ROUND_HALF_UP, Decimal, InvalidOperation

from investment_assistant.data.cn import net
from investment_assistant.data.fetch_policy import FetchError, FetchPolicy

# The unadjusted daily endpoint (``fqkline/get`` with a ``qfq`` suffix is the forward-adjusted one: not used).
URL = "https://web.ifzq.gtimg.cn/appstock/app/kline/kline"
CHUNK = 500                 # bars per request
POLICY = FetchPolicy(total_s=15)
HEADERS = {"User-Agent": ("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) "
                          "Chrome/124.0.0.0 Safari/537.36"),
           "Referer": "https://web.ifzq.gtimg.cn/"}
RETRY_EMPTY_AFTER_S = 0.6   # an empty page in the middle of the walk is asked for once more after this long
LOT = 100                   # the response's volume is in lots of 100 shares
MIN_INTERVAL_S = 0.25       # between two requests to the host
_EXCHANGE = {"SH": "sh", "SZ": "sz"}


def market_code(ticker: str) -> str:
    """``600089.SH`` -> ``sh600089``; any other exchange suffix is a ``ValueError``."""
    digits, _, suffix = ticker.strip().upper().partition(".")
    prefix = _EXCHANGE.get(suffix)
    if prefix is None or len(digits) != 6 or not digits.isdigit():
        raise ValueError(f"cannot map {ticker!r} to a Tencent market code")
    return prefix + digits


def _number(value) -> Decimal | None:
    try:
        number = Decimal(str(value).strip())
    except InvalidOperation:
        return None
    return number if number.is_finite() else None


def parse_kline(payload: dict, ticker: str) -> list[dict]:
    """Rows of ``price_date, open, high, low, close, volume`` (volume in shares) in the payload's order; a row with a
    missing column, a non-numeric or non-positive price, a negative volume or a broken date is skipped."""
    data = payload.get("data") if isinstance(payload, dict) else None
    block = data.get(market_code(ticker)) if isinstance(data, dict) else None
    days = block.get("day") if isinstance(block, dict) else None
    rows = []
    for raw in days if isinstance(days, list) else ():
        if not isinstance(raw, list) or len(raw) < 6:
            continue
        try:
            day = date.fromisoformat(str(raw[0]))
        except ValueError:
            continue
        opening, close, high, low, lots = (_number(raw[i]) for i in range(1, 6))
        prices = (opening, close, high, low)
        if any(p is None or p <= 0 for p in prices) or lots is None or lots < 0:
            continue
        rows.append({"price_date": day, "open": opening, "high": high, "low": low, "close": close,
                     "volume": int((lots * LOT).to_integral_value(ROUND_HALF_UP))})
    return rows


def _load(content, ticker: str) -> dict:
    body = getattr(content, "value", content)       # a ``Fetched`` or the plain bytes
    try:
        payload = json.loads(net.decode(body))
    except (ValueError, TypeError):
        raise FetchError(f"腾讯日线不是 JSON：{ticker}", kind="parse") from None
    if not isinstance(payload, dict):
        raise FetchError(f"腾讯日线格式不对：{ticker}", kind="parse")
    if payload.get("code") not in (0, "0", None):
        raise FetchError(f"腾讯日线返回错误：{ticker} {str(payload.get('msg'))[:80]}", kind="parse")
    return payload


def fetch_bars(ticker: str, *, start: date, end: date, fetch=net.get_bytes, chunk: int = CHUNK,
               sleep=time.sleep) -> list[dict]:
    """Unadjusted daily bars for ``[start, end]``, oldest first, one row per date.

    One request returns at most ``chunk`` bars ending at the requested end date, so the range is walked back from
    ``end`` until a segment is empty, short (it then holds everything up to ``start``), reaches ``start`` or makes no
    progress. An empty segment after a full one is requested once more (after ``RETRY_EMPTY_AFTER_S``) before it ends
    the walk. Any failing segment fails the whole fetch: a series is never returned short because of an error."""
    code = market_code(ticker)
    merged: dict[date, dict] = {}
    seg_end = end
    previous_earliest: date | None = None
    while True:
        url = f"{URL}?param={code},day,{start.isoformat()},{seg_end.isoformat()},{chunk}"

        def request() -> list[dict]:
            content = fetch(url, headers=HEADERS, policy=POLICY, target=f"bars:{ticker}", min_interval=MIN_INTERVAL_S)
            return parse_kline(_load(content, ticker), ticker)

        rows = request()
        if not rows and previous_earliest is not None:
            sleep(RETRY_EMPTY_AFTER_S)
            rows = request()
        if not rows:
            break
        for row in rows:
            merged[row["price_date"]] = row
        earliest = min(row["price_date"] for row in rows)
        if len(rows) < chunk or earliest <= start or (previous_earliest is not None and earliest >= previous_earliest):
            break
        previous_earliest = earliest
        seg_end = earliest - timedelta(days=1)
        if seg_end < start:
            break
    return [merged[day] for day in sorted(merged)]
