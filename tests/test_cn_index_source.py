"""v3.4 Task 5: the index-company (csindex) index daily-bar source (offline, injected ``fetch``)."""
from __future__ import annotations

import json
from datetime import date
from decimal import Decimal as D

import pytest

from investment_assistant.core.http import Fetched
from investment_assistant.data.fetch_policy import FetchError
from investment_assistant.data.sources import cn_index

PAYLOAD = {"code": "200", "msg": "success", "data": [
    {"tradeDate": "20261111", "indexCode": "000300", "open": "4000.10", "high": "4050.20", "low": "3990.00",
     "close": "4030.50", "tradingVol": "21234.56"},
    {"tradeDate": "20261110", "indexCode": "000300", "open": "3980.00", "high": "4010.00", "low": "3970.00",
     "close": "4000.00", "tradingVol": "20000"},
    {"tradeDate": "20261109", "indexCode": "000300", "open": "", "high": "4010.00", "low": "3970.00",
     "close": "4000.00", "tradingVol": "20000"},                          # incomplete: skipped
]}


def test_fetch_index_bars_parses_rows_oldest_first():
    seen = []

    def fetch(url, **kwargs):
        seen.append((url, kwargs))
        return Fetched(json.dumps(PAYLOAD).encode())

    rows = cn_index.fetch_index_bars("000300.SH", start=date(2026, 11, 1), end=date(2026, 11, 11), fetch=fetch)
    assert [r["price_date"] for r in rows] == [date(2026, 11, 10), date(2026, 11, 11)]
    assert rows[1] == {"price_date": date(2026, 11, 11), "open": D("4000.10"), "high": D("4050.20"), "low": D("3990.00"),
                       "close": D("4030.50"), "volume": 21_234_560_000}           # 21234.56 (10 thousand lots) in shares
    assert seen[0][0] == "https://www.csindex.com.cn/csindex-home/perf/index-perf"
    assert seen[0][1]["params"] == {"indexCode": "000300", "startDate": "20261101", "endDate": "20261111"}
    assert all(isinstance(r["volume"], int) and r["volume"] >= 0 for r in rows)


def test_empty_answer_is_an_empty_list_and_garbage_a_parse_failure():
    assert cn_index.fetch_index_bars("000300.SH", start=date(2026, 11, 1), end=date(2026, 11, 11),
                                     fetch=lambda url, **kw: json.dumps({"code": "200", "data": []}).encode()) == []
    for body in (b"<html>", json.dumps({"code": "500", "msg": "busy"}).encode(), b"[]"):
        with pytest.raises(FetchError) as exc:
            cn_index.fetch_index_bars("000300.SH", start=date(2026, 11, 1), end=date(2026, 11, 11), fetch=lambda url, **kw: body)
        assert exc.value.kind == "parse"


def test_fetch_failure_propagates():
    def fetch(url, **kwargs):
        raise FetchError("连接失败", kind="network")
    with pytest.raises(FetchError) as exc:
        cn_index.fetch_index_bars("000300.SH", start=date(2026, 11, 1), end=date(2026, 11, 11), fetch=fetch)
    assert exc.value.kind == "network"
