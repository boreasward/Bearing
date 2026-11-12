"""Security identity shared by the mainline, the watchlist and the research flow (US and A-share)."""
from __future__ import annotations

import re

import investment_assistant.core.market as market


def stock_id(ticker: str) -> str:
    if market.current().code == 'cn':
        return f'CN:stock:{market.normalize_ticker(ticker)}'
    ticker = ticker.strip().upper() if isinstance(ticker, str) else ''
    if not re.fullmatch(r'[A-Z][A-Z0-9]{0,9}(?:[.-][A-Z])?', ticker):
        raise ValueError('Invalid US stock ticker')
    if ticker.endswith(('.SH', '.SZ', '.BJ', '.HK')):
        raise ValueError('Non-US stock identity')
    return f'US:stock:{ticker}'
