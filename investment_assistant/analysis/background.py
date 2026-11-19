"""Valuation and earnings growth for the check-up's background section (v3.5 spec §5.6). Pure functions.

``quarters`` is the list ``derivation.indicators.fiscal.financial_series`` returns for a company's raw financial
rows: one element per fiscal quarter, oldest first, with ``end`` (ISO date), ``metrics`` (per concept
``{"value", ...}``; a fourth quarter is derived as the annual figure less the first nine months) and ``ttm`` (per
concept, the sum of four contiguous quarters, ``value`` None when it cannot be formed). That series is built from
the filing versions available today, so it is not strictly point-in-time: ``pe_range`` pairs each session with the
latest quarter whose period ended on or before that session, not with what had been disclosed by then.

PE = close / (net income of the latest four quarters / latest diluted share count). Quarterly weighted diluted shares
cannot be derived for a fourth quarter, so the share count is that of the most recent quarter that has one.
"""
from __future__ import annotations

from datetime import date
from decimal import Decimal
from typing import Any

PE_WINDOW_SESSIONS = 252
GROWTH_QUARTERS = 4
YEAR_AGO_DAYS = (350, 380)              # the same quarter one year earlier


def _date(value: Any) -> date:
    return value if isinstance(value, date) else date.fromisoformat(str(value)[:10])


def _value(element: dict, concept: str) -> Decimal | None:
    raw = (element.get("metrics", {}).get(concept) or {}).get("value")
    return None if raw is None else Decimal(str(raw))


def _ordered(quarters: list[dict]) -> list[dict]:
    return sorted(quarters, key=lambda q: q["end"])


def _pe_at(ordered: list[dict], index: int, close: Decimal) -> dict:
    """PE with the quarters up to ``ordered[index]``."""
    raw = ((ordered[index].get("ttm") or {}).get("net_income") or {}).get("value")
    shares = next((s for q in reversed(ordered[:index + 1]) if (s := _value(q, "weighted_shares")) is not None), None)
    if raw is None or shares is None or shares <= 0:
        return {"status": "no_data", "pe": None}
    total = Decimal(str(raw))
    if total <= 0:
        return {"status": "loss", "pe": None}
    return {"status": "ok", "pe": Decimal(str(close)) / (total / shares)}


def ttm_pe(quarters: list[dict], *, close: Decimal) -> dict:
    """``{"status": "ok", "pe": Decimal}``, ``{"status": "loss", "pe": None}`` when the latest four quarters sum to
    a loss, ``{"status": "no_data", "pe": None}`` when no four-quarter net income or no share count is available."""
    ordered = _ordered(quarters)
    return _pe_at(ordered, len(ordered) - 1, close) if ordered else {"status": "no_data", "pe": None}


def pe_range(quarters: list[dict], bars: list[dict]) -> dict | None:
    """``{"low", "high", "position"}`` of the PE over the last 252 sessions, each priced with the latest quarter that
    had ended by then (see the module note on point-in-time), ``position`` in 0..1 for the last session; None when
    it cannot be computed (no PE on the last session, or no spread)."""
    ordered = _ordered(quarters)
    pes: list[Decimal | None] = []
    for bar in bars[-PE_WINDOW_SESSIONS:]:
        day = _date(bar["price_date"])
        index = max((i for i, q in enumerate(ordered) if _date(q["end"]) <= day), default=None)
        pes.append(None if index is None else _pe_at(ordered, index, Decimal(str(bar["close"])))["pe"])
    known = [pe for pe in pes if pe is not None]
    if not pes or pes[-1] is None or max(known) == min(known):
        return None
    low, high = min(known), max(known)
    return {"low": low, "high": high, "position": (pes[-1] - low) / (high - low)}


def _quarter_label(end: date) -> str:
    return f"{end.year}Q{(end.month - 1) // 3 + 1}"


def yoy_growth(quarters: list[dict]) -> list[dict]:
    """Revenue and net income growth against the same quarter a year earlier for the newest four quarters, newest
    first: ``{"period": "2026Q3", "revenue_yoy", "net_income_yoy"}``. Revenue growth is the series' own
    ``revenue_yoy``; net income growth is computed the same way against the quarter four places earlier. A growth is
    None when that quarter is missing, not a year earlier, or not positive (growth from a loss means nothing)."""
    ordered = _ordered(quarters)
    out = []
    for i in range(len(ordered) - 1, max(len(ordered) - 1 - GROWTH_QUARTERS, -1), -1):
        current = ordered[i]
        revenue = _value(current, "revenue_yoy")
        income = _value(current, "net_income")
        earlier = ordered[i - 4] if i >= 4 else None
        base = _value(earlier, "net_income") if earlier else None
        comparable = earlier is not None and YEAR_AGO_DAYS[0] <= (_date(current["end"]) - _date(earlier["end"])).days \
            <= YEAR_AGO_DAYS[1]
        out.append({"period": _quarter_label(_date(current["end"])), "revenue_yoy": revenue,
                    "net_income_yoy": income / base - 1 if comparable and income is not None and base is not None
                    and base > 0 else None})
    return out
