"""Run one v3.6 backtest over the stored backtest bars (design §5.7): replay the buy signals of every stock of the
pool into hypothetical trades, draw the control group, label each trade with the market temperature and the industry
strength of its day, and summarize.

A run writes only its own run row and trade rows; it takes no run lock and calls nothing of the daily collection.
Only a run that ends ``done`` is visible to readers, so one that fails, is interrupted or is still going leaves the
previous result in place."""

from __future__ import annotations

import dataclasses
from collections import Counter
from datetime import date, datetime

import investment_assistant.core.tx as core_tx
from investment_assistant.analysis.backtest import (
    BacktestParams, control_trades, industry_tiers_by_day, regime_by_day, ticker_trades,
)
from investment_assistant.analysis.backtest_stats import summarize
from investment_assistant.config import AssistantConfig
from investment_assistant.core.constants import BENCHMARK
from investment_assistant.core.redact import sanitize_reason
from investment_assistant.data import repo as data_repo
from investment_assistant.facts import backtest_data, backtest_repo
from investment_assistant.facts.backtest_view import first_session
from investment_assistant.facts.checkups import CHECKUP_BARS, signal_params


class BacktestFailed(RuntimeError):
    """The run could not produce a result; the message says why (the run row, if there is one, is marked failed)."""


def _backtest_params(cfg: AssistantConfig) -> BacktestParams:
    bt = cfg.backtest
    return BacktestParams(
        slippage=bt.slippage, hold_cap=bt.hold_cap, control_per_year=bt.control_per_year,
        control_stop_atr=bt.control_stop_atr, control_seed=bt.control_seed,
        valid_sessions=cfg.v3.valid_sessions, window=CHECKUP_BARS,
    )  # fmt: skip


def _record(cfg: AssistantConfig, params: BacktestParams, info: dict, start: date) -> dict:
    """What the run row remembers of its inputs. Ratios are strings, counts and days integers (the plan's contract);
    ``signals`` is ``asdict(signal_params(cfg))`` with every value as text, what a later reader compares."""
    record = {
        "start": start.isoformat(),
        "fetch_start": cfg.backtest.fetch_start,
        "pool_as_of": info["as_of"],
        "pool_size": len(info["tickers"]),
        "min_sample": cfg.backtest.min_sample,
        "signals": {key: str(value) for key, value in dataclasses.asdict(signal_params(cfg)).items()},
        "zone_fill": True,  # the fill rule: only inside the entry zone; a run without it used the old rule
    }
    for field in dataclasses.fields(params):
        value = getattr(params, field.name)
        record[field.name] = format(value, "f") if not isinstance(value, int) else value
    return record


def _slim(bars: list[dict]) -> list[dict]:
    """Just what the market temperature and the industry strength read; keeps ~100 stocks of history small."""
    return [{"price_date": bar["price_date"], "adj_close": bar["adj_close"]} for bar in bars]


def _through(last_days: list[date]) -> date:
    """The last bar date most stocks share (the latest of the tied ones)."""
    counts = Counter(last_days)
    return max(counts, key=lambda day: (counts[day], day))


def _fail(run_id: int, report: dict, progress) -> None:
    """Mark the run failed; never raises, so its own trouble cannot hide the error that got us here (it is said
    through ``progress`` instead, and the run row stays ``running``, invisible like any unfinished run)."""
    try:
        with core_tx._tx() as conn:
            backtest_repo.finish_run(conn, run_id, status="failed", through=None, summary=None, report=report)
    except Exception as exc:  # noqa: BLE001 - the original failure is what the caller must see
        progress(f"回测运行 {run_id} 无法标记为失败：{type(exc).__name__}: {sanitize_reason(exc)}")


def run(*, cfg: AssistantConfig, now: datetime, progress=print) -> dict:
    """One backtest. Returns ``{"run_id", "status", "through", "counts", "failed"}``; ``failed`` lists the stocks of
    the pool that have no bars. Raises ``BacktestFailed`` (the run row marked failed) when too many stocks have no
    bars or fail to replay, or when the benchmark has none."""
    bt = cfg.backtest
    params, sp = _backtest_params(cfg), signal_params(cfg)
    start = first_session(date.fromisoformat(bt.start))
    with core_tx._tx() as conn:
        if not backtest_repo.tables_ready(conn):
            raise BacktestFailed("数据库还没有执行迁移 041")
        try:
            info = backtest_data.pool(conn, cfg)
            market = backtest_data.market_tickers()
        except ValueError as exc:
            raise BacktestFailed(str(exc)) from exc
        have = backtest_repo.bar_tickers(conn)
        sectors = data_repo.latest_sectors(conn, sorted({*info["tickers"], *market}), cutoff_at=now)
        run_id = backtest_repo.start_run(conn, params=_record(cfg, params, info, start))
    tickers = info["tickers"]
    report: dict = {
        "failed": [], "market_missing": [], "tickers": [], "errors": {}, "behind": [],
        "counts": {"signals": 0, "controls": 0, "unfinished": 0},
    }  # fmt: skip
    try:
        return _run(run_id, cfg=cfg, params=params, sp=sp, start=start, tickers=tickers, market=market, have=have,
                    sectors=sectors, report=report, progress=progress)
    except BacktestFailed as exc:
        _fail(run_id, {**report, "reason": str(exc)}, progress)
        raise
    except BaseException as exc:  # an interrupt or a crash: the run must not stay "running"
        _fail(run_id, {**report, "reason": f"{type(exc).__name__}: {sanitize_reason(exc)}"}, progress)
        raise


