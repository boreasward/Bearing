"""Background of the check-up: trailing-four-quarter PE and its one-year range, year-over-year growth.

The functions read the series ``fiscal.financial_series`` derives from raw SEC facts, so the fixtures are raw facts:
a company reports the first three quarters on 10-Qs (a three-month and a year-to-date figure each) and the whole year
on the 10-K, which has no fourth-quarter fact; the fourth quarter only exists as the annual figure less nine months.
"""

from datetime import date
from decimal import Decimal as D

import pytest
from bars_support import make_bars

from investment_assistant.analysis.background import pe_range, ttm_pe, yoy_growth
from investment_assistant.derivation.indicators.fiscal import financial_series

QUARTER_STARTS_ENDS = [("01-01", "03-31"), ("04-01", "06-30"), ("07-01", "09-30")]


def fact(metric, value, start, end, *, form, unit="USD", basis="us-gaap:consolidated"):
    return {"metric": metric, "value": value, "unit": unit, "basis": basis, "start": start, "end": end,
            "period_kind": "duration", "form": form, "accession": "0000000001-24-000001", "filed": "2027-01-15",
            "source_url": "https://www.sec.gov/example", "concept": metric,
            "source_locator": f"{metric}/{start}/{end}", "source_hash": "public-fixture"}


def fiscal_year(year, income, *, revenue=None, shares=None, annual=True):
    """Raw facts of one calendar fiscal year. ``income`` and ``revenue`` are the four quarterly amounts: Q1 to Q3 as
    10-Q three-month facts plus the year-to-date figures, Q4 only inside the 10-K annual fact (left out with
    ``annual=False``). ``shares`` are three weighted-share counts (a 10-K has no fourth-quarter count)."""
    rows = []
    for metric, amounts, basis in (("net_income", income, "us-gaap:parent"),
                                   ("revenue", revenue, "us-gaap:consolidated")):
        if amounts is None:
            continue
        for (start, end), amount in zip(QUARTER_STARTS_ENDS, amounts):
            rows.append(fact(metric, amount, f"{year}-{start}", f"{year}-{end}", form="10-Q", basis=basis))
        for months, end in ((2, "06-30"), (3, "09-30")):     # the year-to-date figures the second and third 10-Q carry
            rows.append(fact(metric, sum(amounts[:months]), f"{year}-01-01", f"{year}-{end}", form="10-Q", basis=basis))
        if annual:
            rows.append(fact(metric, sum(amounts), f"{year}-01-01", f"{year}-12-31", form="10-K", basis=basis))
    for (start, end), count in zip(QUARTER_STARTS_ENDS, shares or []):
        rows.append(fact("weighted_shares", count, f"{year}-{start}", f"{year}-{end}", form="10-Q", unit="shares",
                         basis="us-gaap:reported_share_basis_unverified"))
    return rows


def test_pe_states():
    rows = fiscal_year(2025, (10, 20, 30, 40), shares=(10, 11, 12.5))
    quarters = financial_series(rows)
    assert quarters[-1]["metrics"]["net_income"]["method"] == "annual_minus_nine_months"   # Q4 only as the annual fact
    ok = ttm_pe(quarters, close=D("50"))
    # close / (four-quarter net income / latest share count); Q4 has no count, so the third quarter's is used
    assert ok["status"] == "ok" and ok["pe"] == D("50") / (D(100) / D("12.5")) == D("6.25")

    loss = ttm_pe(financial_series(fiscal_year(2025, (10, -20, 30, -60), shares=(10, 11, 12))), close=D("50"))
    assert loss == {"status": "loss", "pe": None}

    three_quarters = fiscal_year(2025, (10, 20, 30, 40), shares=(10, 11, 12), annual=False)   # no annual report yet
    assert ttm_pe(financial_series(three_quarters), close=D("50")) == {"status": "no_data", "pe": None}
    no_shares = financial_series(fiscal_year(2025, (10, 20, 30, 40)))
    assert ttm_pe(no_shares, close=D("50")) == {"status": "no_data", "pe": None}
    assert ttm_pe([], close=D("50")) == {"status": "no_data", "pe": None}


