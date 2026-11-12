"""Eastmoney source: pure parsers on hand-written minimal fixtures plus the fetchers with an injected transport.

The field names in the fixtures are assumptions about the vendor responses; go-live step R3 compares them with real
responses (only the parse functions and the fixtures change when they differ). No network."""
import json
from datetime import UTC, date, datetime
from decimal import Decimal
from pathlib import Path

import pytest

from investment_assistant.data.fetch_policy import FetchError, Fetched
from investment_assistant.data.sources import cn_eastmoney as em

FIX = Path(__file__).parent / "fixtures" / "cn"
D = Decimal


def _text(name):
    return (FIX / name).read_text(encoding="utf-8")


def _json(name):
    return json.loads(_text(name))


class Transport:
    """A fake ``fetch``: records every call and answers with ``respond(url, params)`` (bytes or a Fetched)."""

    def __init__(self, respond):
        self.respond = respond
        self.calls = []

    def __call__(self, url, *, params=None, headers=None, target, **_):
        self.calls.append({"url": url, "params": dict(params or {}), "headers": headers, "target": target})
        return self.respond(url, dict(params or {}))


def _bytes(obj):
    return json.dumps(obj, ensure_ascii=False).encode()


# ---------------------------------------------------------------- news

def test_news_titles_lose_highlight_markup_and_time_is_utc():
    items, skipped = em.parse_news(_text("eastmoney_news.txt"), ticker="600089.SH")
    assert skipped == 2                                     # the empty title and the empty link
    assert [i["title"] for i in items] == ["特变电工：签订600089重大合同", "特变电工三季度业绩点评"]
    first = items[0]
    assert first["source"] == "eastmoney" and first["publisher"] == "中国证券报"
    assert first["url"] == "http://finance.eastmoney.com/a/202611123000000001.html"
    assert first["published_at"] == datetime(2026, 11, 12, 1, 30, tzinfo=UTC)       # Shanghai 09:30 -> 01:30Z
    assert items[1]["published_at"] == datetime(2026, 11, 11, 12, 5, 10, tzinfo=UTC)
    assert first["published_at"].utcoffset().total_seconds() == 0


def test_news_without_a_parsable_time_keeps_the_item_with_no_time():
    text = 'cb({"code":0,"result":{"cmsArticleWebOld":[{"date":"yesterday","mediaName":"m","title":"t","url":"http://a/1"}]}})'
    items, skipped = em.parse_news(text, ticker="600089.SH")
    assert skipped == 0 and items[0]["published_at"] is None


@pytest.mark.parametrize("text", ["", "not jsonp at all", "cb({broken})", 'cb({"code":0,"result":{}})', 'cb({"code":1,"msg":"限流"})'])
def test_news_garbage_is_a_parse_failure(text):
    with pytest.raises(FetchError) as exc:
        em.parse_news(text, ticker="600089.SH")
    assert exc.value.kind == "parse"


def test_fetch_news_asks_for_the_six_digit_code_and_reports_raw_and_skipped_counts():
    transport = Transport(lambda url, params: Fetched(_text("eastmoney_news.txt").encode()))
    rows = em.fetch_news("600089.SH", count=20, fetch=transport)
    assert [r["title"] for r in rows] == ["特变电工：签订600089重大合同", "特变电工三季度业绩点评"]
    assert rows.facts == {"fetched": 4, "skipped": 2}
    call = transport.calls[0]
    assert "eastmoney.com" in call["url"] and call["target"] == "news:600089.SH"
    param = json.loads(call["params"]["param"])
    assert param["keyword"] == "600089" and param["param"]["cmsArticleWebOld"]["pageSize"] == 20


# ---------------------------------------------------------------- earnings schedule

def test_earnings_schedule_keeps_main_board_first_appointed_dates():
    got = em.parse_schedule(_json("eastmoney_schedule.json"))
    assert got == {"600089.SH": date(2026, 10, 25), "000001.SZ": date(2026, 10, 24)}   # no 688 / 300 / 430, no empty date


