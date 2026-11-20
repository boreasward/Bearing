"""v3.6 backtest data: the stock pool, the bars into their own table, the sector classification of the new stocks
(design §5.1).

Everything here is a manual command's work, not the daily job's: it takes no run lock and calls no daily collection.
It writes only ``v3_backtest_bars`` (a ticker at a time, one transaction each; ``price_bars`` is never touched) and
appends ``sector_classifications`` rows for stocks that have none."""

from __future__ import annotations

import copy
import json
from datetime import date, datetime
from pathlib import Path

import investment_assistant.core.tx as core_tx
from investment_assistant.config import AssistantConfig
from investment_assistant.core.constants import BENCHMARK
from investment_assistant.core.redact import sanitize_reason
from investment_assistant.data import collect as data_collect
from investment_assistant.data import fetch_policy
from investment_assistant.data import repo as data_repo
from investment_assistant.data.adapter_support import adapter_deps_from_service, sec_source
from investment_assistant.data.adapters.bars import fetch_history, latest_closed_session, normalize_history
from investment_assistant.data.adapters.sector import CONFIG_DIR, classify
from investment_assistant.data.adapters.universe import UniverseError
from investment_assistant.data.adapters.universe import load as load_universe
from investment_assistant.data.sources.edgar import fetch_sic
from investment_assistant.facts import backtest_repo
from investment_assistant.facts import collect as facts_collect

POOL_FILE = Path(__file__).resolve().parents[2] / "config" / "universes" / "backtest.json"
_BAR_KEYS = ("price_date", "open", "high", "low", "close", "adj_close", "volume")


def _read_pool_file() -> dict:
    try:
        raw = json.loads(POOL_FILE.read_text(encoding="utf-8"))
        tickers = [str(item).strip().upper() for item in raw["tickers"]]
        groups = [[str(item).strip().upper() for item in group] for group in raw.get("share_classes", [])]
        return {"as_of": str(raw["as_of"]), "tickers": tickers, "share_classes": groups}
    except (OSError, ValueError, KeyError, TypeError) as exc:
        raise ValueError(f"cannot read the backtest pool file {POOL_FILE}: {exc}") from exc


def pool(conn, cfg: AssistantConfig) -> dict:
    """``{"as_of", "tickers"}``: the file's tickers plus the current watchlist and holdings, without the benchmark and
    the sector ETFs, ascending. ``as_of`` is the pool file's date. Of every ``share_classes`` group only one ticker
    stays: the one on the watchlist or held, otherwise the one the file lists."""
    listed = _read_pool_file()
    facts = facts_collect.target_facts(conn, cfg)  # the daily job's own reading of watchlist, positions and plans
    wanted = set(facts.pool) | set(facts.holdings)
    chosen = set(listed["tickers"]) | wanted
    for group in listed["share_classes"]:
        present = [ticker for ticker in group if ticker in chosen]
        if len(present) < 2:
            continue
        preferred = [ticker for ticker in present if ticker in wanted]
        in_file = [ticker for ticker in present if ticker in listed["tickers"]]
        keep = (sorted(preferred) or in_file or present)[0]
        chosen -= set(present) - {keep}
    chosen -= {BENCHMARK, *cfg.v3.sector_etfs}
    return {"as_of": listed["as_of"], "tickers": sorted(chosen)}


def market_tickers() -> list[str]:
    """The stocks the historical market temperature and industry strength are read from (the Nasdaq 100 file)."""
    try:
        return list(load_universe().tickers)
    except UniverseError as exc:
        raise ValueError(f"cannot read the Nasdaq 100 file: {exc}") from exc


def fetch_targets(info: dict) -> list[str]:
    """What ``fetch_bars`` should fetch for a pool: the benchmark first (industry strength reads it), then the pool and
    the market stocks, which may be missing from a pool that kept another share class."""
    rest = sorted({*info["tickers"], *market_tickers()} - {BENCHMARK})
    return [BENCHMARK, *rest]


def sector_targets(info: dict) -> list[str]:
    """The stocks that need a sector classification: the pool and the market stocks (the benchmark has none)."""
    return sorted({*info["tickers"], *market_tickers()} - {BENCHMARK})