def test_pe_uses_the_newest_four_quarters_and_the_newest_share_count():
    rows = (fiscal_year(2024, (5, 5, 5, 5), shares=(100, 100, 100))
            + fiscal_year(2025, (10, 20, 30, 40), shares=(100, 100, 200)))
    assert ttm_pe(financial_series(rows), close=D("50"))["pe"] == D(50) / (D(100) / D(200))


def test_pe_range_prices_each_session_with_the_latest_ended_quarter():
    rows = (fiscal_year(2024, (20, 20, 20, 20), shares=(100, 100, 100))
            + fiscal_year(2025, (25, 25, 25, 25), shares=(100, 100, 100)))
    quarters = financial_series(rows)
    # Until 2025-03-31 the latest four quarters are the 2024 ones (80); from that day 2025Q1 replaces 2024Q1 (85).
    bars = make_bars([15, 16, 17, 18], start=date(2025, 3, 27))            # Thu, Fri, Mon (03-31), Tue
    expected = [D(15) / D("0.8"), D(16) / D("0.8"), D(17) / D("0.85"), D(18) / D("0.85")]
    got = pe_range(quarters, bars)
    assert got == {"low": min(expected), "high": max(expected),
                   "position": (expected[-1] - min(expected)) / (max(expected) - min(expected))}
    assert got["low"] == D("18.75") and got["position"] == D(1)


def test_pe_range_is_none_without_a_pe_today():
    bars = make_bars([20, 22, 24], start=date(2026, 1, 5))
    assert pe_range([], bars) is None
    loss = financial_series(fiscal_year(2025, (10, -20, 30, -60), shares=(10, 11, 12)))
    assert pe_range(loss, bars) is None
    steady = financial_series(fiscal_year(2025, (25, 25, 25, 25), shares=(100, 100, 100)))
    before_a_sum = make_bars([20, 22, 24], start=date(2025, 6, 2))     # no four-quarter sum exists yet
    assert pe_range(steady, before_a_sum) is None


def test_yoy_growth_last_four_quarters():
    rows = (fiscal_year(2024, (10, 12, 14, 16), revenue=(100, 110, 120, 130))
            + fiscal_year(2025, (20, 18, 28, 24), revenue=(150, 121, 180, 169)))
    got = yoy_growth(financial_series(rows))
    assert [g["period"] for g in got] == ["2025Q4", "2025Q3", "2025Q2", "2025Q1"]       # newest first
    assert [g["net_income_yoy"] for g in got] == [D("0.5"), D(1), D("0.5"), D(1)]   # 24/16, 28/14, 18/12, 20/10 less 1
    assert [float(g["revenue_yoy"]) for g in got] == pytest.approx(
        [169 / 130 - 1, 180 / 120 - 1, 121 / 110 - 1, 150 / 100 - 1])


def test_yoy_growth_is_none_without_a_positive_year_ago_quarter():
    rows = fiscal_year(2024, (-10, 12, 14, 16), revenue=(100, 110, 120, 130)) + \
        fiscal_year(2025, (20, 18, 28, 24), revenue=(150, 121, 180, 169))
    got = {g["period"]: g for g in yoy_growth(financial_series(rows))}
    assert got["2025Q1"]["net_income_yoy"] is None                    # the year-ago quarter lost money
    assert float(got["2025Q1"]["revenue_yoy"]) == pytest.approx(0.5)
    assert got["2025Q2"]["net_income_yoy"] == D("0.5")
    one_year = yoy_growth(financial_series(fiscal_year(2025, (20, 18, 28, 24), revenue=(150, 121, 180, 169))))
    assert [(g["revenue_yoy"], g["net_income_yoy"]) for g in one_year] == [(None, None)] * 4   # nothing a year earlier
    assert yoy_growth([]) == []