def test_fetch_earnings_schedule_reads_every_page_of_one_report_period():
    def page(number):
        data = [{"SECURITY_CODE": "600089", "FIRST_APPOINT_DATE": "2026-10-25 00:00:00"}] if number == 1 else \
               [{"SECURITY_CODE": "601318", "FIRST_APPOINT_DATE": "2026-10-30 00:00:00"}]
        return _bytes({"result": {"pages": 2, "data": data}, "success": True})

    transport = Transport(lambda url, params: Fetched(page(int(params["pageNumber"]))))
    got = em.fetch_earnings_schedule(date(2026, 9, 30), fetch=transport)
    assert got == {"600089.SH": date(2026, 10, 25), "601318.SH": date(2026, 10, 30)}
    assert [c["params"]["pageNumber"] for c in transport.calls] == [1, 2]
    assert "2026-09-30" in transport.calls[0]["params"]["filter"]


def test_a_period_with_no_schedule_yet_is_an_empty_table_not_an_error():
    empty = _bytes({"result": None, "success": False, "message": "返回数据为空", "code": 9201})
    assert em.fetch_earnings_schedule(date(2026, 12, 31), fetch=Transport(lambda u, p: empty)) == {}


def test_earnings_schedule_error_payload_is_a_failure():
    bad = _bytes({"result": None, "success": False, "message": "服务繁忙", "code": 500})
    with pytest.raises(FetchError) as exc:
        em.fetch_earnings_schedule(date(2026, 12, 31), fetch=Transport(lambda u, p: bad))
    assert exc.value.kind == "parse"


# ---------------------------------------------------------------- statements

def _statements_transport():
    reports = _json("eastmoney_statements.json")
    return Transport(lambda url, params: Fetched(_bytes(reports[params["reportName"]])))


def test_statements_come_back_normalised_with_notice_dates_and_a_source_hash():
    transport = _statements_transport()
    stm = em.fetch_statements("600089.SH", fetch=transport)
    assert set(stm) == {"income", "balance", "cashflow", "source_url", "source_hash"}
    assert len(stm["source_hash"]) == 64 and "600089" in stm["source_url"]
    assert [c["params"]["reportName"] for c in transport.calls] == [
        "RPT_DMSK_FN_INCOME", "RPT_DMSK_FN_BALANCE", "RPT_DMSK_FN_CASHFLOW"]
    assert all('"600089"' in c["params"]["filter"] for c in transport.calls)
    q3 = next(r for r in stm["income"] if r["report_date"] == "2026-09-30")
    assert q3 == {"report_date": "2026-09-30", "notice_date": "2026-10-29", "report_type": "三季报",
                  "revenue": "390", "operating_income": "60", "net_income": "50", "net_income_parent": "45"}
    balance = stm["balance"][0]
    assert balance["assets"] == "1000" and balance["equity_parent"] == "350" and balance["cash"] == "80"
    assert "long_term_debt" not in balance and "bonds_payable" not in balance      # null / absent: the key is left out
    assert {r["report_date"] for r in stm["cashflow"]} == {"2026-06-30", "2026-09-30"}
    assert next(r for r in stm["cashflow"] if r["report_date"] == "2026-09-30")["investing_cash_flow"] == "-40"


def test_statement_hash_changes_when_any_response_changes():
    one = em.fetch_statements("600089.SH", fetch=_statements_transport())
    reports = _json("eastmoney_statements.json")
    reports["RPT_DMSK_FN_BALANCE"]["result"]["data"][0]["TOTAL_ASSETS"] = 1001
    two = em.fetch_statements("600089.SH", fetch=Transport(lambda u, p: Fetched(_bytes(reports[p["reportName"]]))))
    assert one["source_hash"] != two["source_hash"]
    assert one["source_hash"] == em.fetch_statements("600089.SH", fetch=_statements_transport())["source_hash"]


def test_statements_without_any_row_are_an_empty_failure():
    empty = _bytes({"result": None, "success": False, "message": "返回数据为空", "code": 9201})
    with pytest.raises(FetchError) as exc:
        em.fetch_statements("600089.SH", fetch=Transport(lambda u, p: empty))
    assert exc.value.kind == "empty"


# ---------------------------------------------------------------- term spread

def test_term_spread_is_ten_year_minus_two_year_and_skips_incomplete_days():
    transport = Transport(lambda url, params: Fetched(_text("eastmoney_yield.json").encode()))
    rows = em.fetch_term_spread(start=date(2026, 11, 1), end=date(2026, 11, 12), fetch=transport)
    assert rows == [{"obs_date": date(2026, 11, 9), "value": D("0.48")},
                    {"obs_date": date(2026, 11, 12), "value": D("0.47")}]     # 11-10 and 11-11 lack one end: skipped
    assert all(isinstance(r["value"], Decimal) for r in rows)
    flt = transport.calls[0]["params"]["filter"]
    assert "2026-11-01" in flt and "2026-11-12" in flt


