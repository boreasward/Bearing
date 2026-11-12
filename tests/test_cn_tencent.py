"""v3.4 Task 5: Tencent daily-bar parsing and chunked fetching (offline, injected ``fetch``)."""
from __future__ import annotations

import json
from datetime import date, timedelta
from decimal import Decimal as D
from pathlib import Path

import pytest

from investment_assistant.core.http import Fetched
from investment_assistant.data.fetch_policy import FetchError
from investment_assistant.data.sources import cn_tencent as tencent

FIXTURE = Path(__file__).parent / "fixtures" / "cn" / "tencent_kline.json"


def _payload(code, days):
    return {"code": 0, "msg": "", "data": {code: {"day": days}}}


def _row(day, close="10.00", lots="100.000"):
    return [day.isoformat(), "10.00", close, "10.50", "9.50", lots]


def _page(end, count, *, code="sh600089"):
    """``count`` consecutive calendar days ending at ``end`` (None: an empty segment), as the response bytes."""
    days = [] if end is None else [_row(end - timedelta(days=count - 1 - i)) for i in range(count)]
    return json.dumps(_payload(code, days)).encode()


def _fake_fetch(pages, urls=None):
    queue = list(pages)

    def fetch(url, **kwargs):
        if urls is not None:
            urls.append(url)
        if not queue:
            raise AssertionError("fetched more segments than the test provided")
        item = queue.pop(0)
        if isinstance(item, Exception):
            raise item
        return Fetched(item)

    return fetch


def test_market_code_maps_exchange_suffix():
    assert [tencent.market_code(t) for t in ("600089.SH", "000300.SH", "159995.SZ")] == ["sh600089", "sh000300", "sz159995"]
    with pytest.raises(ValueError):
        tencent.market_code("430047.BJ")


def test_parse_kline_converts_lots_to_shares_and_column_order():
    payload = json.loads(FIXTURE.read_text())
    rows = tencent.parse_kline(payload, "600089.SH")
    assert rows[0] == {"price_date": date(2026, 11, 11), "open": D("30.10"), "high": D("30.80"), "low": D("29.90"),
                       "close": D("30.50"), "volume": 12_345_600}
    # the fixture row is ["2026-11-11","30.10","30.50","30.80","29.90","123456.000"]: 123456 lots = 12,345,600 shares
    assert rows[1]["volume"] == 10_000_000 and rows[1]["close"] == D("30.20")
    assert [r["price_date"] for r in rows] == [date(2026, 11, 11), date(2026, 11, 12)]


def test_parse_kline_skips_incomplete_rows():
    days = [
        ["2026-11-02", "10", "10.5", "11", "9.5"],                         # a column short
        ["2026-11-03", "10", "abc", "11", "9.5", "100"],                   # a non-numeric price
        ["2026-11-04", "10", "10.5", "11", "9.5", ""],                     # an empty volume
        ["not-a-date", "10", "10.5", "11", "9.5", "100"],                  # a broken date
        ["2026-11-05", "0", "0", "0", "0", "0"],                           # a zero price
        ["2026-11-06", "10", "10.5", "11", "9.5", "-5"],                   # a negative volume
        ["2026-11-09", "10", "10.5", "11", "9.5", "100", {"nd": "x"}],     # an extra column is fine
    ]
    rows = tencent.parse_kline(_payload("sh600089", days), "600089.SH")
    assert [r["price_date"] for r in rows] == [date(2026, 11, 9)]
    assert rows[0]["volume"] == 10_000


def test_parse_kline_without_the_day_list_is_empty():
    assert tencent.parse_kline({"code": 0, "data": []}, "600089.SH") == []
    assert tencent.parse_kline({"code": 0, "data": {"sh600089": {}}}, "600089.SH") == []
    assert tencent.parse_kline({"code": 0, "data": {"sh600001": {"day": [_row(date(2026, 11, 9))]}}}, "600089.SH") == []


def test_fetch_bars_walks_back_in_chunks_and_dedupes():
    pages = [_page(date(2026, 11, 12), 600), _page(date(2025, 4, 1), 600), _page(None, 0)]   # the middle segment overlaps
    urls = []
    rows = tencent.fetch_bars("600089.SH", start=date(2020, 1, 1), end=date(2026, 11, 12),
                              fetch=_fake_fetch(pages, urls), chunk=600)
    days = [r["price_date"] for r in rows]
    first = {date(2026, 11, 12) - timedelta(days=i) for i in range(600)}
    second = {date(2025, 4, 1) - timedelta(days=i) for i in range(600)}
    assert days == sorted(set(days)) and set(days) == first | second and len(rows) == 1200 - len(first & second)
    assert len(urls) == 3
    assert urls[0] == "https://web.ifzq.gtimg.cn/appstock/app/fqkline/get?param=sh600089,day,2020-01-01,2026-11-12,600,"
    # the next segment ends the day before the earliest bar of the previous one
    assert urls[1].endswith(f"param=sh600089,day,2020-01-01,{min(first) - timedelta(days=1)},600,")
    assert all("qfq" not in url and "hfq" not in url for url in urls)             # unadjusted


def test_fetch_bars_stops_when_a_short_segment_covers_the_range():
    urls = []
    rows = tencent.fetch_bars("600089.SH", start=date(2026, 11, 1), end=date(2026, 11, 12),
                              fetch=_fake_fetch([_page(date(2026, 11, 12), 8)], urls), chunk=600)
    assert len(rows) == 8 and len(urls) == 1


def test_fetch_bars_stops_when_the_earliest_bar_reaches_start():
    urls = []
    rows = tencent.fetch_bars("600089.SH", start=date(2026, 10, 24), end=date(2026, 11, 12),
                              fetch=_fake_fetch([_page(date(2026, 11, 12), 20)], urls), chunk=20)
    assert len(rows) == 20 and len(urls) == 1


def test_fetch_bars_stops_when_a_segment_makes_no_progress():
    same = _page(date(2026, 11, 12), 5)
    rows = tencent.fetch_bars("600089.SH", start=date(2020, 1, 1), end=date(2026, 11, 12),
                              fetch=_fake_fetch([same, same]), chunk=5)
    assert len(rows) == 5


def test_fetch_bars_returns_nothing_when_the_first_segment_is_empty():
    assert tencent.fetch_bars("600089.SH", start=date(2026, 1, 1), end=date(2026, 11, 12),
                              fetch=_fake_fetch([_page(None, 0)])) == []


def test_one_failing_chunk_fails_the_whole_fetch():
    pages = [_page(date(2026, 11, 12), 600), FetchError("连接失败", kind="network")]
    with pytest.raises(FetchError) as exc:
        tencent.fetch_bars("600089.SH", start=date(2024, 1, 1), end=date(2026, 11, 12), fetch=_fake_fetch(pages), chunk=600)
    assert exc.value.kind == "network"


def test_garbage_and_error_payloads_are_parse_failures():
    for body in (b"not json", b"[]", json.dumps({"code": 1, "msg": "参数错误"}).encode()):
        with pytest.raises(FetchError) as exc:
            tencent.fetch_bars("600089.SH", start=date(2026, 1, 1), end=date(2026, 11, 12), fetch=_fake_fetch([body]))
        assert exc.value.kind == "parse"


def test_fetch_accepts_plain_bytes_as_well_as_fetched():
    body = _page(date(2026, 11, 12), 3)
    rows = tencent.fetch_bars("600089.SH", start=date(2026, 11, 1), end=date(2026, 11, 12), fetch=lambda url, **kw: body)
    assert len(rows) == 3
