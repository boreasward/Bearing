"""Split-basis conversion of A-share daily bars (pure) and its fit with execution.basis."""
from datetime import date
from decimal import Decimal as D

import pytest

from investment_assistant.data.cn.basis import SplitEvent, to_split_basis
from investment_assistant.execution.basis import bars_as_of

EVENT = SplitEvent(date(2025, 7, 29), D("3.0"), D("0.3"))
RAW = [
    {"price_date": date(2025, 7, 28), "open": D("360"), "high": D("362"), "low": D("355"), "close": D("360.00"), "volume": 300_000, "prev_close": D("358")},
    {"price_date": date(2025, 7, 29), "open": D("118"), "high": D("121"), "low": D("117"), "close": D("120.00"), "volume": 900_000, "prev_close": D("119.90")},
]


def test_prices_are_continuous_across_the_event_and_volume_is_rebased():
    rows = {r["price_date"]: r for r in to_split_basis(RAW, [EVENT])}
    before, ex = rows[date(2025, 7, 28)], rows[date(2025, 7, 29)]
    assert (before["open"], before["high"], before["low"], before["close"]) == (D("120.000000"), D("120.666667"), D("118.333333"), D("120.000000"))
    assert (before["volume"], before["split_factor"], before["prev_close"], before["cash_dividend"]) == (900_000, D("1"), D("119.333333"), None)
    assert (ex["close"], ex["volume"], ex["split_factor"], ex["prev_close"], ex["cash_dividend"]) == (D("120.000000"), 900_000, D("3.0"), D("119.900000"), D("0.100000"))   # 0.3 / 3.0


def test_full_adjusted_close_comes_from_the_source_when_given():
    rows = to_split_basis(RAW, [EVENT], fore_close={date(2025, 7, 28): D("119.5"), date(2025, 7, 29): D("120.00")})
    assert [r["adj_close"] for r in rows] == [D("119.5"), D("120.00")]


def test_adjusted_close_defaults_to_the_converted_close():
    rows = to_split_basis(RAW, [EVENT])
    assert [r["adj_close"] for r in rows] == [D("120.000000"), D("120.000000")]


def test_no_event_rows_are_identical_to_raw():
    rows = to_split_basis(RAW, [])
    assert [(r["close"], r["volume"], r["split_factor"], r["cash_dividend"]) for r in rows] == [(D("360.000000"), 300_000, D("1"), None), (D("120.000000"), 900_000, D("1"), None)]
    assert [r["prev_close"] for r in rows] == [D("358"), D("119.90")]
    assert [r["price_date"] for r in rows] == [date(2025, 7, 28), date(2025, 7, 29)]


def test_missing_prev_close_stays_none():
    rows = to_split_basis([{**RAW[0], "prev_close": None}], [EVENT])
    assert rows[0]["prev_close"] is None


def test_two_events_multiply_for_the_dates_before_both():
    first = SplitEvent(date(2025, 7, 29), D("3.0"), D("0"))
    second = SplitEvent(date(2025, 7, 31), D("2.0"), D("0.4"))
    raw = [
        {"price_date": date(2025, 7, 28), "open": D("600"), "high": D("600"), "low": D("600"), "close": D("600"), "volume": 100, "prev_close": None},
        {"price_date": date(2025, 7, 30), "open": D("200"), "high": D("200"), "low": D("200"), "close": D("200"), "volume": 300, "prev_close": D("198")},
        {"price_date": date(2025, 7, 31), "open": D("100"), "high": D("100"), "low": D("100"), "close": D("100"), "volume": 600, "prev_close": D("99")},
    ]
    rows = {r["price_date"]: r for r in to_split_basis(raw, [first, second])}
    assert rows[date(2025, 7, 28)]["close"] == D("100.000000") and rows[date(2025, 7, 28)]["volume"] == 600     # / (3 * 2)
    assert rows[date(2025, 7, 30)]["close"] == D("100.000000") and rows[date(2025, 7, 30)]["volume"] == 600     # / 2
    assert rows[date(2025, 7, 30)]["prev_close"] == D("99.000000")
    assert rows[date(2025, 7, 31)]["close"] == D("100.000000") and rows[date(2025, 7, 31)]["split_factor"] == D("2.0")
    assert rows[date(2025, 7, 31)]["cash_dividend"] == D("0.200000")        # 0.4 / 2.0 / 1
    assert rows[date(2025, 7, 30)]["cash_dividend"] is None and rows[date(2025, 7, 30)]["split_factor"] == D("1")


def test_cash_only_event_changes_no_price_and_records_the_dividend():
    cash_only = SplitEvent(date(2025, 7, 29), D("1"), D("0.5"))
    rows = {r["price_date"]: r for r in to_split_basis(RAW, [cash_only])}
    assert rows[date(2025, 7, 28)]["close"] == D("360.000000")
    assert rows[date(2025, 7, 29)]["cash_dividend"] == D("0.500000") and rows[date(2025, 7, 29)]["split_factor"] == D("1")


def test_rounding_is_half_up_at_six_places():
    raw = [{"price_date": date(2025, 7, 28), "open": D("1"), "high": D("1"), "low": D("1"), "close": D("1"), "volume": 1, "prev_close": None}]
    rows = to_split_basis(raw, [SplitEvent(date(2025, 7, 29), D("8"), D("0"))])
    assert rows[0]["close"] == D("0.125000")
    odd = to_split_basis([{**raw[0], "close": D("0.000005")}], [SplitEvent(date(2025, 7, 29), D("2"), D("0"))])
    assert odd[0]["close"] == D("0.000003")      # 0.0000025 rounds half up


def _float_bar(row):
    return {key: float(value) if isinstance(value, D) else value for key, value in row.items()}


def test_stored_in_the_current_split_basis_bars_as_of_restores_the_old_basis():      # 拆股口径：除权因子接入 execution.basis
    stored = [{**r, "adj_close": r["close"], "price_date": r["price_date"]} for r in to_split_basis(RAW, [EVENT])]
    old = bars_as_of([_float_bar(r) for r in stored], [(date(2025, 7, 29), D("3.0"))], date(2025, 7, 28))
    assert next(b for b in old if b["price_date"] == date(2025, 7, 28))["close"] == pytest.approx(360.0)
    assert next(b for b in old if b["price_date"] == date(2025, 7, 28))["volume"] == 300_000