def test_term_spread_with_no_rows_is_an_empty_list():
    empty = _bytes({"result": None, "success": False, "code": 9201})
    assert em.fetch_term_spread(start=date(2026, 11, 1), end=date(2026, 11, 12),
                                fetch=Transport(lambda u, p: empty)) == []


# ---------------------------------------------------------------- announcements (backup)

def _ann_page(items, total):
    return _bytes({"data": {"list": items, "page_index": 1, "page_size": 100, "total_hits": total}, "success": 1})


def _ann(code, day, title="某公告", column="临时公告", stock="600089"):
    return {"art_code": code, "title": title, "notice_date": f"{day} 00:00:00",
            "columns": [{"column_code": "001", "column_name": column}], "codes": [{"stock_code": stock}]}


def test_announcement_entries_carry_a_detail_link_and_the_vendor_number_as_key():
    page = _ann_page([_ann("AN202610291000", "2026-10-29", "2026年第三季度报告", "定期报告"),
                      _ann("AN202610201000", "2026-10-20"), _ann("AN202601011000", "2026-01-01")], 3)
    transport = Transport(lambda url, params: Fetched(page))
    rows = em.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12), fetch=transport)
    assert [r["ann_key"] for r in rows] == ["AN202610291000", "AN202610201000"]       # the January one is outside the window
    first = rows[0]
    assert first == {"ticker": "600089.SH", "ann_key": "AN202610291000", "title": "2026年第三季度报告",
                     "category": "定期报告", "announced_on": date(2026, 10, 29), "source": "eastmoney",
                     "url": "https://data.eastmoney.com/notices/detail/600089/AN202610291000.html"}
    assert transport.calls[0]["params"]["stock_list"] == "600089"


def test_announcements_stop_paging_once_a_page_reaches_before_the_window():
    pages = {1: _ann_page([_ann("A1", "2026-11-01"), _ann("A2", "2026-06-01")], 500)}
    transport = Transport(lambda url, params: Fetched(pages[int(params["page_index"])]))
    rows = em.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12), fetch=transport)
    assert [r["ann_key"] for r in rows] == ["A1"] and len(transport.calls) == 1


def test_announcements_garbage_payload_is_a_parse_failure():
    with pytest.raises(FetchError) as exc:
        em.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12),
                               fetch=Transport(lambda u, p: b"<html>blocked</html>"))
    assert exc.value.kind == "parse"


# ---------------------------------------------------------------- suspensions (Task 5's backup source)

@pytest.fixture(autouse=True)
def _fresh_suspension_cache():
    em._SUSPEND_CACHE.clear()
    yield
    em._SUSPEND_CACHE.clear()


def _day_of(params) -> str:
    return params["filter"].split("DATETIME='")[1].split("'")[0]


def test_suspended_days_are_one_query_per_trading_day_inside_the_window():
    by_day = {"2026-11-05": ["600089", "688001"], "2026-11-06": ["600089"], "2026-11-09": ["600089"],
              "2026-11-11": ["000001"], "2026-11-12": ["000001"]}

    def answer(url, params):
        rows = [{"SECURITY_CODE": code, "SUSPEND_START_DATE": "2026-11-05 00:00:00"} for code in by_day.get(_day_of(params), [])]
        return Fetched(_bytes({"result": {"pages": 1, "data": rows}, "success": True}) if rows
                       else _bytes({"result": None, "success": False, "code": 9201}))

    transport = Transport(answer)
    got = em.fetch_suspended_days(start=date(2026, 11, 1), end=date(2026, 11, 12), fetch=transport)
    # 2026-11-07/08 is a weekend (no query); 688001 is a STAR code and is dropped
    assert got == {"600089.SH": {date(2026, 11, 5), date(2026, 11, 6), date(2026, 11, 9)},
                   "000001.SZ": {date(2026, 11, 11), date(2026, 11, 12)}}
    flts = [c["params"]["filter"] for c in transport.calls]
    assert len(flts) == 9 and all(f.startswith('(MARKET="全部")(DATETIME=') for f in flts)
    assert transport.calls[0]["params"]["reportName"] == "RPT_CUSTOM_SUSPEND_DATA_INTERFACE"


