"""Swing points of a daily bar series (v3.5 spec §5.2). Pure function of the bars passed in.

A swing high is a session whose high is strictly above the highs of the ``k`` sessions before it and not below the
highs of the ``k`` sessions after it; when neighbouring highs are equal only the earliest of them counts. Swing lows
mirror this. A point is only known ``k`` sessions after it happened, so the result holds confirmed points only.
"""
from __future__ import annotations

from decimal import Decimal


def swing_points(bars: list[dict], *, k: int = 3) -> dict[str, list[dict]]:
    """``{"highs": [...], "lows": [...]}``, each item ``{"index", "date", "price"}``, ascending by index."""
    highs = [Decimal(str(b["high"])) for b in bars]
    lows = [Decimal(str(b["low"])) for b in bars]
    out: dict[str, list[dict]] = {"highs": [], "lows": []}
    for i in range(k, len(bars) - k):
        if highs[i] > max(highs[i - k:i]) and highs[i] >= max(highs[i + 1:i + k + 1]):
            out["highs"].append({"index": i, "date": bars[i]["price_date"], "price": highs[i]})
        if lows[i] < min(lows[i - k:i]) and lows[i] <= min(lows[i + 1:i + k + 1]):
            out["lows"].append({"index": i, "date": bars[i]["price_date"], "price": lows[i]})
    return out
