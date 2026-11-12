"""Price-limit arithmetic for markets with daily limits (v3.4 A-share main board, ±10%).

Pure functions: no market, calendar or database access. The caller passes the limit percentage
(``Market.limit_pct``) and the previous close the data source reports.
"""

from __future__ import annotations

from decimal import ROUND_HALF_UP, Decimal

_CENT = Decimal("0.01")


def limit_band(prev_close: Decimal, pct: Decimal) -> tuple[Decimal, Decimal]:
    """(limit-up price, limit-down price): previous close × (1 ± pct), rounded half-up to the cent."""
    prev_close, pct = Decimal(str(prev_close)), Decimal(str(pct))
    return (
        (prev_close * (1 + pct)).quantize(_CENT, rounding=ROUND_HALF_UP),
        (prev_close * (1 - pct)).quantize(_CENT, rounding=ROUND_HALF_UP),
    )


def limit_state(close: Decimal, prev_close: Decimal | None, pct: Decimal | None) -> str:
    """'none' (no limit rule, or the close is inside the band), 'up' / 'down' (the close equals the
    limit price), 'unknown' (a limit rule applies but the previous close is missing)."""
    if pct is None:
        return "none"
    if prev_close is None:
        return "unknown"
    up, down = limit_band(prev_close, pct)
    close = Decimal(str(close))
    if close == up:
        return "up"
    if close == down:
        return "down"
    return "none"
