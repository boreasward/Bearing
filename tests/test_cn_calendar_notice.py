"""SSE calendar coverage notice and the baostock cross-check (no network)."""
from datetime import UTC, date, datetime

import pytest

import investment_assistant.core.market as market
from investment_assistant.data import calendar
from investment_assistant.data.calendars import sse
from investment_assistant.data.cn import calendar_check
from investment_assistant.data.fetch_policy import FetchError


@pytest.mark.parametrize("today, expected", [
    (date(2026, 12, 1), None),
    (date(2026, 12, 2), "交易日历只更新到 2026-12-31，还剩 29 天；请更新 config/calendars/sse.json"),
    (date(2026, 12, 31), "交易日历只更新到 2026-12-31，还剩 0 天；请更新 config/calendars/sse.json"),
    (date(2027, 1, 2), "交易日历已过期：休市表只更新到 2026-12-31，请更新 config/calendars/sse.json"),
])
def test_sse_notice(today, expected):
    assert sse.notice(today, date(2026, 12, 31), 30) == expected


def test_coverage_notice_dispatches_by_market():
    covered = sse.covered_through()
    assert calendar.coverage_notice(date(2026, 12, 31), warn_days=30) is None            # US: never
    with market.use("cn"):
        assert calendar.coverage_notice(covered, warn_days=30) == sse.notice(covered, covered, 30)
        assert calendar.coverage_notice(date(2025, 1, 2), warn_days=30) is None
        assert "已过期" in calendar.coverage_notice(date(2027, 3, 1), warn_days=30)


def test_us_never_has_a_notice():
    assert calendar.coverage_notice(date(2026, 12, 31), warn_days=30) is None
    assert calendar.coverage_notice(date(2099, 1, 1), warn_days=30) is None


def test_sse_covered_from_is_the_table_start():
    assert sse.covered_from() == date(2025, 1, 1)


LOCAL = {date(2026, 1, 2): True, date(2026, 1, 3): False, date(2026, 1, 5): True, date(2026, 2, 17): False}


def test_compare_calendars_lists_only_disagreements_inside_the_remote_set():
    remote = {date(2026, 1, 2): True, date(2026, 1, 3): True, date(2026, 2, 17): True, date(2026, 1, 5): True}
    # 01-04 is not in the remote set so it is never compared (and never asked of the local calendar)
    asked = []

    def local(d):
        asked.append(d)
        return LOCAL[d]

    assert calendar_check.compare_calendars(local, remote, start=date(2026, 1, 1), end=date(2026, 12, 31)) == [date(2026, 1, 3), date(2026, 2, 17)]
    assert set(asked) == set(remote)
    assert calendar_check.compare_calendars(local, remote, start=date(2026, 2, 1), end=date(2026, 2, 28)) == [date(2026, 2, 17)]
    assert calendar_check.compare_calendars(local, {}, start=date(2026, 1, 1), end=date(2026, 12, 31)) == []


NOW = datetime(2026, 11, 12, 11, 0, tzinfo=UTC)


def _rows(*pairs):
    return [{"calendar_date": d, "is_trading_day": flag} for d, flag in pairs]


def test_check_returns_one_sentence_or_nothing(monkeypatch):
    def query_all_agree(name, **kwargs):
        assert name == "query_trade_dates"
        return _rows(("2026-11-13", "1"), ("2026-11-14", "0"), ("2026-11-15", "0"), ("2026-11-16", "1"))

    with market.use("cn"):
        assert calendar_check.check(NOW, query=query_all_agree) == []

        def query_disagree(name, **kwargs):
            return _rows(("2026-11-13", "1"), ("2026-11-14", "1"), ("2026-11-16", "0"))

        assert calendar_check.check(NOW, query=query_disagree) == [
            "交易日历核对：baostock 与手工表在 2026-11-14 等 2 天不一致，以手工表为准"]


def test_check_only_compares_dates_inside_the_manual_table(monkeypatch):
    seen = {}

    def query(name, **kwargs):
        seen.update(kwargs)
        return _rows(("2027-01-04", "0"), ("2026-12-31", "1"))      # 2027 is outside the table: ignored

    with market.use("cn"):
        assert calendar_check.check(NOW, query=query) == []
    assert seen["end_date"] == "2026-12-31"


def test_check_swallows_a_baostock_failure_and_says_nothing(monkeypatch):
    def query(name, **kwargs):
        raise FetchError("baostock down", kind="network")

    with market.use("cn"):
        assert calendar_check.check(NOW, query=query) == []

        def broken(name, **kwargs):
            return [{"unexpected": 1}]

        assert calendar_check.check(NOW, query=broken) == []


def test_check_defaults_to_the_baostock_client(monkeypatch):
    from investment_assistant.data.cn import baostock_client

    calls = []
    monkeypatch.setattr(baostock_client, "query", lambda name, **kw: calls.append(name) or [])
    with market.use("cn"):
        assert calendar_check.check(NOW) == []
    assert calls == ["query_trade_dates"]


def test_covered_range_is_the_sse_table_for_cn_and_none_for_us():
    assert calendar.covered_range() is None
    with market.use("cn"):
        assert calendar.covered_range() == (date(2025, 1, 1), sse.covered_through())
    # the cross-check is a no-op outside the A-share market
    assert calendar_check.check(NOW, query=lambda name, **kw: pytest.fail("not asked")) == []
