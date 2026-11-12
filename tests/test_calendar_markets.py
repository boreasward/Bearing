import json
from datetime import UTC, date, datetime
from pathlib import Path

import pytest

from investment_assistant.core import market
from investment_assistant.data import calendar
from investment_assistant.data.calendars import sse

SSE_TABLE = Path(__file__).resolve().parents[1] / "config" / "calendars" / "sse.json"


def test_us_calendar_unchanged():
    assert calendar.is_trading_day(date(2026, 11, 26)) is False      # Thanksgiving
    assert calendar.add_trading_days(date(2026, 11, 25), 1) == date(2026, 11, 27)
    assert date(2026, 11, 26) in calendar.nyse_holidays(2026)


def test_sse_holidays_and_weekends():
    with market.use("cn"):
        assert calendar.is_trading_day(date(2026, 10, 1)) is False   # 国庆
        assert calendar.is_trading_day(date(2026, 10, 10)) is False  # 调休的周六不开市
        assert calendar.is_trading_day(date(2026, 11, 12)) is True
        # 2026 国庆休市表：10-01、10-02、10-05、10-06、10-07 休市，10-08（周四）开市
        assert calendar.add_trading_days(date(2026, 9, 30), 1) == date(2026, 10, 8)
        assert calendar.trading_days_between(date(2026, 9, 28), date(2026, 10, 9)) == [
            date(2026, 9, 28), date(2026, 9, 29), date(2026, 9, 30), date(2026, 10, 8), date(2026, 10, 9)]


def test_sse_does_not_use_us_holidays():
    with market.use("cn"):
        assert calendar.is_trading_day(date(2026, 11, 26)) is True    # Thanksgiving is an SSE trading day
    assert calendar.is_trading_day(date(2026, 10, 1)) is True         # and the NYSE trades on 国庆


def test_sse_outside_coverage_raises():
    with market.use("cn"):
        for day in (date(2024, 12, 31), date(2027, 1, 4)):
            with pytest.raises(calendar.CalendarNotCovered, match="calendar_not_covered"):
                calendar.is_trading_day(day)
        with pytest.raises(calendar.CalendarNotCovered):
            calendar.add_trading_days(date(2026, 12, 30), 3)
        with pytest.raises(calendar.CalendarNotCovered):
            calendar.trading_days_between(date(2026, 12, 28), date(2027, 1, 5))


def test_calendar_not_covered_message_and_type():
    with market.use("cn"), pytest.raises(ValueError, match="^calendar_not_covered: 交易日历未更新到 2027 年"):
        calendar.is_trading_day(date(2027, 1, 4))
    assert sse.covered_through() == date(2026, 12, 31)


def test_last_completed_trading_day_uses_market_timezone():
    now = datetime(2026, 11, 12, 2, 0, tzinfo=UTC)    # 上海 11-12 10:00，纽约 11-11 21:00
    assert calendar.last_completed_trading_day(now) == date(2026, 11, 10)
    with market.use("cn"):
        assert calendar.last_completed_trading_day(now) == date(2026, 11, 11)


def test_sse_table_shape():
    table = json.loads(SSE_TABLE.read_text(encoding="utf-8"))
    assert (table["name"], table["covered_from"], table["covered_through"]) == ("sse", "2025-01-01", "2026-12-31")
    assert all(date.fromisoformat(d).isoweekday() <= 5 for d in table["closed"])
    assert table["closed"] == sorted(set(table["closed"]))
    assert all(table["covered_from"] <= d <= table["covered_through"] for d in table["closed"])
    assert "2025-10-01" in table["closed"] and "2026-02-17" in table["closed"]