def fetch_bars(tickers: list[str], *, cfg: AssistantConfig, now: datetime, fetcher=None,
               only_missing: bool = False, progress=print) -> dict:
    """Fetch each ticker's whole history (``cfg.backtest.fetch_start`` to the latest closed session) and replace its
    stored backtest bars, one transaction per ticker. An empty or failed fetch is recorded in ``failed`` and stores
    nothing, so the bars already stored stay. ``only_missing`` skips the tickers that have bars (to continue after an
    interruption). Returns ``{"fetched": [...], "failed": {ticker: reason}}``."""
    start = date.fromisoformat(cfg.backtest.fetch_start)
    end = latest_closed_session(now)
    todo = list(dict.fromkeys(ticker.upper() for ticker in tickers))
    if only_missing:
        with core_tx.read_only_tx() as conn:
            have = backtest_repo.bar_tickers(conn)
        todo = [ticker for ticker in todo if ticker not in have]
    fetched: list[str] = []
    failed: dict[str, str] = {}
    for position, ticker in enumerate(todo, start=1):
        try:
            rows = _history(ticker, start, end, fetcher)
            with core_tx._tx() as conn:
                backtest_repo.replace_bars(conn, ticker, rows, fetched_at=now)
        except core_tx.Unavailable:
            raise
        except Exception as exc:  # noqa: BLE001 - one stock's failure is its own line, never the run's
            failed[ticker] = sanitize_reason(exc)
            progress(f"[{position}/{len(todo)}] {ticker} 失败：{failed[ticker]}")
            continue
        fetched.append(ticker)
        progress(f"[{position}/{len(todo)}] {ticker} {len(rows)} 根日线")
    return {"fetched": fetched, "failed": failed}


def _history(ticker: str, start: date, end: date, fetcher) -> list[dict]:
    """The ticker's bars in the stored shape, fetched under the shared fetch policy (retries, deadlines)."""

    def call() -> list[dict]:
        rows, _ = normalize_history(fetch_history(ticker, start, end, fetcher=fetcher))
        return rows

    rows = fetch_policy.fetch(ticker, call, sleep=data_collect.FETCH_SLEEP).value
    if not rows:
        raise ValueError(f"no usable bars for {ticker}")
    return [{key: row[key] for key in _BAR_KEYS} for row in rows]


def fill_sectors(tickers: list[str], *, cfg: AssistantConfig, now: datetime, deps=None, progress=print) -> dict:
    """Ask SEC for the sector of the tickers that have no classification row yet and append one row each; a stock
    that already has a row is left alone. A failure goes to ``failed`` (the stock stays unclassified), never raises.
    Returns ``{"added": [...], "failed": {ticker: reason}}``."""
    wanted = list(dict.fromkeys(ticker.upper() for ticker in tickers))
    with core_tx.read_only_tx() as conn:
        known = data_repo.latest_sectors(conn, wanted, cutoff_at=now)
    todo = [ticker for ticker in wanted if ticker not in known]
    if deps is None:
        deps = adapter_deps_from_service(core_tx.Deps(), transaction=core_tx._tx, config=cfg,
                                         sleep=data_collect.FETCH_SLEEP)
    deps = copy.copy(deps)  # the caller's object stays as it is
    deps.filing_source = sec_source(deps)  # one source for the run: the SEC ticker table is read once
    groups = json.loads((CONFIG_DIR / "sic_groups.json").read_text())
    overrides = json.loads((CONFIG_DIR / "sector_overrides.json").read_text())
    added: list[str] = []
    failed: dict[str, str] = {}
    for position, ticker in enumerate(todo, start=1):
        try:
            answer = fetch_sic(ticker, deps=deps)
            group = classify(answer["sic"], groups=groups, overrides=overrides, ticker=ticker)
            with core_tx._tx() as conn:
                data_repo.insert_sector_classification(
                    conn, {**answer, "group": group, "ticker": ticker, "source": "sec", "fetched_at": now})
        except core_tx.Unavailable:
            raise
        except Exception as exc:  # noqa: BLE001 - an unreachable SIC leaves the stock unclassified
            failed[ticker] = sanitize_reason(exc)
            progress(f"[{position}/{len(todo)}] {ticker} 行业分类失败：{failed[ticker]}")
            continue
        added.append(ticker)
        progress(f"[{position}/{len(todo)}] {ticker} 行业分类 {group or '未分类'}")
    return {"added": added, "failed": failed}
