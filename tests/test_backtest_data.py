"""v3.6 backtest data over the disposable DB: the pool, the bars into their own table, the sector classification of
the new stocks. Every fetcher and SEC source is a fake."""

import json
from datetime import UTC, datetime
from decimal import Decimal

import pytest
from backtest_support import NOW, Fetcher, bars_of, put_bars, put_sector, sec_deps
from checkup_support import watch

from investment_assistant.config import AssistantConfig
from investment_assistant.data import repo as data_repo
from investment_assistant.facts import backtest_data, backtest_repo
from investment_assistant.facts import repo as facts_repo

CFG = AssistantConfig()


@pytest.fixture
def pool_file(tmp_path, monkeypatch):
    """The pool file the test writes: tickers, share classes and the sector ETFs and benchmark that must go."""

    def write(tickers, share_classes=()):
        path = tmp_path / "backtest.json"
        path.write_text(
            json.dumps({"as_of": "2026-11-20", "tickers": tickers, "share_classes": [list(g) for g in share_classes]}),
            encoding="utf-8")
        monkeypatch.setattr(backtest_data, "POOL_FILE", path)

    return write


def test_pool_is_the_file_plus_watchlist_and_holdings(v3_tx, pool_file):
    pool_file(["BBBB", "AAAA", "SPY", "QQQ", "XLK"])
    watch(v3_tx, "CCCC")
    facts_repo.insert_trade(v3_tx, {
        "request_id": "held-buy", "ticker": "DDDD", "side": "buy", "quantity": 10, "price": Decimal(120),
        "executed_at": datetime(2026, 11, 2, 15, tzinfo=UTC),
    })  # fmt: skip

    info = backtest_data.pool(v3_tx, CFG)

    assert info == {"as_of": "2026-11-20", "tickers": ["AAAA", "BBBB", "CCCC", "DDDD"]}  # no benchmark, no ETF


def test_pool_keeps_one_share_class_and_prefers_the_watched_one(v3_tx, pool_file):
    pool_file(["GOOGL", "AAAA", "FOXA"], share_classes=[("GOOGL", "GOOG"), ("FOXA", "FOX")])
    assert backtest_data.pool(v3_tx, CFG)["tickers"] == ["AAAA", "FOXA", "GOOGL"]  # nobody watches either: the file's

    watch(v3_tx, "GOOG")
    assert backtest_data.pool(v3_tx, CFG)["tickers"] == ["AAAA", "FOXA", "GOOG"]  # the watched one replaces it


def test_fetch_bars_replaces_whole_history(v3_tx):
    stale = bars_of(3, 5)
    put_bars(v3_tx, "AAAA", stale)
    fresh = bars_of(6)

    out = backtest_data.fetch_bars(["AAAA"], cfg=CFG, now=NOW, fetcher=Fetcher({"AAAA": fresh}), progress=lambda _: None)

    assert out == {"fetched": ["AAAA"], "failed": {}}
    stored = backtest_repo.read_bars(v3_tx, "AAAA")
    assert [bar["price_date"] for bar in stored] == [bar["price_date"] for bar in fresh]  # the five old rows are gone
    assert stored[10]["adj_close"] == Decimal(str(fresh[10]["close"]))
    assert set(stored[0]) == {"price_date", "open", "high", "low", "close", "adj_close", "volume"}


def test_empty_fetch_keeps_existing_bars(v3_tx):
    old = bars_of(3, 40)
    put_bars(v3_tx, "AAAA", old)
    lines = []

    out = backtest_data.fetch_bars(
        ["AAAA", "BBBB"], cfg=CFG, now=NOW, fetcher=Fetcher({"BBBB": bars_of(6, 50)}), progress=lines.append)

    assert out["fetched"] == ["BBBB"] and list(out["failed"]) == ["AAAA"] and out["failed"]["AAAA"]
    assert len(backtest_repo.read_bars(v3_tx, "AAAA")) == 40  # not one row less
    assert len(backtest_repo.read_bars(v3_tx, "BBBB")) == 50
    assert len(lines) == 2 and "AAAA" in lines[0]  # a line of progress per ticker


def test_only_missing_skips_tickers_that_have_bars(v3_tx):
    put_bars(v3_tx, "AAAA", bars_of(3, 30))
    fetcher = Fetcher({"AAAA": bars_of(6, 50), "BBBB": bars_of(14, 50)})

    out = backtest_data.fetch_bars(
        ["AAAA", "BBBB"], cfg=CFG, now=NOW, fetcher=fetcher, only_missing=True, progress=lambda _: None)

    assert fetcher.calls == ["BBBB"] and out["fetched"] == ["BBBB"]
    assert len(backtest_repo.read_bars(v3_tx, "AAAA")) == 30  # untouched


def test_fetch_never_writes_price_bars(v3_tx):
    for i in range(3):
        v3_tx.execute(
            "INSERT INTO price_bars (ticker, price_date, open, high, low, close, adj_close, volume, source, revision, "
            "fetched_at) VALUES ('AAAA', %s, 1, 1, 1, 1, 1, 10, 'yfinance', 1, %s)",
            (f"2026-11-0{i + 2}", NOW))
    v3_tx.commit()
    before = v3_tx.execute("SELECT count(*), max(id) FROM price_bars").fetchone()

    backtest_data.fetch_bars(
        ["AAAA", "BBBB"], cfg=CFG, now=NOW, fetcher=Fetcher({"AAAA": bars_of(6, 50), "BBBB": bars_of(14, 50)}),
        progress=lambda _: None)
    backtest_data.fill_sectors(["AAAA"], cfg=CFG, now=NOW, deps=sec_deps({"AAAA": "3674"}), progress=lambda _: None)

    assert v3_tx.execute("SELECT count(*), max(id) FROM price_bars").fetchone() == before
    assert before[0] == 3


def test_fill_sectors_only_asks_for_the_unclassified(v3_tx):
    put_sector(v3_tx, "AAAA", "电子")
    put_sector(v3_tx, "BBBB", None)  # asked before and unclassified: not asked again
    deps = sec_deps({"AAAA": "3674", "BBBB": "3674", "CCCC": "2834"})  # DDDD is not in the SEC table
    source, attributes = deps.filing_source, dict(vars(deps))

    guarded = []

    class Locked(type(deps)):  # any assignment onto the caller's object fails the call (a copy of it is free)
        def __setattr__(self, name, value):
            if guarded and self is guarded[0]:
                raise AssertionError(f"fill_sectors assigned {name} onto the caller's deps")
            super().__setattr__(name, value)

    deps = Locked(**attributes)
    guarded.append(deps)
    lines = []

    out = backtest_data.fill_sectors(["AAAA", "BBBB", "CCCC", "DDDD"], cfg=CFG, now=NOW, deps=deps, progress=lines.append)

    assert deps.filing_source is source and vars(deps) == attributes  # and nothing changed on it
    assert deps.filing_source.asked == ["CCCC"]
    assert out["added"] == ["CCCC"] and list(out["failed"]) == ["DDDD"]
    sectors = data_repo.latest_sectors(v3_tx, ["AAAA", "BBBB", "CCCC", "DDDD"], cutoff_at=NOW)
    assert sectors["CCCC"]["group"] == "医药化工" and sectors["CCCC"]["sic"] == "2834"
    assert sectors["AAAA"]["group"] == "电子" and sectors["BBBB"]["group"] is None  # existing rows are not touched
    assert "DDDD" not in sectors  # an unreachable one stays unclassified
    assert v3_tx.execute("SELECT count(*) FROM sector_classifications").fetchone()[0] == 3
    assert len(lines) == 2
