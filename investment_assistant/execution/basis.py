"""Share-basis conversion for daily bars and prices (pure, market-agnostic).

The convention every reader relies on:

- Bars read at one cutoff (``data.repo.read_bars``) are, as a whole, in the share basis after
  the last split known at that cutoff, however many bars the read asks for: the collector
  re-fetches its window on every run, and when the fetched window is in another basis than the
  stored bars it re-fetches every earlier stored date too and appends the lot as new revisions
  in one transaction (``data.adapters.bars.basis_change``).
- The split events read at the same cutoff (``data.repo.split_events``) are the splits already
  folded into those bars. One known gap, not handled here: Yahoo adjusts history the evening
  before a split takes effect and gives the split row only with that day's bar, so for that one
  run the bars are already in the new basis while the event is not stored yet.

Anything stored when it happened — plan levels before their split adjustment, trade prices,
a week-start share count — is in the basis of *that day*. To compare the two, move the bars
(or one price) to the basis in effect on that day: multiply prices by the product of the
factors of every split that took effect after it, divide volume by the same number. A split
on day S is in effect from S on, so a bar of day S and the levels adjusted on day S agree.

``splits`` is a list of ``(effective_day, factor)``; a factor above 1 is a forward split
(2 for 2-for-1), below 1 a reverse split (0.1 for 1-for-10). Stock dividends and bonus
issues of other markets enter the same way, as their own ``(day, factor)`` rows.
"""

from __future__ import annotations

from datetime import date
from decimal import Decimal

PRICE_KEYS = ("open", "high", "low", "close", "adj_close")
_STORED_PLACES = 6  # 日线入库保留 6 位小数；浮点换算后取回同一精度，不留 1e-14 级的尾差


def factor_after(splits: list[tuple[date, Decimal]], day: date) -> Decimal:
    """The product of the factors of the splits that took effect after ``day`` (1 when none)."""
    factor = Decimal(1)
    for split_day, split_factor in splits:
        if split_day > day:
            factor *= Decimal(split_factor)
    return factor


def _scaled(value, factor: Decimal):
    if value is None:
        return None
    if isinstance(value, Decimal):
        return value * factor
    return round(float(value) * float(factor), _STORED_PLACES)


def price_as_of(price, splits: list[tuple[date, Decimal]], day: date):
    """One price given in the basis after every split in ``splits``, moved to the basis in
    effect on ``day``. Decimal stays Decimal; anything else comes back as a float."""
    factor = factor_after(splits, day)
    return price if factor == 1 else _scaled(price, factor)


def bars_as_of(bars: list[dict], splits: list[tuple[date, Decimal]], day: date) -> list[dict]:
    """``bars`` (all in the basis after every split in ``splits``) moved to the basis in effect
    on ``day``. Every bar gets the same factor — the series stays continuous, so averages and
    ATR computed on the result are the ones seen on ``day``. With no split after ``day`` the
    input list is returned as is; otherwise new dicts, the input is never mutated."""
    factor = factor_after(splits, day)
    if factor == 1:
        return bars
    moved = []
    for bar in bars:
        row = dict(bar)
        for key in PRICE_KEYS:
            if key in row:
                row[key] = _scaled(row[key], factor)
        if row.get("volume") is not None:
            row["volume"] = int(round(Decimal(row["volume"]) / factor))
        moved.append(row)
    return moved
