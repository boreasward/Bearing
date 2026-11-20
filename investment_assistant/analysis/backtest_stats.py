"""Group statistics of the backtest trades with level-by-level fallback (v3.6 spec §5.6). Pure functions.

Trade rows are what ``analysis.backtest.trade_row`` gives plus the ``regime`` / ``industry`` the caller adds, or what
the repository reads back for them: dates are ``date`` (an ISO string is accepted too) and numbers ``Decimal`` (a
string or a number is accepted too). The numbers the statistics produce are strings, so a summary survives
``json.dumps`` / ``json.loads`` unchanged.

A group's numbers use only the trades that have an outcome: ``exited`` and ``not_filled`` rows are its signals,
``exited`` rows its fills; ``unfinished`` and ``skipped`` rows are in no number. The threshold is held against the
fills that have a net R (the trades the rates are computed from): a group with fewer than ``min_sample`` of them has
no numbers at all (``group_stats`` is None).
"""
from __future__ import annotations

import statistics
from datetime import date
from decimal import ROUND_HALF_UP, Decimal

LEVELS = ("kind_regime_industry", "kind_industry", "kind")
REGIMES = ("risk_on", "neutral", "risk_off")  # the labels a cell can be keyed by; "insufficient" is not one
EXIT_REASONS = ("initial_stop", "trailing_stop", "trend_broken", "cap")
HORIZONS = ("5", "10", "20")
_ZERO = Decimal(0)


def _text(value: Decimal | None, places: str) -> str | None:
    if value is None:
        return None
    quantized = value.quantize(Decimal(places), ROUND_HALF_UP)
    return f"{(quantized if quantized else abs(quantized)):f}"  # no "-0.00"


def _number(value) -> Decimal:
    return Decimal(str(value))


def _date(value) -> date:
    return value if isinstance(value, date) else date.fromisoformat(value)


def _whole(value: Decimal) -> int:
    return int(value.quantize(Decimal(1), ROUND_HALF_UP))


def _share(count: int, total: int) -> str:
    return _text(Decimal(count) / total, "0.01")


def _quartiles(values: list[Decimal]) -> tuple[Decimal, Decimal, Decimal]:
    """Lower quartile, median and upper quartile (inclusive method); one value is its own three."""
    if len(values) < 2:
        return values[0], values[0], values[0]
    q1, median, q3 = statistics.quantiles(values, n=4, method="inclusive")
    return q1, median, q3


def _signals(trades: list[dict]) -> list[dict]:
    return [trade for trade in trades if trade["status"] in ("exited", "not_filled")]


def group_stats(trades: list[dict], *, min_sample: int) -> dict | None:
    """The numbers of one group (shape of the interface contract's ``stats``), None below ``min_sample`` fills that have
    a net R.

    ``signals``: trades with an outcome (fills and unfilled plans), ``fill_rate``: fills over those, ``filled``: the
    fills (exited trades). ``tickers`` and
    ``months`` (distinct fill months) are over the fills. Win rate, R quartiles, payoff, exits, targets and holding
    days are over the fills; a win is a net R above zero, a loss one at or below zero, and the payoff (average win
    over the absolute average loss) is None without a win, without a loss or with a zero average loss. The longest
    losing streak counts consecutive losses in fill order. ``ret`` is the mean return 5, 10 and 20 sessions after the
    signal over the signals that have one (None when none do)."""
    signals = _signals(trades)
    fills = [trade for trade in signals if trade["status"] == "exited"]
    graded = sorted(
        (trade for trade in fills if trade["r_net"] is not None),
        key=lambda trade: (_date(trade["fill_session"]), trade["ticker"], _date(trade["session"])),
    )
    if len(graded) < min_sample or not graded:
        return None
    rs = [_number(trade["r_net"]) for trade in graded]
    wins, losses = [r for r in rs if r > 0], [r for r in rs if r <= 0]
    streak = longest = 0
    for r in rs:
        streak = streak + 1 if r <= 0 else 0
        longest = max(longest, streak)
    q1, median, q3 = _quartiles(rs) if rs else (None, None, None)
    average_loss = abs(sum(losses, _ZERO) / len(losses)) if losses else None
    holds = [_number(trade["sessions_held"]) for trade in fills if trade["sessions_held"] is not None]
    h1, hm, h3 = _quartiles(holds) if holds else (None, None, None)
    returns = {}
    for horizon in HORIZONS:
        found = [_number(trade[f"ret{horizon}"]) for trade in signals if trade.get(f"ret{horizon}") is not None]
        returns[horizon] = _text(sum(found, _ZERO) / len(found), "0.001") if found else None
    return {
        "signals": len(signals),
        "filled": len(fills),
        "fill_rate": _text(Decimal(len(fills)) / len(signals), "0.001"),
        "tickers": len({trade["ticker"] for trade in fills}),
        "months": len({(day.year, day.month) for day in (_date(trade["fill_session"]) for trade in fills)}),
        "win_rate": _text(Decimal(len(wins)) / len(rs), "0.001") if rs else None,
        "avg_r": _text(sum(rs, _ZERO) / len(rs), "0.01") if rs else None,
        "median_r": _text(median, "0.01"),
        "q1_r": _text(q1, "0.01"),
        "q3_r": _text(q3, "0.01"),
        "payoff": (
            _text((sum(wins, _ZERO) / len(wins)) / average_loss, "0.01") if wins and average_loss else None
        ),
        "max_losing_streak": longest,
        "hold_median": _whole(hm) if hm is not None else None,
        "hold_q1": _whole(h1) if h1 is not None else None,
        "hold_q3": _whole(h3) if h3 is not None else None,
        "exits": {reason: _share(sum(trade["exit_reason"] == reason for trade in fills), len(fills))
                  for reason in EXIT_REASONS},
        "targets": {f"t{n}": _share(sum(trade["stage"] >= n for trade in fills), len(fills)) for n in (1, 2, 3)},
        "ret": returns,
    }


