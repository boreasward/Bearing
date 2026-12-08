"""Golden cases of the execution-side pure functions of Go's internal/domain/targets: hand-written edge cases plus
generated ones from a fixed seed. The account data is made up."""

from __future__ import annotations

import random
from decimal import Decimal as D

from investment_assistant.execution import targets
from scripts.contracts.golden_cases._execution import SEED, case, money, one_file_each


LEVEL_TEXT = {"swing_high": "波段高点", "gap_top": "缺口上沿", "ma20": "20 日线"}


def random_levels(rng: random.Random, close: D) -> list:
    return [
        {"price": money(rng, float(close) * 0.9, float(close) * 1.3, rng.choice([2, 4, 6])),
         "kind": rng.choice(["swing_high", "gap_top", "ma20", "ma200"])}
        for _ in range(rng.randint(0, 6))
    ]


def targets_cases() -> dict:
    rng = random.Random(SEED + 1)
    tranche = [case(f"q-{n}", {"quantity": n}, lambda n=n: targets.tranche_shares(n))
               for n in (-1, 0, 1, 2, 3, 4, 5, 9, 10, 100, 101)]

    signal_args = [
        ("near-resistance", "100", "2", "96", [("103", "swing_high"), ("112", "gap_top"), ("99", "ma20")]),
        ("no-levels", "100", "2", "96", []),
        ("widened-stop", "100", "2", "98.80", []),
        ("far-stop", "100", "2", "93", []),
        ("half-atr-apart", "100", "2", "96", [("105", "swing_high"), ("105.50", "gap_top"), ("110", "swing_high")]),
        ("equal-prices", "100", "2", "96", [("110", "gap_top"), ("110", "swing_high"), ("111.005", "unknown_kind")]),
        ("zero-atr-and-stop-at-close", "100", "0", "100", []),
        ("float-like", "187.34", "4.123456", "178.999999", [("199.994999", "ma20")]),
    ]
    signal = [(name, D(c), D(a), D(s), [{"price": D(p), "kind": k} for p, k in levels])
              for name, c, a, s, levels in signal_args]
    for i in range(40):
        close = money(rng, 3, 800, rng.choice([2, 6]))
        atr = money(rng, 0.01, float(close) * 0.08 + 0.02, 6)
        signal.append((f"random-{i}", close, atr, money(rng, float(close) * 0.8, float(close), 4), random_levels(rng, close)))
    signal_levels = [
        case(name, {"close": close, "atr": atr, "signal_stop": stop, "levels": levels, "level_text": LEVEL_TEXT},
             lambda close=close, atr=atr, stop=stop, levels=levels: targets.signal_levels(
                 close=close, atr=atr, signal_stop=stop, levels=levels, level_text=LEVEL_TEXT))
        for name, close, atr, stop, levels in signal
    ]

    adopted = [
        ("cost-at-close", D("100"), D("100"), D("96"), D("2"), [{"price": D("103"), "kind": "swing_high"}]),
        ("cost-below-stop", D("100"), D("100"), D("101"), D("2"), []),
        ("cost-below-close", D("80"), D("100"), D("96"), D("2"), [{"price": D("108"), "kind": "swing_high"}]),
        ("cost-above-close", D("130.000000"), D("100.000000"), D("96.000000"), D("2.000000"), []),
    ]
    for i in range(30):
        close = money(rng, 3, 800, 6)
        adopted.append((f"random-{i}", money(rng, float(close) * 0.7, float(close) * 1.3, 6), close,
                        money(rng, float(close) * 0.85, float(close) * 1.05, 2), money(rng, 0.01, float(close) * 0.08 + 0.02, 6),
                        random_levels(rng, close)))
    adopted_targets = [
        case(name, {"cost": cost, "close": close, "stop": stop, "atr": atr, "levels": levels, "level_text": LEVEL_TEXT},
             lambda cost=cost, close=close, stop=stop, atr=atr, levels=levels: targets.adopted_targets(
                 cost=cost, close=close, stop=stop, atr=atr, levels=levels, level_text=LEVEL_TEXT))
        for name, cost, close, stop, atr, levels in adopted
    ]
    return {"tranche_shares": tranche, "signal_levels": signal_levels, "adopted_targets": adopted_targets}


SOURCES = {
    "tranche_shares": "investment_assistant.execution.targets.tranche_shares",
    "signal_levels": "investment_assistant.execution.targets.signal_levels",
    "adopted_targets": "investment_assistant.execution.targets.adopted_targets",
}


def cases() -> list[dict]:
    return one_file_each(SOURCES, targets_cases())