def _run(run_id: int, *, cfg, params, sp, start, tickers, market, have, sectors, report, progress) -> dict:
    bt = cfg.backtest
    if not tickers:
        raise BacktestFailed("股票池是空的")
    report["failed"] = [ticker for ticker in tickers if ticker not in have]
    report["market_missing"] = sorted(ticker for ticker in market if ticker not in have)  # left out of the market inputs
    if len(report["failed"]) / len(tickers) > bt.max_fetch_failure:
        raise BacktestFailed(
            f"{len(tickers)} 只股票里有 {len(report['failed'])} 只没有回测日线，超过 {bt.max_fetch_failure:.0%}；"
            "先重新补数据（多半是代理的问题）")
    if BENCHMARK not in have:
        raise BacktestFailed(f"没有 {BENCHMARK} 的回测日线，行业强弱算不了；先补数据")
    present = [ticker for ticker in tickers if ticker in have]

    progress(f"读取历史市场环境与行业强弱所需的日线（{len(market)} 只纳指 100 成分股）")
    with core_tx.read_only_tx() as conn:
        market_bars = {t: _slim(backtest_repo.read_bars(conn, t)) for t in market if t in have}
        spy_bars = _slim(backtest_repo.read_bars(conn, BENCHMARK))
    days = sorted({bar["price_date"] for bars in (*market_bars.values(), spy_bars) for bar in bars})
    days = [day for day in days if day >= start]
    market_groups = {ticker: (sectors.get(ticker) or {}).get("group") for ticker in market}
    regimes = regime_by_day(market_bars, days)
    tiers = industry_tiers_by_day(market_bars, spy_bars, market_groups, days, min_group=cfg.v3.min_group)
    del market_bars

    signals: list[dict] = []
    controls: list[dict] = []
    last_days: list[date] = []
    replayed: list[str] = []
    last_of: dict[str, date] = {}
    for position, ticker in enumerate(present, start=1):
        try:
            with core_tx.read_only_tx() as conn:
                bars = backtest_repo.read_bars(conn, ticker)
            last_days.append(bars[-1]["price_date"])
            found = ticker_trades(bars, ticker=ticker, signal_params=sp, params=params, start=start)
            drawn = control_trades(bars, ticker=ticker, signal_days={row["session"] for row in found},
                                   signal_params=sp, params=params, start=start)
            industry = (sectors.get(ticker) or {}).get("group")
            for row in (*found, *drawn):
                row["regime"] = regimes.get(row["session"])
                row["industry"] = industry
                row["industry_tier"] = None if industry is None else tiers.get(row["session"], {}).get(industry)
            with core_tx._tx() as conn:
                backtest_repo.add_trades(conn, run_id, [*found, *drawn])
        except core_tx.Unavailable:
            raise
        except Exception as exc:  # noqa: BLE001 - one stock's trouble is reported, not fatal (until too many)
            report["errors"][ticker] = sanitize_reason(exc)
            progress(f"[{position}/{len(present)}] {ticker} 出错：{report['errors'][ticker]}")
            continue
        signals.extend(found)
        controls.extend(drawn)
        replayed.append(ticker)
        last_of[ticker] = last_days[-1]
        progress(f"[{position}/{len(present)}] {ticker} 信号 {len(found)} 对照 {len(drawn)}")
    if len(report["errors"]) / len(tickers) > bt.max_fetch_failure:
        raise BacktestFailed(
            f"{len(tickers)} 只股票里有 {len(report['errors'])} 只重放出错，超过 {bt.max_fetch_failure:.0%}："
            + "、".join(sorted(report["errors"])[:10]))
    if not last_days:
        raise BacktestFailed("没有一只股票重放成功")
    report["tickers"] = sorted(replayed)  # the stocks that were in the run: bars present, replayed without error

    through = _through(last_days)
    report["behind"] = sorted(ticker for ticker, day in last_of.items() if day < through)  # replayed on what they have
    report["counts"] = {
        "signals": len(signals),
        "controls": len(controls),
        "unfinished": sum(row["status"] == "unfinished" for row in signals),
    }
    summary = summarize(signals, controls, min_sample=bt.min_sample)
    with core_tx._tx() as conn:
        backtest_repo.finish_run(conn, run_id, status="done", through=through, summary=summary, report=report)
    return {
        "run_id": run_id, "status": "done", "through": through.isoformat(),
        "counts": report["counts"], "failed": report["failed"],
    }  # fmt: skip
