"""Valuation and earnings growth for the check-up's background section (v3.5 spec §5.6). Pure functions.

Quarterly rows are the ones ``data.repo.financial_quarters`` returns: one row per metric and period with
``metric`` (``net_income``, ``revenue``, ``weighted_shares``, ...), ``value``, ``period`` (quarter end, ISO date) and
``filed`` (disclosure date). A row without a value (sources disagree) is as good as missing.

PE = close / (net income of the latest four quarters / latest diluted share count). The four quarters must be
consecutive; with a quarter missing (for example a fourth quarter that is only reported inside the annual
report) there is no honest sum, so the answer is ``no_data`` rather than a PE built from the wrong quarters.
"""
from __future__ import annotations

from datetime import date
from decimal import Decimal
from typing import Any

PE_WINDOW_SESSIONS = 252
QUARTERS_PER_YEAR = 4
MAX_FOUR_QUARTER_SPAN_DAYS = 300        # four consecutive quarter ends are about 273 days apart
YEAR_AGO_DAYS = (350, 380)              # the same quarter one year earlier


def _date(value: Any) -> date | None:
    if value is None:
        return None
    return value if isinstance(value, date) else date.fromisoformat(str(value)[:10])


def _by_period(quarters: list[dict], metric: str, *, filed_by: date | None = None) -> dict[date, Decimal]:
    out: dict[date, Decimal] = {}
    for row in quarters:
        if row.get("metric") != metric or row.get("value") is None or row.get("conflict"):
            continue
        if filed_by is not None and not ((filed := _date(row.get("filed"))) is not None and filed <= filed_by):
            continue
        out[_date(row["period"])] = Decimal(str(row["value"]))
    return out


def _ttm(quarters: list[dict], *, filed_by: date | None = None) -> tuple[Decimal, Decimal] | None:
    """(net income of the latest four consecutive quarters, latest diluted shares), or None when not available."""
    income = _by_period(quarters, "net_income", filed_by=filed_by)
    shares = _by_period(quarters, "weighted_shares", filed_by=filed_by)
    periods = sorted(income, reverse=True)[:QUARTERS_PER_YEAR]
    if len(periods) < QUARTERS_PER_YEAR or (periods[0] - periods[-1]).days > MAX_FOUR_QUARTER_SPAN_DAYS or not shares:
        return None
    latest_shares = shares[max(shares)]
    if latest_shares <= 0:
        return None
    return sum(income[p] for p in periods), latest_shares


def ttm_pe(quarters: list[dict], *, close: Decimal) -> dict:
    """``{"status": "ok", "pe": Decimal}``, ``{"status": "loss", "pe": None}`` when the latest four quarters sum to
    a loss, ``{"status": "no_data", "pe": None}`` without four quarters of reports."""
    found = _ttm(quarters)
    if found is None:
        return {"status": "no_data", "pe": None}
    total, shares = found
    if total <= 0:
        return {"status": "loss", "pe": None}
    return {"status": "ok", "pe": Decimal(str(close)) / (total / shares)}


def pe_range(quarters: list[dict], bars: list[dict]) -> dict | None:
    """``{"low", "high", "position"}`` of the PE over the last 252 sessions (each session priced with the four
    quarters disclosed by then), ``position`` in 0..1 for the last session; None when it cannot be computed
    (no PE on the last session, or no spread)."""
    pes: list[Decimal | None] = []
    for bar in bars[-PE_WINDOW_SESSIONS:]:
        found = _ttm(quarters, filed_by=_date(bar["price_date"]))
        if found is None or found[0] <= 0:
            pes.append(None)
            continue
        total, shares = found
        pes.append(Decimal(str(bar["close"])) / (total / shares))
    known = [pe for pe in pes if pe is not None]
    if not pes or pes[-1] is None or max(known) == min(known):
        return None
    low, high = min(known), max(known)
    return {"low": low, "high": high, "position": (pes[-1] - low) / (high - low)}


def _quarter_label(end: date) -> str:
    return f"{end.year}Q{(end.month - 1) // 3 + 1}"


def yoy_growth(quarters: list[dict]) -> list[dict]:
    """Revenue and net income growth against the same quarter a year earlier for the newest four quarters,
    newest first: ``{"period": "2026Q3", "revenue_yoy", "net_income_yoy"}``. A growth is None when the year-ago
    quarter is missing or not positive (growth from a loss means nothing)."""
    income, revenue = _by_period(quarters, "net_income"), _by_period(quarters, "revenue")
    periods = sorted(set(income) | set(revenue), reverse=True)[:QUARTERS_PER_YEAR]

    def growth(series: dict[date, Decimal], period: date) -> Decimal | None:
        if period not in series:
            return None
        earlier = [q for q in series if YEAR_AGO_DAYS[0] <= (period - q).days <= YEAR_AGO_DAYS[1]]
        if not earlier or series[(base := max(earlier))] <= 0:
            return None
        return series[period] / series[base] - 1

    return [{"period": _quarter_label(p), "revenue_yoy": growth(revenue, p), "net_income_yoy": growth(income, p)}
            for p in periods]
