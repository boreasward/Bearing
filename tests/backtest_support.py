"""Shared helpers of the v3.6 backtest data and run tests: fake history fetchers and SEC sources, stored bars."""

from __future__ import annotations

from datetime import UTC, datetime
from types import SimpleNamespace

import pandas as pd
from bars_support import walk_bars

from investment_assistant.data import repo as data_repo
from investment_assistant.facts import backtest_repo

NOW = datetime(2026, 11, 20, 22, 30, tzinfo=UTC)  # 17:30 in New York, after the close of Friday 2026-11-20
LONG = 700  # sessions of a ticker with a full history (320 are needed before the first signal)


def bars_of(seed: int, n: int = LONG) -> list[dict]:
    """Seeded walk bars with the ``adj_close`` the backtest bars carry."""
    return [{**bar, "adj_close": bar["close"], "volume": int(bar["volume"])} for bar in walk_bars(seed, n)]


def frame(bars: list[dict]) -> pd.DataFrame:
    """The bars as the history fetcher's answer (``Open`` … ``Stock Splits``, one tz-aware row per session)."""
    index = pd.DatetimeIndex([pd.Timestamp(bar["price_date"], tz="America/New_York") for bar in bars])
    return pd.DataFrame(
        {
            "Open": [float(bar["open"]) for bar in bars], "High": [float(bar["high"]) for bar in bars],
            "Low": [float(bar["low"]) for bar in bars], "Close": [float(bar["close"]) for bar in bars],
            "Adj Close": [float(bar["adj_close"]) for bar in bars], "Volume": [bar["volume"] for bar in bars],
            "Stock Splits": [0.0] * len(bars),
        },
        index=index,
    )  # fmt: skip


class Fetcher:
    """A history fetcher over ``{ticker: bars}``; a ticker without bars answers an empty frame. Records the calls."""

    def __init__(self, by_ticker: dict[str, list[dict]]):
        self.by_ticker, self.calls = by_ticker, []

    def __call__(self, ticker, start, end_exclusive):
        self.calls.append(ticker)
        bars = self.by_ticker.get(ticker)
        return frame(bars) if bars else pd.DataFrame()


class SecSource:
    """The SEC side ``fetch_sic`` reads: the ticker table and one submissions document per company."""

    def __init__(self, sics: dict[str, str]):
        self.sics, self.asked = sics, []

    def _company_tickers(self):
        return {ticker: index for index, ticker in enumerate(self.sics, start=1000)}

    def json(self, url):
        cik = int(url.rsplit("CIK", 1)[1].split(".")[0])
        ticker = next(t for t, c in self._company_tickers().items() if c == cik)
        self.asked.append(ticker)
        return {"sic": self.sics[ticker], "sicDescription": "Test"}


def sec_deps(sics: dict[str, str]):
    """Deps whose SEC source has an answer for each of ``sics``; any other ticker is not in the SEC table."""
    return SimpleNamespace(filing_source=SecSource(sics))


def put_bars(conn, ticker: str, bars: list[dict]) -> None:
    backtest_repo.replace_bars(conn, ticker, bars, fetched_at=NOW)


def put_sector(conn, ticker: str, group: str | None, *, at: datetime = NOW) -> None:
    data_repo.insert_sector_classification(
        conn, {"ticker": ticker, "sic": None, "sic_description": None, "group": group, "source": "test", "fetched_at": at})