# ---------------------------------------------------------------- the summary of a run

def _cell(kind: str, regime: str | None, industry: str | None) -> str:
    return f"{kind}|{regime or ''}|{industry or ''}"


def _control_key(regime: str | None, industry: str | None) -> str:
    return f"{regime or ''}|{industry or ''}"


def _usable(regime: str | None) -> bool:
    return regime in REGIMES


def _memberships(kind: str, row: dict) -> list[str]:
    """The cells a trade of ``kind`` counts under: all three levels, minus the ones its regime (unusable: None or
    "insufficient") or industry (None: unclassified) cannot key."""
    regime, industry = row.get("regime"), row.get("industry")
    keys = [_cell(kind, None, None)]
    if industry is not None:
        keys.append(_cell(kind, None, industry))
        if _usable(regime):
            keys.append(_cell(kind, regime, industry))
    return keys


def _stats_by(groups: dict[str, list[dict]], min_sample: int) -> dict[str, dict]:
    out = {}
    for key, rows in groups.items():
        stats = group_stats(rows, min_sample=min_sample)
        if stats is not None:
            out[key] = stats
    return out


def _control_stats(controls: list[dict], min_sample: int) -> dict[str, dict]:
    groups: dict[str, list[dict]] = {}
    for row in controls:
        regime, industry = row.get("regime"), row.get("industry")
        groups.setdefault("|", []).append(row)
        if industry is not None:
            groups.setdefault(_control_key(None, industry), []).append(row)
            if _usable(regime):
                groups.setdefault(_control_key(regime, industry), []).append(row)
    return _stats_by(groups, min_sample)


def _control(controls: dict, stats: dict, regime: str | None, industry: str | None) -> dict | None:
    """The control group of the same level, falling back on its own: (regime, industry), then (industry), then all.
    ``regime`` / ``industry`` are the ones the signal's level uses (None where the level has none); the answer says
    which the control actually used and how far the signal's numbers stand above it."""
    chain = [(regime, industry)] if regime is not None and industry is not None else []
    if industry is not None:
        chain.append((None, industry))
    chain.append((None, None))
    for used_regime, used_industry in chain:
        found = controls.get(_control_key(used_regime, used_industry))
        if found is None:
            continue
        ret20 = found["ret"]["20"]
        return {
            "regime": used_regime,
            "industry": used_industry,
            "filled": found["filled"],
            "avg_r": found["avg_r"],
            "ret20": ret20,
            "edge_r": _text(Decimal(stats["avg_r"]) - Decimal(found["avg_r"]), "0.01")
            if stats["avg_r"] is not None and found["avg_r"] is not None else None,
            "edge_ret20": _text(Decimal(stats["ret"]["20"]) - Decimal(ret20), "0.001")
            if stats["ret"]["20"] is not None and ret20 is not None else None,
        }
    return None


