"""Background of the check-up: trailing-four-quarter PE and its one-year range, year-over-year growth."""

from datetime import date, timedelta
from decimal import Decimal as D

from bars_support import make_bars

from investment_assistant.analysis.background import pe_range, ttm_pe, yoy_growth

ENDS = [date(2024, 12, 31), date(2025, 3, 31), date(2025, 6, 30), date(2025, 9, 30),
        date(2025, 12, 31), date(2026, 3, 31), date(2026, 6, 30), date(2026, 9, 30)]


def row(metric, period, value, *, filed=None, conflict=False):
    """A row as ``data.repo.financial_quarters`` returns it (ISO strings for the dates)."""
    filed = filed or period + timedelta(days=35)
    return {"metric": metric, "value": value, "unit": "USD", "period": period.isoformat(), "start": None,
            "form": "10-Q", "filed": filed.isoformat(), "conflict": conflict}


def quarters(income, *, revenue=None, shares=100, ends=ENDS):
    rows = [row("net_income", e, v) for e, v in zip(ends, income)]
    rows += [row("revenue", e, v) for e, v in zip(ends, revenue or [])]
    rows += [row("weighted_shares", e, shares) for e in ends]
    return sorted(rows, key=lambda r: (r["period"], r["metric"]), reverse=True)


def test_pe_states():
    four = quarters([10, 20, 30, 40], ends=ENDS[-4:], shares=D("12.5"))
    ok = ttm_pe(four, close=D("50"))
    assert ok["status"] == "ok" and ok["pe"] == D("50") / (D(100) / D("12.5"))      # close / (sum / latest shares)
    assert ok["pe"] == D(50) / D(8)

    loss = ttm_pe(quarters([10, -20, 30, -40], ends=ENDS[-4:]), close=D("50"))
    assert loss == {"status": "loss", "pe": None}

    assert ttm_pe(quarters([10, 20, 30], ends=ENDS[-3:]), close=D("50")) == {"status": "no_data", "pe": None}
    assert ttm_pe([], close=D("50")) == {"status": "no_data", "pe": None}


def test_pe_uses_the_newest_four_quarters_and_the_newest_share_count():
    rows = quarters([5, 5, 5, 5, 10, 20, 30, 40], shares=100)
    for r in rows:
        if r["metric"] == "weighted_shares" and r["period"] == ENDS[-1].isoformat():
            r["value"] = 200                                                          # the latest quarter's count wins
    assert ttm_pe(rows, close=D("50"))["pe"] == D(50) / (D(100) / D(200))


def test_pe_is_no_data_not_wrong_when_a_quarter_is_missing_or_unusable():
    gap = quarters([10, 20, 30, 40], ends=[ENDS[0], ENDS[2], ENDS[3], ENDS[4]])      # 2025Q1 is missing
    assert ttm_pe(gap, close=D("50"))["status"] == "no_data"
    conflicted = quarters([10, 20, 30, 40], ends=ENDS[-4:])
    next(r for r in conflicted if r["metric"] == "net_income")["value"] = None        # sources disagree: no value
    assert ttm_pe(conflicted, close=D("50"))["status"] == "no_data"
    no_shares = [r for r in quarters([10, 20, 30, 40], ends=ENDS[-4:]) if r["metric"] != "weighted_shares"]
    assert ttm_pe(no_shares, close=D("50"))["status"] == "no_data"


def test_pe_range_prices_each_session_with_the_quarters_disclosed_by_then():
    bars = make_bars([20, 22, 24, 18, 21], start=date(2026, 1, 5))
    rows = quarters([25, 25, 25, 25], ends=ENDS[:4], shares=100)                       # EPS 1: PE = close
    assert pe_range(rows, bars) == {"low": D(18), "high": D(24), "position": D("0.5")}
    # The 2025Q4 report (net income 50) arrives on the third session and replaces the oldest quarter: EPS 1.25.
    rows += [row("net_income", ENDS[4], 50, filed=bars[2]["price_date"]),
             row("weighted_shares", ENDS[4], 100, filed=bars[2]["price_date"])]
    expected = [D(20), D(22), D(24) / D("1.25"), D(18) / D("1.25"), D(21) / D("1.25")]
    got = pe_range(rows, bars)
    assert got == {"low": min(expected), "high": max(expected),
                   "position": (expected[-1] - min(expected)) / (max(expected) - min(expected))}


def test_pe_range_is_none_without_a_pe_today():
    bars = make_bars([20, 22, 24])
    assert pe_range([], bars) is None
    loss = quarters([10, -20, 30, -40], ends=ENDS[:4])
    assert pe_range(loss, bars) is None
    # a report disclosed after the last session does not exist yet for it
    late = quarters([25, 25, 25, 25], ends=ENDS[:4])
    for r in late:
        r["filed"] = (bars[-1]["price_date"] + timedelta(days=1)).isoformat()
    assert pe_range(late, bars) is None


def test_yoy_growth_last_four_quarters():
    income = [10, 12, 14, 16, 25, 18, 28, 24]
    revenue = [100, 110, 120, 130, 150, 121, 180, 169]
    got = yoy_growth(quarters(income, revenue=revenue))
    assert [g["period"] for g in got] == ["2026Q3", "2026Q2", "2026Q1", "2025Q4"]      # newest first
    assert [g["net_income_yoy"] for g in got] == [D(24) / D(16) - 1, D(28) / D(14) - 1, D(18) / D(12) - 1,
                                                  D(25) / D(10) - 1]
    assert [g["revenue_yoy"] for g in got] == [D(169) / D(130) - 1, D(180) / D(120) - 1, D(121) / D(110) - 1,
                                               D(150) / D(100) - 1]
    assert [g["net_income_yoy"] for g in got] == [D("0.5"), D(1), D("0.5"), D("1.5")]


def test_yoy_growth_is_none_without_a_positive_year_ago_quarter():
    rows = quarters([-10, 12, 14, 16, 20], revenue=[100, 110, 120, 130, 150], ends=ENDS[:5])
    got = {g["period"]: g for g in yoy_growth(rows)}
    assert got["2025Q4"]["net_income_yoy"] is None                    # the year-ago quarter lost money
    assert got["2025Q4"]["revenue_yoy"] == D("0.5")
    assert got["2025Q3"]["revenue_yoy"] is None                       # no quarter a year before it
    assert yoy_growth([]) == []
