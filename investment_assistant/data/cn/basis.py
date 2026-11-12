"""Split-basis conversion of A-share daily bars (pure: no market, calendar or I/O imports).

Raw rows come in the unadjusted basis of their own day. The stored basis is the *current split basis*: prices move
by the product of the ratios of every split that took effect after the day, volume the other way, so the series is
continuous across a bonus issue / capital conversion, and ``execution.basis.bars_as_of`` can move it back to any
earlier day with the same ``(ex_date, ratio)`` events. Cash dividends are not folded into prices.
"""
from __future__ import annotations

from datetime import date
from decimal import ROUND_HALF_UP, Decimal
from typing import NamedTuple

_PLACES = Decimal("0.000001")
_PRICE_KEYS = ("open", "high", "low", "close")


class SplitEvent(NamedTuple):
    ex_date: date
    ratio: Decimal      # total-share multiple after the event: 10 bonus 8 convert 12 -> 3.0
    cash: Decimal       # pre-tax cash dividend per share (before the split), Decimal(0) when none


def _dec(value) -> Decimal | None:
    if value is None:
        return None
    return value if isinstance(value, Decimal) else Decimal(str(value))


def _price(value, after: Decimal) -> Decimal | None:
    number = _dec(value)
    return None if number is None else (number / after).quantize(_PLACES, rounding=ROUND_HALF_UP)


def to_split_basis(raw: list[dict], events: list[SplitEvent], *, fore_close: dict[date, Decimal] | None = None) -> list[dict]:
    """Rows of ``price_date, open, high, low, close, volume, prev_close`` (unadjusted, volume in shares) in the current
    split basis, with ``adj_close``, ``split_factor`` and ``cash_dividend`` added (see the module docstring)."""
    out = []
    for row in raw:
        day = row["price_date"]
        after = Decimal(1)
        factor = Decimal(1)
        cash = Decimal(0)
        for event in events:
            if event.ex_date > day:
                after *= Decimal(event.ratio)
            elif event.ex_date == day:
                factor *= Decimal(event.ratio)
                if event.cash > 0:
                    cash += Decimal(event.cash) / Decimal(event.ratio)
        converted = {key: _price(row.get(key), after) for key in _PRICE_KEYS}
        volume = row.get("volume")
        out.append({
            "price_date": day,
            **converted,
            "adj_close": fore_close[day] if fore_close is not None and day in fore_close else converted["close"],
            "volume": None if volume is None else int((Decimal(volume) * after).to_integral_value(ROUND_HALF_UP)),
            "split_factor": factor,
            "prev_close": _price(row.get("prev_close"), after),
            "cash_dividend": (cash / after).quantize(_PLACES, rounding=ROUND_HALF_UP) if cash > 0 else None,
        })
    return out