def summarize(trades: list[dict], controls: list[dict], *, min_sample: int) -> dict:
    """``{"cells", "controls", "tables"}`` of a run. ``cells``: the stats of every cell with enough fills, keyed
    ``"<kind>|<regime>|<industry>"`` with the later parts left empty one level back (``"pullback_end||电子"``,
    ``"pullback_end||"``). A trade with several signals counts under each. ``controls``: the same for the control
    group without a kind (``"<regime>|<industry>"``, ``"|<industry>"``, ``"|"``). ``tables`` are the backtest
    page's four: ``by_kind`` (every kind that has trades, with ``signals`` even when the stats are None and the
    control of its own level), ``by_kind_regime``, ``by_kind_industry`` (``stats`` None below the threshold) and
    ``by_year`` (signals and fills per signal year and kind, ``avg_r`` None below the threshold)."""
    groups: dict[str, list[dict]] = {}
    years: dict[tuple[int, str], list[dict]] = {}
    kinds: list[str] = []
    for row in trades:
        for kind in row["kinds"]:
            if kind not in kinds:
                kinds.append(kind)
            for key in _memberships(kind, row):
                groups.setdefault(key, []).append(row)
            years.setdefault((_date(row["session"]).year, kind), []).append(row)
    cells = _stats_by(groups, min_sample)
    control_cells = _control_stats(controls, min_sample)

    def signals_of(key: str) -> int:
        return len(_signals(groups.get(key, [])))

    industries = sorted({row["industry"] for row in trades if row.get("industry") is not None})
    by_kind = []
    for kind in kinds:
        stats = cells.get(_cell(kind, None, None))
        by_kind.append({
            "kind": kind,
            "signals": signals_of(_cell(kind, None, None)),
            "stats": stats,
            "control": _control(control_cells, stats, None, None) if stats else None,
        })
    by_kind_regime = [
        {"kind": kind, "regime": regime, "stats": group_stats(
            [row for row in groups.get(_cell(kind, None, None), []) if row.get("regime") == regime],
            min_sample=min_sample)}
        for kind in kinds for regime in REGIMES
    ]
    by_kind_industry = [
        {"kind": kind, "industry": industry, "stats": cells.get(_cell(kind, None, industry))}
        for kind in kinds for industry in industries if _cell(kind, None, industry) in groups
    ]
    by_year = []
    for (year, kind), rows in sorted(years.items()):
        signals = _signals(rows)
        if not signals:
            continue
        fills = [row for row in signals if row["status"] == "exited"]
        graded = [_number(row["r_net"]) for row in fills if row["r_net"] is not None]
        by_year.append({
            "year": year, "kind": kind, "signals": len(signals), "filled": len(fills),
            "avg_r": _text(sum(graded, _ZERO) / len(graded), "0.01") if len(graded) >= min_sample and graded else None,
        })
    return {
        "cells": cells,
        "controls": control_cells,
        "tables": {
            "by_kind": by_kind,
            "by_kind_regime": by_kind_regime,
            "by_kind_industry": by_kind_industry,
            "by_year": by_year,
        },
    }


def pick(summary: dict, *, kind: str, regime: str | None, industry: str | None) -> dict | None:
    """The reference for a plan today: the finest level that has numbers, from ``kind × regime × industry`` through
    ``kind × industry`` to ``kind``. A regime that is None or ``insufficient`` skips the first level, an industry that
    is None skips the first two. Returns ``{"level", "regime", "industry", "stats", "control"}`` where ``regime`` and
    ``industry`` are the ones the level uses (None where it has none) and ``control`` is the same level's control
    group (see ``_control``; None when no control level has numbers); None when no level has numbers."""
    cells, controls = summary["cells"], summary["controls"]
    candidates = []
    if industry is not None and _usable(regime):
        candidates.append(("kind_regime_industry", regime, industry))
    if industry is not None:
        candidates.append(("kind_industry", None, industry))
    candidates.append(("kind", None, None))
    for level, used_regime, used_industry in candidates:
        stats = cells.get(_cell(kind, used_regime, used_industry))
        if stats is not None:
            return {
                "level": level,
                "regime": used_regime,
                "industry": used_industry,
                "stats": stats,
                "control": _control(controls, stats, used_regime, used_industry),
            }
    return None
