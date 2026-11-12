"""Index daily bars from the index company's quote endpoint (csindex ``index-perf``).

The response layout (``data`` rows with ``tradeDate`` as ``YYYYMMDD``, ``open``, ``high``, ``low``, ``close`` and
``tradingVol`` already in shares, checked against a real response 2026-11-12). An index
volume feeds no rule, so it only has to be a non-negative integer.
"""
from __future__ import annotations

import json
from datetime import date, datetime
from decimal import ROUND_HALF_UP, Decimal, InvalidOperation

from investment_assistant.data.cn import net
from investment_assistant.data.fetch_policy import FetchError

URL = "https://www.csindex.com.cn/csindex-home/perf/index-perf"
MIN_INTERVAL_S = 0.5
SHARES_PER_UNIT = 1                 # real response: tradingVol is already in shares (matches Tencent lots x 100)


def _number(value) -> Decimal | None:
    try:
        number = Decimal(str(value).strip())
    except InvalidOperation:
        return None
    return number if number.is_finite() else None


def fetch_index_bars(ticker: str, *, start: date, end: date, fetch=net.get_bytes) -> list[dict]:
    """Daily rows (``price_date, open, high, low, close, volume``) for ``[start, end]``, oldest first; incomplete rows
    are skipped and an empty answer is an empty list (the caller decides whether that is a failure)."""
    params = {"indexCode": ticker.split(".")[0], "startDate": start.strftime("%Y%m%d"), "endDate": end.strftime("%Y%m%d")}
    content = fetch(URL, params=params, headers={"Referer": "https://www.csindex.com.cn/"},
                    target=f"bars:{ticker}", min_interval=MIN_INTERVAL_S)
    try:
        payload = json.loads(net.decode(getattr(content, "value", content)))
    except (ValueError, TypeError):
        raise FetchError(f"中证指数行情不是 JSON：{ticker}", kind="parse") from None
    if not isinstance(payload, dict) or str(payload.get("code")) != "200" or not isinstance(payload.get("data"), list):
        raise FetchError(f"中证指数行情返回错误：{ticker}", kind="parse")
    rows = {}
    for item in payload["data"]:
        try:
            day = datetime.strptime(str(item["tradeDate"]), "%Y%m%d").date()
        except (KeyError, ValueError, TypeError):
            continue
        opening, high, low, close, volume = (_number(item.get(k)) for k in ("open", "high", "low", "close", "tradingVol"))
        if any(v is None or v <= 0 for v in (opening, high, low, close)) or volume is None or volume < 0:
            continue
        rows[day] = {"price_date": day, "open": opening, "high": high, "low": low, "close": close,
                     "volume": int((volume * SHARES_PER_UNIT).to_integral_value(ROUND_HALF_UP))}
    return [rows[day] for day in sorted(rows) if start <= day <= end]
