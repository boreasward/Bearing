"""v3.4 Task 5: baostock source functions (offline, injected ``query``)."""
from __future__ import annotations

import json
from datetime import date
from decimal import Decimal as D
from pathlib import Path

import pytest

from investment_assistant.data.cn.basis import SplitEvent
from investment_assistant.data.fetch_policy import FetchError
from investment_assistant.data.sources import cn_baostock

FIXTURE = json.loads((Path(__file__).parent / "fixtures" / "cn" / "baostock_raw.json").read_text())


def _fake_query(answers, calls=None):
    """``answers``: query name -> rows, or a callable of the keyword arguments, or an exception to raise."""
    def query(name, **kwargs):
        if calls is not None:
            calls.append((name, kwargs))
        answer = answers[name]
        if isinstance(answer, Exception):
            raise answer
        return answer(kwargs) if callable(answer) else answer
    return query


def _history(raw=None, fore=None):
    raw = FIXTURE["raw"] if raw is None else raw
    fore = FIXTURE["fore"] if fore is None else fore
    return lambda kw: raw if kw["adjustflag"] == "3" else fore


def test_bs_code_maps_the_exchange_suffix():
    assert cn_baostock.bs_code("600089.SH") == "sh.600089"
    assert cn_baostock.bs_code("159995.SZ") == "sz.159995"
    with pytest.raises(ValueError):
        cn_baostock.bs_code("430047.BJ")


def test_fetch_events_ratio_is_one_plus_stock_and_reserve_per_share():
    query = _fake_query({"query_dividend_data": [
        {"dividOperateDate": "2025-07-29", "dividStockPsBeforeTax": "0.8", "dividReserveToStockPs": "1.2", "dividCashPsBeforeTax": "0.3"},
        {"dividOperateDate": "2025-06-01", "dividStockPsBeforeTax": "", "dividReserveToStockPs": "", "dividCashPsBeforeTax": "0"}]})
    assert cn_baostock.fetch_events("002594.SZ", start=date(2025, 1, 1), end=date(2025, 12, 31), query=query) == [
        SplitEvent(date(2025, 7, 29), D("3.0"), D("0.3"))]


def test_fetch_events_asks_one_call_per_year_in_range():
    calls = []
    query = _fake_query({"query_dividend_data": lambda kw: FIXTURE["dividend"].get(kw["year"], [])}, calls)
    events = cn_baostock.fetch_events("002594.SZ", start=date(2025, 7, 1), end=date(2026, 11, 12), query=query)
    assert [(name, kw["code"], kw["year"], kw["yearType"]) for name, kw in calls] == [
        ("query_dividend_data", "sz.002594", "2025", "operate"), ("query_dividend_data", "sz.002594", "2026", "operate")]
    # 2025-06-01 (cash 0, no shares) and nothing before the range; the 2026 cash-only dividend is kept, in date order
    assert events == [SplitEvent(date(2025, 7, 29), D("3.0"), D("0.3")), SplitEvent(date(2026, 6, 20), D("1"), D("0.5"))]


def test_fetch_events_keeps_only_the_range_and_real_events():
    rows = [{"dividOperateDate": d, "dividStockPsBeforeTax": s, "dividReserveToStockPs": "", "dividCashPsBeforeTax": c}
            for d, s, c in (("2025-12-31", "", "0.2"), ("2026-01-01", "", "0.2"),      # one inside, one after the range
                            ("2025-03-03", "0", "0"), ("", "1", "1"),                  # nothing paid, no date
                            ("2025-05-05", "0.5", ""), ("2025-05-05", "0.5", ""))]     # a duplicated row counts once
    query = _fake_query({"query_dividend_data": rows})
    events = cn_baostock.fetch_events("600089.SH", start=date(2025, 1, 1), end=date(2025, 12, 31), query=query)
    assert events == [SplitEvent(date(2025, 5, 5), D("1.5"), D("0")), SplitEvent(date(2025, 12, 31), D("1"), D("0.2"))]


def test_fetch_events_propagates_the_query_failure():
    query = _fake_query({"query_dividend_data": FetchError("baostock 断开", kind="network")})
    with pytest.raises(FetchError) as exc:
        cn_baostock.fetch_events("600089.SH", start=date(2025, 1, 1), end=date(2025, 12, 31), query=query)
    assert exc.value.kind == "network"


def test_fetch_raw_marks_suspended_days_and_keeps_preclose():
    calls = []
    rows = cn_baostock.fetch_raw("600089.SH", start=date(2026, 11, 9), end=date(2026, 11, 11),
                                 query=_fake_query({"query_history_k_data_plus": _history()}, calls))
    assert rows[0] == {"price_date": date(2026, 11, 9), "open": D("30.00"), "high": D("30.40"), "low": D("29.80"),
                       "close": D("30.20"), "volume": 8_000_000, "prev_close": D("30.00"), "trading": True}
    assert rows[1] == {"price_date": date(2026, 11, 10), "open": None, "high": None, "low": None, "close": None,
                       "volume": None, "prev_close": D("30.20"), "trading": False}       # tradestatus '0'
    assert rows[2]["trading"] is True and rows[2]["volume"] == 12_345_600
    name, kwargs = calls[0]
    assert name == "query_history_k_data_plus" and kwargs["code"] == "sh.600089" and kwargs["adjustflag"] == "3"
    assert kwargs["fields"] == "date,open,high,low,close,preclose,volume,tradestatus" and kwargs["frequency"] == "d"
    assert (kwargs["start_date"], kwargs["end_date"]) == ("2026-11-09", "2026-11-11")


def test_fetch_raw_rejects_a_broken_row():
    query = _fake_query({"query_history_k_data_plus": [{"date": "2026-11-09", "close": "x", "tradestatus": "1"}]})
    with pytest.raises(FetchError) as exc:
        cn_baostock.fetch_raw("600089.SH", start=date(2026, 11, 9), end=date(2026, 11, 11), query=query)
    assert exc.value.kind == "parse"


def test_fetch_fore_close_is_keyed_by_date():
    calls = []
    fore = cn_baostock.fetch_fore_close("600089.SH", start=date(2026, 11, 9), end=date(2026, 11, 11),
                                        query=_fake_query({"query_history_k_data_plus": _history()}, calls))
    assert fore == {date(2026, 11, 9): D("29.90"), date(2026, 11, 11): D("30.50")}       # the empty (suspended) close is absent
    assert calls[0][1]["adjustflag"] == "2" and calls[0][1]["fields"] == "date,close"