def test_suspended_days_with_an_empty_table_is_an_empty_mapping():
    empty = _bytes({"result": None, "success": False, "code": 9201})
    assert em.fetch_suspended_days(start=date(2026, 11, 1), end=date(2026, 11, 12), fetch=Transport(lambda u, p: empty)) == {}


def test_a_suspension_listed_before_its_start_date_is_not_counted():
    rows = [{"SECURITY_CODE": "600089", "SUSPEND_START_DATE": "2026-11-12 00:00:00"}]
    transport = Transport(lambda url, params: Fetched(_bytes({"result": {"pages": 1, "data": rows}, "success": True})))
    got = em.fetch_suspended_days(start=date(2026, 11, 11), end=date(2026, 11, 12), fetch=transport)
    assert got == {"600089.SH": {date(2026, 11, 12)}}


def test_suspension_table_is_asked_once_per_day_for_all_tickers():
    transport = Transport(lambda url, params: Fetched(_bytes({"result": None, "success": False, "code": 9201})))
    em.fetch_suspended_days(start=date(2026, 11, 10), end=date(2026, 11, 12), fetch=transport)
    em.fetch_suspended_days(start=date(2026, 11, 10), end=date(2026, 11, 12), fetch=transport)
    assert len(transport.calls) == 3


def test_a_transport_failure_passes_through_unchanged():
    def boom(url, params):
        raise FetchError("HTTP 503", kind="http_5xx", status=503, attempts=[{"n": 3}])

    with pytest.raises(FetchError) as exc:
        em.fetch_news("600089.SH", fetch=Transport(boom))
    assert exc.value.kind == "http_5xx"


def test_default_transport_is_the_shared_net_layer_with_a_gap_between_requests(monkeypatch):
    seen = []

    def fake_get_bytes(url, **kwargs):
        seen.append(kwargs)
        return Fetched(_text("eastmoney_news.txt").encode())

    monkeypatch.setattr(em.net, "get_bytes", fake_get_bytes)
    assert len(em.fetch_news("600089.SH")) == 2
    assert seen[0]["min_interval"] == em.MIN_INTERVAL and seen[0]["target"] == "news:600089.SH"


def test_suspended_days_outside_the_calendar_coverage_are_not_invented():
    rows = [{"SECURITY_CODE": "600089", "SUSPEND_START_DATE": "2026-12-30 00:00:00"}]
    transport = Transport(lambda url, params: Fetched(_bytes({"result": {"pages": 1, "data": rows}, "success": True})))
    got = em.fetch_suspended_days(start=date(2026, 12, 28), end=date(2027, 1, 6), fetch=transport)
    assert got == {"600089.SH": {date(2026, 12, 30), date(2026, 12, 31)}}          # 2027 is not covered: no row, no query
    assert {_day_of(c["params"]) for c in transport.calls} == {"2026-12-28", "2026-12-29", "2026-12-30", "2026-12-31"}


def test_a_table_longer_than_the_page_cap_is_a_failure_not_a_truncation():
    page = _bytes({"result": {"pages": em.MAX_PAGES + 5, "data": [{"SECURITY_CODE": "600089", "FIRST_APPOINT_DATE": "2026-10-25"}]}})
    transport = Transport(lambda url, params: Fetched(page))
    with pytest.raises(FetchError) as exc:
        em.fetch_earnings_schedule(date(2026, 9, 30), fetch=transport)
    assert exc.value.kind == "parse" and len(transport.calls) == em.MAX_PAGES
    exact = _bytes({"result": {"pages": em.MAX_PAGES, "data": [{"SECURITY_CODE": "600089", "FIRST_APPOINT_DATE": "2026-10-25"}]}})
    assert em.fetch_earnings_schedule(date(2026, 9, 30), fetch=Transport(lambda u, p: Fetched(exact))) == {
        "600089.SH": date(2026, 10, 25)}


def test_announcements_that_keep_coming_past_the_page_cap_are_a_failure():
    def page(url, params):
        return Fetched(_ann_page([_ann(f"A{params['page_index']}", "2026-11-01")], 100000))

    with pytest.raises(FetchError) as exc:
        em.fetch_announcements("600089.SH", since=date(2026, 7, 1), until=date(2026, 11, 12), fetch=Transport(page))
    assert exc.value.kind == "parse"
