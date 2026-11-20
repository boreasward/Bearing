"""Swing points of a daily bar series (v3.5 spec §5.2). Pure function of the bars passed in.

A swing high is a session whose high is strictly above the highs of the ``k`` sessions before it and not below the
highs of the ``k`` sessions after it; when neighbouring highs are equal only the earliest of them counts. Swing lows
mirror this. A point is only known ``k`` sessions after it happened, so the result holds confirmed points only.
"""
from __future__ import annotations

from datetime import date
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


def swing_low_since(history: list[dict], since: date | None, k: int) -> Decimal | None:
    """The latest swing low confirmed after ``since`` (the confirming bar is ``k`` sessions after the low);
    None when ``since`` is None or none has been confirmed since."""
    if since is None:
        return None
    lows = [
        point["price"]
        for point in swing_points(history, k=k)["lows"]
        if history[point["index"] + k]["price_date"] > since  # 确认那天晚于 since
    ]
    return lows[-1] if lows else None
