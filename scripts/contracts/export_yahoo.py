"""Export what the production fetch path gets from Yahoo today, as the reference the Go client is compared with.

Run from the repository root; it reads from the network (set HTTPS_PROXY if Yahoo needs a proxy):

    HTTPS_PROXY=http://127.0.0.1:1082 python -m scripts.contracts.export_yahoo

Bars go through ``bars.fetch_history`` + ``normalize_history``, earnings dates through ``earnings.fetch_next`` and
headlines through ``news.fetch_yfinance`` + ``normalize_yfinance``: the functions the daily collection calls. No
database is involved. Nothing is written unless every ticker succeeded.
"""

from __future__ import annotations

import argparse
import json
import os
from collections.abc import Callable
from datetime import UTC, date, datetime
from decimal import Decimal
from pathlib import Path
from typing import Any

from investment_assistant.data.adapters import bars, earnings, news
from scripts.contracts import common

BAR_TICKERS = ("NVDA", "AAPL", "KO", "ARM")
TICKERS = ("AAPL", "MSFT", "NVDA", "AMZN", "GOOGL", "META", "TSLA", "AVGO", "KO", "ARM")
BARS_FROM = date(2016, 1, 1)  # ARM simply starts at its listing
PRICES = ("open", "high", "low", "close", "adj_close")


def _number(value: Decimal) -> str:
    return format(value, "f")


def bars_reference(ticker: str, *, end: date, exported_at: str, fetcher: Callable | None) -> dict[str, Any]:
    rows, skipped = bars.normalize_history(bars.fetch_history(ticker, BARS_FROM, end, fetcher=fetcher))
    return {
        "ticker": ticker,
        "start": BARS_FROM.isoformat(),
        "end": end.isoformat(),
        "last_session": end.isoformat(),
        "exported_at": exported_at,
        "skipped": [day.isoformat() for day in skipped],
        "bars": [
            {
                "date": row["price_date"].isoformat(),
                **{key: _number(row[key]) for key in PRICES},
                "volume": row["volume"],
                "split_factor": _number(row["split_factor"]),
            }
            for row in rows
        ],
    }


def earnings_reference(*, today: date, exported_at: str, fetcher: Callable | None) -> dict[str, Any]:
    items = {}
    for ticker in TICKERS:
        found = earnings.fetch_next(ticker, fetcher=fetcher, today=today)["earnings_date"]
        items[ticker] = found.isoformat() if found else None
    return {"today": today.isoformat(), "exported_at": exported_at, "items": items}


def news_reference(*, exported_at: str, fetcher: Callable | None) -> dict[str, Any]:
    items = {}
    for ticker in TICKERS:
        rows, _skipped = news.normalize_yfinance(news.fetch_yfinance(ticker, fetcher=fetcher), ticker=ticker)
        items[ticker] = [
            {
                "title": row["title"],
                "url": row["url"],
                "publisher": row["publisher"],
                "published_at": row["published_at"].isoformat() if row["published_at"] else None,
            }
            for row in rows
        ]
    return {"exported_at": exported_at, "news_count": news.NEWS_COUNT, "items": items}


def _keep_yfinance_cache_in_the_repository() -> None:
    """yfinance writes time zone and cookie caches; keep them under the ignored .local/ instead of the user's home."""
    import yfinance

    directory = common.ROOT / ".local" / "yfinance-cache"
    directory.mkdir(parents=True, exist_ok=True)
    yfinance.set_tz_cache_location(str(directory))


def main(
    argv: list[str] | None = None,
    *,
    now: datetime | None = None,
    bar_fetcher: Callable | None = None,
    calendar_fetcher: Callable | None = None,
    news_fetcher: Callable | None = None,
) -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=common.CONTRACTS / "yahoo")
    args = parser.parse_args(argv)
    os.environ.pop(common.REAL_URL_ENV, None)  # no database is read; make sure none can be
    if bar_fetcher is None or calendar_fetcher is None or news_fetcher is None:
        _keep_yfinance_cache_in_the_repository()
    now = now or datetime.now(UTC)
    exported_at = now.isoformat(timespec="seconds")
    last_session = bars.latest_closed_session(now)
    today = now.astimezone().date()  # Python reads earnings timestamps in the machine's zone, so "today" is too

    files: dict[str, dict] = {}
    for ticker in BAR_TICKERS:
        files[f"bars_{ticker}.json"] = bars_reference(
            ticker, end=last_session, exported_at=exported_at, fetcher=bar_fetcher
        )
        print(f"{ticker}: {len(files[f'bars_{ticker}.json']['bars'])} bars to {last_session}", flush=True)
    files["earnings.json"] = earnings_reference(today=today, exported_at=exported_at, fetcher=calendar_fetcher)
    files["news.json"] = news_reference(exported_at=exported_at, fetcher=news_fetcher)

    args.output.mkdir(parents=True, exist_ok=True)
    for name, content in files.items():
        (args.output / name).write_text(json.dumps(content, ensure_ascii=False, indent=1) + "\n", encoding="utf-8")
    print(f"exported {len(files)} files to {args.output}")


if __name__ == "__main__":
    main()
