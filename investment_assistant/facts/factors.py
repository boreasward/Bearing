"""v3 market factors: industry strength and the regime tier.

Pure functions over daily-bar dicts (`id, price_date, open, high, low, close, adj_close,
volume`). Tiers are fixed a priori (v3 spec §5.4): 有利 / 中性 / 不利 / 样本不足 — they label,
never filter, and are unvalidated defaults from the config.
"""
from __future__ import annotations

import math
import statistics
from datetime import date

from investment_assistant.config import V3Config

_ABOVE_MA_SAMPLES = 50
_RS_SAMPLES = 21


def industry_strength(bars_by_ticker: dict[str, list[dict]], spy_bars: list[dict],
                      groups: dict[str, str | None], *, session: date,
                      cfg: V3Config) -> dict[str, dict]:
    """Per industry group: share of members above their 50-day mean and the median 20-day
    relative strength against SPY, ranked across groups with enough eligible members."""
    spy_closes = [b['adj_close'] for b in sorted((b for b in spy_bars if b['price_date'] <= session),
                                                 key=lambda b: b['price_date'])]
    spy_ret20 = (spy_closes[-1] / spy_closes[-_RS_SAMPLES] - 1) if len(spy_closes) >= _RS_SAMPLES else None
    members: dict[str, int] = {}
    eligible: dict[str, int] = {}
    above: dict[str, int] = {}
    rs20s: dict[str, list[float]] = {}
    for ticker, group in groups.items():
        if group is None:
            continue
        members[group] = members.get(group, 0) + 1
        history = sorted((b for b in bars_by_ticker.get(ticker, []) if b['price_date'] <= session),
                         key=lambda b: b['price_date'])
        if not history or history[-1]['price_date'] != session:
            continue
        closes = [b['adj_close'] for b in history]
        if len(closes) >= _ABOVE_MA_SAMPLES:
            eligible[group] = eligible.get(group, 0) + 1
            if closes[-1] > sum(closes[-_ABOVE_MA_SAMPLES:]) / _ABOVE_MA_SAMPLES:
                above[group] = above.get(group, 0) + 1
        if spy_ret20 is not None and len(closes) >= _RS_SAMPLES:
            rs20s.setdefault(group, []).append(closes[-1] / closes[-_RS_SAMPLES] - 1 - spy_ret20)
    out = {group: {'members': count, 'eligible': eligible.get(group, 0),
                   'pct_above_50': above.get(group, 0) / eligible[group] if eligible.get(group) else None,
                   'median_rs20': statistics.median(rs20s[group]) if rs20s.get(group) else None,
                   'rank': None, 'tier': 'insufficient'}
           for group, count in members.items()}
    ranked = sorted((group for group in out if out[group]['eligible'] >= cfg.min_group),
                    key=lambda g: (-(above.get(g, 0) / eligible[g]),
                                   math.inf if (median := out[g]['median_rs20']) is None else -median, g))
    k = len(ranked)
    cut = math.ceil(k / 3)
    for rank, group in enumerate(ranked, start=1):
        out[group]['rank'] = rank
        out[group]['tier'] = ('neutral' if k < 3 else
                              'favorable' if rank <= cut else
                              'unfavorable' if rank > k - cut else 'neutral')
    return out


def regime_tier(label: str) -> str:
    """The regime label as one of the four factor tiers (regime-2's own sample rule stands)."""
    return {'risk_on': 'favorable', 'neutral': 'neutral', 'risk_off': 'unfavorable'}.get(label, 'insufficient')
