"""Live checks against the real data sources: only with INVESTMENT_ASSISTANT_LIVE_CN=1 (never part of a normal run)."""
import os
from datetime import date
from decimal import Decimal

import pytest

pytestmark = pytest.mark.skipif(os.environ.get("INVESTMENT_ASSISTANT_LIVE_CN") != "1",
                                reason="live A-share sources: set INVESTMENT_ASSISTANT_LIVE_CN=1")


def test_sse_2026_matches_baostock_day_by_day():
    from investment_assistant.data.calendars import sse
    from investment_assistant.data.cn import baostock_client, calendar_check

    rows = baostock_client.query("query_trade_dates", start_date="2026-01-01", end_date="2026-12-31")
    remote = {date.fromisoformat(r["calendar_date"]): r["is_trading_day"] == "1" for r in rows}
    assert len(remote) == 365
    assert calendar_check.compare_calendars(sse.is_trading_day, remote, start=date(2026, 1, 1), end=date(2026, 12, 31)) == []


def test_byd_2025_07_29_split_shape():
    """The real 2025-07-29 "10 送 8 转 12" of 002594.SZ: Tencent raw bars + baostock split events -> split basis."""
    from investment_assistant.data.cn.basis import SplitEvent, to_split_basis
    from investment_assistant.data.sources import cn_baostock, cn_tencent

    start, end = date(2025, 7, 25), date(2025, 8, 1)
    raw = [{**r, "prev_close": None} for r in cn_tencent.fetch_bars("002594.SZ", start=start, end=end)]
    events = cn_baostock.fetch_events("002594.SZ", start=start, end=end)
    assert any(isinstance(e, SplitEvent) and e.ex_date == date(2025, 7, 29) for e in events)
    rows = {r["price_date"]: r for r in to_split_basis(raw, events)}
    before, ex = rows[date(2025, 7, 28)], rows[date(2025, 7, 29)]
    assert Decimal("0.8") <= before["close"] / ex["close"] <= Decimal("1.25")      # one order of magnitude across the event
    assert ex["split_factor"] == 3
    # volume is in shares: volume * price is about the turnover (a day of BYD trades well above 1 billion yuan)
    assert 10 ** 6 < ex["volume"] < 10 ** 9 and ex["volume"] * ex["close"] > Decimal(10 ** 9)
