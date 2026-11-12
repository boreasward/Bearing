"""The screening universe of the current market: the US range file or the latest A-share snapshot."""
from __future__ import annotations

from datetime import date
from types import SimpleNamespace

import investment_assistant.core.market as market
from investment_assistant.data.adapters import universe as us_universe
from investment_assistant.data.cn import universe_snapshots


def load_members() -> SimpleNamespace:
    """``SimpleNamespace(name, as_of, source, tickers)`` of the current market's universe."""
    loaded = us_universe.load() if market.current().code == 'us' else universe_snapshots.load_latest()
    return SimpleNamespace(name=loaded.name, as_of=loaded.as_of, source=loaded.source, tickers=loaded.tickers)


def cn_is_stale(as_of: date, session: date) -> bool:
    """A-share snapshot older than ``v3.universe_stale_days`` calendar days (the setting of the A-share market)."""
    from investment_assistant.config import load_config      # lazy: the data layer's usual way to read settings

    with market.use('cn'):
        return (session - as_of).days > load_config().v3.universe_stale_days


def is_stale(universe, session: date) -> bool:
    if market.current().code == 'us':
        return us_universe.is_stale(universe, session)
    return cn_is_stale(universe.as_of, session)
