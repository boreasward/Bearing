"""Synthetic daily bars for the pure check-up functions (swings, trend, key levels, signals)."""

from __future__ import annotations

import random
from datetime import date, timedelta
from decimal import Decimal


def _dec(x) -> Decimal:
    return Decimal(str(x))


def _next_session(day: date) -> date:
    day += timedelta(days=1)
    while day.weekday() >= 5:
        day += timedelta(days=1)
    return day


def make_bars(closes=None, *, highs=None, lows=None, opens=None, volumes=None, start=date(2026, 1, 5)) -> list[dict]:
    """Daily bars oldest first, dated from ``start`` (a Monday) skipping weekends, values as Decimal.

    Whatever is not given is derived: close = given closes, else high - 0.5, else low + 0.5;
    high = given highs, else close + 0.5; low = given lows, else close - 0.5; open = given opens, else close;
    volume = given volumes, else 1000.
    """
    series = next(s for s in (closes, highs, lows) if s is not None)
    n = len(series)
    bars, day = [], start
    for i in range(n):
        if closes is not None:
            close = _dec(closes[i])
        elif highs is not None:
            close = _dec(highs[i]) - Decimal("0.5")
        else:
            close = _dec(lows[i]) + Decimal("0.5")
        high = _dec(highs[i]) if highs is not None else close + Decimal("0.5")
        low = _dec(lows[i]) if lows is not None else close - Decimal("0.5")
        open_ = _dec(opens[i]) if opens is not None else close
        volume = _dec(volumes[i]) if volumes is not None else Decimal(1000)
        bars.append({"price_date": day, "open": open_, "high": high, "low": low, "close": close, "volume": volume})
        day = _next_session(day)
    return bars


def ramp(*points: tuple[int, float]) -> list[Decimal]:
    """Values for sessions 0..last, straight lines between the ``(index, value)`` waypoints (4 decimals)."""
    out: list[Decimal] = []
    for (i0, v0), (i1, v1) in zip(points, points[1:]):
        for i in range(i0, i1):
            out.append((_dec(v0) + (_dec(v1) - _dec(v0)) * (i - i0) / (i1 - i0)).quantize(Decimal("0.0001")))
    out.append(_dec(points[-1][1]))
    return out


# ---------------------------------------------------------------- shapes shared by the signal and check-up tests

# Closes of a steady zigzag uptrend: pivots every 6 to 10 sessions, each high and each low above the one before.
# Swing highs at 10, 26, 42, 58 and swing lows at 16, 32, 48, 64 (the close at the last pivot is 139, low 138.5).
UPTREND_HEAD = ((0, 100), (10, 115), (16, 109), (26, 125), (32, 119), (42, 135), (48, 129), (58, 145), (64, 139))


def uptrend_closes(*tail: tuple[int, float]) -> list[Decimal]:
    return ramp(*UPTREND_HEAD, *tail)


def pullback_bars(*, wait: int = 0) -> list[dict]:
    """80 + ``wait`` sessions. Uptrend whose last swing high is session 74 (155.5), then four lower closes to 147 at
    session 78 (low 146.5, right at the 20-day average 146.35) on dry volume, then ``wait`` quiet sessions creeping up
    0.75 a day on normal volume, then today (the last session, 79 + ``wait``) an up bar closing 3.5 above the
    previous close (above yesterday's high) on 3000 shares. The pullback low P is ``wait + 1`` sessions before today."""
    closes = uptrend_closes((74, 155), (78, 147))
    closes += [closes[-1] + Decimal("0.75") * k for k in range(1, wait + 1)]
    closes.append(closes[-1] + Decimal("3.5"))
    volumes = [1000] * len(closes)
    volumes[65:75] = [1500] * 10       # the run-up from the swing low at 64 to the high at 74
    volumes[75:79] = [600] * 4         # the pullback
    volumes[-1] = 3000
    opens = list(closes)
    opens[-1] = closes[-1] - 1         # an up bar
    return make_bars(closes, opens=opens, volumes=volumes)


def breakout_bars(*, drift: float = 2.5, volume: int = 2000, close: float = 106) -> list[dict]:
    """21 sessions with a constant true range of 1 (ATR 1). Sessions 5 to 19 drift from 100 up by ``drift`` (the
    15-session range is drift + 1 ATR wide); today (session 20) closes at ``close`` on ``volume`` shares."""
    closes = [*ramp((0, 100), (5, 100), (19, 100 + drift)), close]
    return make_bars(closes, volumes=[1000] * 20 + [volume])


def oversold_bars(*, low_close: float = 70, higher_close: float = 73, today: float = 79) -> list[dict]:
    """72 sessions. Flat at 100 (high 100.5), slides to ``low_close`` at session 45 (the 60-day low, a confirmed swing
    low), bounces 8 points, falls back to ``higher_close`` at session 62 (a second swing low), creeps up two points
    to session 70 (still under the 20-day average), and today (session 71) closes at ``today`` above it."""
    pts = [(0, 100), (15, 100), (45, low_close), (55, low_close + 8), (62, higher_close), (70, higher_close + 2)]
    return make_bars([*ramp(*pts), today])


def lower_high_bars(*, run_up_volume: int = 800) -> list[dict]:
    """31 sessions. Swing highs at 10 (120.5) and 26 (116.5, lower; confirmed at session 29). The run-up to the first
    (sessions 5 to 10) trades 1500 a day, the run-up to the second (17 to 26) ``run_up_volume``."""
    closes = ramp((0, 106), (4, 100), (10, 120), (16, 110), (26, 116), (31, 108))
    volumes = [1000] * len(closes)
    volumes[5:11] = [1500] * 6
    volumes[17:27] = [run_up_volume] * 10
    return make_bars(closes, volumes=volumes)


def walk_bars(seed: int, n: int = 720, *, start: date = date(2019, 1, 7)) -> list[dict]:
    """``n`` sessions of a seeded random walk with drifting regimes (up, flat, down runs of 15 to 60 sessions) and
    now and then a heavy-volume day, prices to the cent. Same seed, same bars. Seeds 6, 14 and 20 (720 sessions) give each
    of the three buy signals at least once after the first 320 sessions."""
    rng = random.Random(seed)
    price, day, drift, left = 100.0, start, 0.0, 0
    bars = []
    for _ in range(n):
        if left == 0:
            drift, left = rng.choice([0.004, 0.003, 0.0, -0.003, -0.006, 0.005]), rng.randint(15, 60)
        left -= 1
        open_ = price * (1 + rng.gauss(0, 0.004))
        close = price * (1 + drift + rng.gauss(0, 0.012))
        high = max(open_, close) * (1 + abs(rng.gauss(0, 0.005)))
        low = min(open_, close) * (1 - abs(rng.gauss(0, 0.005)))
        volume = 1_000_000 * (1 + rng.random()) * (rng.choice([1, 1, 1, 2.5]) if rng.random() < 0.15 else 1)
        volume *= 0.5 if rng.random() < 0.2 else 1
        bars.append({"price_date": day, "open": _dec(f"{open_:.2f}"), "high": _dec(f"{high:.2f}"),
                     "low": _dec(f"{low:.2f}"), "close": _dec(f"{close:.2f}"), "volume": Decimal(int(volume))})
        price, day = close, _next_session(day)
    return bars
