"""Data-family lock keys (the session advisory locks of ``data/collect``)."""
from __future__ import annotations

import investment_assistant.core.market as market


def family_lock_key(family_id: str) -> str:
    """The session-lock key of a data family: unchanged for the US, prefixed with the market code otherwise, so
    a collection in one market never waits for the same family in another (advisory locks are database-wide)."""
    current = market.current()
    if current.code == 'us':
        return f'data_family:{family_id}'
    return f'{current.code}:data_family:{family_id}'
