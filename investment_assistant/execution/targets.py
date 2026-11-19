"""Price levels of a signal-based plan and the share tranche of the staged exits (v3.5 spec §5.4–§5.5).

Pure functions on Decimals. Key price levels arrive as plain dicts ``{"price": Decimal, "kind": str}``;
``level_text`` maps a level kind to its Chinese label. Prices are rounded to the cent half-up.
"""

from __future__ import annotations

from decimal import Decimal

from investment_assistant.execution.plan_levels import _cent

HALF = Decimal("0.5")
STOP_FAR_ATR = Decimal(3)
ADOPTED_STOP_ATR = Decimal(2)  # 补录持仓的自动止损距离；成本不高于止损时的「风险」兜底
MIN_FILL_MULTIPLE = 2  # 补位的最低倍数
TARGET_COUNT = 3


def tranche_shares(quantity: int) -> int:
    """One tranche of the staged exits: a third of the shares held on the first target day, rounded
    down. One share is never split (0); two shares sell one share at the first target only (1)."""
    if quantity <= 1:
        return 0
    if quantity == 2:
        return 1
    return quantity // 3


def _pick_targets(
    *, base: Decimal, risk: Decimal, atr: Decimal, levels: list[dict], level_text: dict[str, str]
) -> tuple[list[Decimal], list[str], Decimal | None]:
    """The three targets measured from ``base`` (the entry midpoint / the cost) with ``risk`` as 1R.

    Levels at least 1R above ``base`` are taken nearest first, each at least 0.5 ATR above the
    previous one; levels closer than 1R are only reported as near resistance. A missing target is
    the smallest whole multiple of the risk that is at least 2R and at least 0.5 ATR above the
    previous target.
    """
    gap = HALF * atr
    one_r = base + risk
    above = sorted(
        ((_cent(Decimal(str(level["price"]))), level["kind"]) for level in levels),
        key=lambda item: item[0],
    )
    near = [price for price, _ in above if base < price < one_r]
    near_resistance = near[0] if near else None
    prices: list[Decimal] = []
    sources: list[str] = []
    for price, kind in above:
        if len(prices) == TARGET_COUNT:
            break
        if price < one_r:
            continue
        if prices and price < prices[-1] + gap:
            continue
        prices.append(price)
        sources.append(level_text.get(kind, kind))
    while len(prices) < TARGET_COUNT:
        multiple = MIN_FILL_MULTIPLE
        while True:
            price = _cent(base + multiple * risk)
            if not prices or price >= prices[-1] + gap:
                break
            multiple += 1
        prices.append(price)
        sources.append(f"风险的 {multiple} 倍")
    return prices, sources, near_resistance


def signal_levels(
    *, close: Decimal, atr: Decimal, signal_stop: Decimal, levels: list[dict], level_text: dict[str, str]
) -> dict:
    """Entry band, stop and three targets of a signal plan (spec §5.4).

    The band is the signal-day close ± 0.5 ATR. A stop closer than 0.5 ATR to the band's lower edge is
    widened to exactly 0.5 ATR below it; a stop more than 3 ATR below the close still gets a plan
    with the warning ``stop_far``. ``risk`` is the close minus the (widened) stop.
    """
    entry_low = _cent(close - HALF * atr)
    entry_high = _cent(close + HALF * atr)
    stop = _cent(signal_stop)
    if entry_low - stop < HALF * atr:
        stop = _cent(entry_low - HALF * atr)
    risk = _cent(close) - stop
    if risk <= 0:
        raise ValueError("risk must be positive")
    warnings: list[str] = []
    if risk > STOP_FAR_ATR * atr:
        warnings.append("stop_far")
    prices, sources, near_resistance = _pick_targets(
        base=_cent(close), risk=risk, atr=atr, levels=levels, level_text=level_text
    )
    return {
        "entry_low": entry_low,
        "entry_high": entry_high,
        "stop": stop,
        "target1": prices[0],
        "target2": prices[1],
        "target3": prices[2],
        "target_sources": sources,
        "risk": risk,
        "near_resistance": near_resistance,
        "warnings": warnings,
    }


def adopted_targets(
    *, cost: Decimal, close: Decimal, stop: Decimal, atr: Decimal, levels: list[dict], level_text: dict[str, str]
) -> dict:
    """The three targets of an adopted position (spec §5.4, with the controller's ruling of 2026-11-19): same rules
    as a signal plan, measured from ``base = max(cost, close)`` with ``risk = base - stop`` (the automatic stop is
    2 ATR under the close), so every target sits above the current price; a cost at or above the close changes
    nothing. A base at or below the stop has no positive risk; the fallback is risk = 2 ATR."""
    base = max(_cent(cost), _cent(close))
    risk = base - _cent(stop)
    if risk <= 0:
        risk = _cent(ADOPTED_STOP_ATR * atr)
    prices, sources, _ = _pick_targets(base=base, risk=risk, atr=atr, levels=levels, level_text=level_text)
    return {"target1": prices[0], "target2": prices[1], "target3": prices[2], "target_sources": sources}
