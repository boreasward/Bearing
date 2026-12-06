"""The Yahoo reference export, with made-up fetchers (the real run needs the network). Not part of the default test
paths (see test_common.py)."""

from __future__ import annotations

import json
from datetime import UTC, date, datetime

import pandas as pd
import pytest

from scripts.contracts import export_yahoo

NOW = datetime(2026, 11, 21, 12, 0, tzinfo=UTC)  # a Saturday: the last closed session is Friday the 20th


def bar_fetcher(calls):
    def fetch(ticker, start, end_exclusive):
        calls.append((ticker, start, end_exclusive))
        index = pd.DatetimeIndex(["2024-06-07", "2024-06-10", "2024-06-11"]).tz_localize("America/New_York")
        return pd.DataFrame(
            {
                "Open": [123.4567894, 12.0, 11.0],
                "High": [123.4567895, 12.0, 11.0],
                "Low": [123.4567885, 12.0, 11.0],
                "Close": [123.5, 12.0, float("nan")],
                "Adj Close": [123.25, 12.0, 11.0],
                "Volume": [1000, 0, 5],
                "Stock Splits": [0.0, 10.0, 0.0],
            },
            index=index,
        )

    return fetch


def calendar_fetcher(ticker):
    if ticker == "KO":
        return {}
    return {"Earnings Date": [date(2026, 11, 1), date(2027, 1, 28)]}


def news_fetcher(ticker):
    return [
        {"title": " Kept ", "link": "https://example.invalid/a", "publisher": "Wire", "providerPublishTime": 1733400000,
         "relatedTickers": [ticker]},
        {"title": "Other", "link": "https://example.invalid/b", "relatedTickers": ["ZZZ"]},
    ]  # fmt: skip


def run(output, calls=None, **over):
    export_yahoo.main(
        ["--output", str(output)],
        **{"now": NOW, "bar_fetcher": bar_fetcher(calls if calls is not None else []),
           "calendar_fetcher": calendar_fetcher, "news_fetcher": news_fetcher, **over},
    )  # fmt: skip


def read(output, name):
    return json.loads((output / name).read_text(encoding="utf-8"))


def test_writes_the_six_reference_files(tmp_path):
    calls: list = []
    run(tmp_path, calls)

    assert sorted(path.name for path in tmp_path.iterdir()) == [
        "bars_AAPL.json", "bars_ARM.json", "bars_KO.json", "bars_NVDA.json", "earnings.json", "news.json",
    ]  # fmt: skip
    assert calls == [(t, date(2016, 1, 1), date(2026, 11, 21)) for t in ("NVDA", "AAPL", "KO", "ARM")]
    bars = read(tmp_path, "bars_NVDA.json")
    assert {k: bars[k] for k in ("ticker", "start", "end", "last_session", "exported_at", "skipped")} == {
        "ticker": "NVDA", "start": "2016-01-01", "end": "2026-11-20", "last_session": "2026-11-20",
        "exported_at": "2026-11-21T12:00:00+00:00", "skipped": ["2024-06-11"],
    }  # fmt: skip
    assert bars["bars"] == [
        {"date": "2024-06-07", "open": "123.456789", "high": "123.456790", "low": "123.456788", "close": "123.500000",
         "adj_close": "123.250000", "volume": 1000, "split_factor": "1.000000"},
        {"date": "2024-06-10", "open": "12.000000", "high": "12.000000", "low": "12.000000", "close": "12.000000",
         "adj_close": "12.000000", "volume": 0, "split_factor": "10.000000"},
    ]  # fmt: skip
    earnings = read(tmp_path, "earnings.json")
    assert earnings["today"] == NOW.astimezone().date().isoformat()
    assert list(earnings["items"]) == "AAPL MSFT NVDA AMZN GOOGL META TSLA AVGO KO ARM".split()
    assert earnings["items"]["AAPL"] == "2027-01-28" and earnings["items"]["KO"] is None
    news = read(tmp_path, "news.json")
    assert news["news_count"] == 20 and list(news["items"]) == list(earnings["items"])
    assert news["items"]["AAPL"] == [
        {"title": "Kept", "url": "https://example.invalid/a", "publisher": "Wire",
         "published_at": "2024-12-05T12:00:00+00:00"}
    ]  # fmt: skip


def test_a_failing_ticker_leaves_the_previous_files(tmp_path):
    (tmp_path / "news.json").write_text("old", encoding="utf-8")

    def broken(ticker):
        if ticker == "ARM":
            raise OSError("proxy down")
        return news_fetcher(ticker)

    with pytest.raises(OSError):
        run(tmp_path, news_fetcher=broken)
    assert [path.name for path in tmp_path.iterdir()] == ["news.json"]
    assert (tmp_path / "news.json").read_text(encoding="utf-8") == "old"
