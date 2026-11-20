"""One v3.6 backtest run over the disposable DB: trades and summary written, reruns identical, an interrupted or failed
run invisible, a bad stock reported, and the daily flow untouched. Bars are synthetic; nothing leaves the process."""

import json
from datetime import UTC, date, datetime, timedelta
from types import SimpleNamespace

import pytest
from backtest_support import NOW, Fetcher, bars_of, put_bars, put_sector, sec_deps
from test_v3_job import NOW as JOB_NOW
from test_v3_job import STOCKS, cfg_with_briefs, draft_of, seed_world

from investment_assistant.analysis.backtest import BacktestParams, control_trades, ticker_trades
from investment_assistant.analysis.backtest_stats import pick
from investment_assistant.config import AssistantConfig, BacktestConfig
from investment_assistant.facts import backtest as backtest_module
from investment_assistant.facts import backtest_data, backtest_repo
from investment_assistant.facts.backtest import BacktestFailed, run
from investment_assistant.facts.backtest_view import visible_run
from investment_assistant.facts.checkups import CHECKUP_BARS, signal_params
from investment_assistant.facts.job import run_facts

CFG = AssistantConfig(backtest=BacktestConfig(min_sample=3))
SEEDS = (6, 14, 20, 1, 2, 3, 4, 5, 7, 8, 9, 10, 11, 12, 13, 15, 16, 17, 18, 19)
START = date(2016, 1, 4)  # the first session on or after the configured start, 2016-01-01
TRADE_COLUMNS = (
    "ticker, session, control, kinds, close, atr, levels, status, reason, fill_session, fill_price, sells, "
    "exit_session, exit_reason, sessions_held, stage, r_gross, r_net, ret5, ret10, ret20, regime, industry, "
    "industry_tier, atr_pct, off_high, trend"
)


def names(n):
    return [f"T{chr(65 + i)}{chr(65 + i)}" for i in range(n)]


@pytest.fixture
def seeded(v3_tx, tmp_path, monkeypatch):
    """``seed(n, missing=())``: a pool of ``n`` stocks with bars and a sector each, SPY, and the pool file."""

    def seed(n, *, missing=()):
        tickers = names(n)
        path = tmp_path / "backtest.json"
        path.write_text(json.dumps({"as_of": "2026-11-20", "tickers": tickers, "share_classes": []}), encoding="utf-8")
        monkeypatch.setattr(backtest_data, "POOL_FILE", path)
        monkeypatch.setattr(backtest_data, "load_universe", lambda: SimpleNamespace(tickers=tuple(tickers)))
        for ticker, seed_value in zip(tickers, SEEDS):
            if ticker not in missing:
                put_bars(v3_tx, ticker, bars_of(seed_value))
            put_sector(v3_tx, ticker, ("电子", "软件")[tickers.index(ticker) % 2])
        put_bars(v3_tx, "SPY", bars_of(99))
        v3_tx.commit()
        return tickers

    return seed


def stored_trades(conn, run_id):
    return conn.execute(
        f"SELECT {TRADE_COLUMNS} FROM v3_backtest_trades WHERE run_id = %s ORDER BY ticker, session, control, id",
        (run_id,)).fetchall()


def test_run_writes_trades_and_a_summary(v3_tx, seeded):
    tickers = seeded(6)
    lines = []

    result = run(cfg=CFG, now=NOW, progress=lines.append)

    assert result["status"] == "done" and result["failed"] == []
    done = backtest_repo.latest_done_run(v3_tx)
    assert done["id"] == result["run_id"] and done["through"] == bars_of(6)[-1]["price_date"]
    params, sp = BacktestParams(valid_sessions=5, window=CHECKUP_BARS), signal_params(CFG)
    expected_signals = expected_controls = 0
    for ticker, seed_value in zip(tickers, SEEDS):
        bars = backtest_repo.read_bars(v3_tx, ticker)
        found = ticker_trades(bars, ticker=ticker, signal_params=sp, params=params, start=START)
        drawn = control_trades(bars, ticker=ticker, signal_days={row["session"] for row in found},
                               signal_params=sp, params=params, start=START)
        expected_signals, expected_controls = expected_signals + len(found), expected_controls + len(drawn)
        assert len(backtest_repo.ticker_trades(v3_tx, done["id"], ticker, limit=1000)[0]) == len(found)
    assert expected_signals > 10 and expected_controls > 10
    assert v3_tx.execute("SELECT count(*) FROM v3_backtest_trades WHERE run_id = %s", (done["id"],)).fetchone()[0] == (
        expected_signals + expected_controls)
    assert done["report"]["counts"]["signals"] == expected_signals
    assert done["report"]["counts"]["controls"] == expected_controls
    labels = v3_tx.execute(
        "SELECT count(*) FILTER (WHERE regime IS NULL), count(*) FILTER (WHERE industry IS NULL), "
        "count(*) FILTER (WHERE industry_tier IS NULL) FROM v3_backtest_trades WHERE run_id = %s", (done["id"],)
    ).fetchone()
    assert labels == (0, 0, 0)  # every row has its day's market temperature, industry and industry tier
    assert done["report"]["market_missing"] == [] and done["report"]["tickers"] == sorted(tickers)
    assert done["params"]["start"] == START.isoformat() and done["params"]["pool_size"] == 6
    assert done["params"]["signals"]["swing_k"] == str(sp.swing_k) and done["params"]["hold_cap"] == 252
    assert done["params"]["slippage"] == "0.0005" and done["params"]["valid_sessions"] == 5
    assert done["params"]["zone_fill"] is True
    assert (done["params"]["min_sample"], done["params"]["control_per_year"], done["params"]["control_seed"]) == (
        3, 4, 20261120)  # fmt: skip
    assert visible_run(v3_tx, CFG, today=date.today())[1] == "ok"  # what a run records is what the reader compares
    kinds = {key.split("|")[0] for key in done["summary"]["cells"] if key.endswith("||")}
    assert kinds and all(pick(done["summary"], kind=kind, regime=None, industry=None) for kind in kinds)
    assert len(lines) > 6  # a line of progress per stock


def test_rerun_gives_identical_trades_and_summary(v3_tx, seeded):
    seeded(6)

    first, second = run(cfg=CFG, now=NOW, progress=lambda _: None), run(cfg=CFG, now=NOW, progress=lambda _: None)

    assert first["run_id"] != second["run_id"]
    assert stored_trades(v3_tx, first["run_id"]) == stored_trades(v3_tx, second["run_id"])
    done = {
        run_id: v3_tx.execute("SELECT summary FROM v3_backtest_runs WHERE id = %s", (run_id,)).fetchone()[0]
        for run_id in (first["run_id"], second["run_id"])
    }
    assert done[first["run_id"]] == done[second["run_id"]] and done[first["run_id"]]["cells"]


def test_unfinished_run_is_invisible(v3_tx, seeded, monkeypatch):
    seeded(6)
    earlier = run(cfg=CFG, now=NOW, progress=lambda _: None)["run_id"]
    calls = []
    real = backtest_module.ticker_trades

    def interrupted(*args, **kwargs):
        calls.append(kwargs["ticker"])
        if len(calls) == 3:
            raise KeyboardInterrupt
        return real(*args, **kwargs)

    monkeypatch.setattr(backtest_module, "ticker_trades", interrupted)

    with pytest.raises(KeyboardInterrupt):
        run(cfg=CFG, now=NOW, progress=lambda _: None)

    assert backtest_repo.latest_done_run(v3_tx)["id"] == earlier  # the interrupted run's rows are not visible
    stopped = v3_tx.execute("SELECT id, status FROM v3_backtest_runs ORDER BY id DESC LIMIT 1").fetchone()
    assert stopped[0] != earlier and stopped[1] == "failed"  # and it does not stay "running"
    assert v3_tx.execute("SELECT count(DISTINCT ticker) FROM v3_backtest_trades WHERE run_id = %s", (stopped[0],)
                         ).fetchone()[0] == 2  # the rows of the two finished stocks are there, hidden by the status


def test_too_many_fetch_failures_fail_the_run(v3_tx, seeded):
    seeded(10, missing=names(10)[:2])

    with pytest.raises(BacktestFailed, match="2 只没有回测日线"):
        run(cfg=CFG, now=NOW, progress=lambda _: None)

    row = v3_tx.execute("SELECT status, summary, through, report FROM v3_backtest_runs").fetchone()
    assert row[0] == "failed" and row[1] is None and row[2] is None
    assert row[3]["failed"] == names(10)[:2] and "reason" in row[3]
    assert v3_tx.execute("SELECT count(*) FROM v3_backtest_trades").fetchone()[0] == 0
    assert backtest_repo.latest_done_run(v3_tx) is None


def test_one_bad_ticker_is_reported_not_fatal(v3_tx, seeded, monkeypatch):
    tickers = seeded(20)
    real = backtest_module.ticker_trades

    def flaky(*args, **kwargs):
        if kwargs["ticker"] == tickers[7]:
            raise ValueError("bars do not line up")
        return real(*args, **kwargs)

    monkeypatch.setattr(backtest_module, "ticker_trades", flaky)

    result = run(cfg=CFG, now=NOW, progress=lambda _: None)

    done = backtest_repo.latest_done_run(v3_tx)
    assert result["status"] == "done" and done["id"] == result["run_id"]
    assert done["report"]["tickers"] == sorted(set(tickers) - {tickers[7]})  # the bad one was not replayed
    assert list(done["report"]["errors"]) == [tickers[7]] and "bars do not line up" in done["report"]["errors"][tickers[7]]
    assert v3_tx.execute("SELECT count(*) FROM v3_backtest_trades WHERE ticker = %s", (tickers[7],)).fetchone()[0] == 0
    assert v3_tx.execute("SELECT count(DISTINCT ticker) FROM v3_backtest_trades").fetchone()[0] == 19
    regimes = {row[0] for row in v3_tx.execute("SELECT DISTINCT regime FROM v3_backtest_trades")}
    assert regimes & {"risk_on", "neutral", "risk_off"}  # 20 stocks with 200 bars are enough for a temperature


def test_too_many_bad_tickers_fail_the_run(v3_tx, seeded, monkeypatch):
    tickers = seeded(10)
    monkeypatch.setattr(
        backtest_module, "ticker_trades", lambda *a, **k: (_ for _ in ()).throw(ValueError("broken"))
        if k["ticker"] in tickers[:2] else [])

    with pytest.raises(BacktestFailed, match="2 只重放出错"):
        run(cfg=CFG, now=NOW, progress=lambda _: None)

    assert v3_tx.execute("SELECT status FROM v3_backtest_runs").fetchone()[0] == "failed"
    assert backtest_repo.latest_done_run(v3_tx) is None


def test_market_members_without_bars_are_listed_in_the_report(v3_tx, seeded, monkeypatch):
    tickers = seeded(6)
    monkeypatch.setattr(
        backtest_data, "load_universe", lambda: SimpleNamespace(tickers=(*tickers, "ZZMK", "AAMK")))  # no bars for these

    result = run(cfg=CFG, now=NOW, progress=lambda _: None)

    assert result["status"] == "done"
    assert backtest_repo.latest_done_run(v3_tx)["report"]["market_missing"] == ["AAMK", "ZZMK"]


def test_stocks_replayed_on_stale_bars_are_listed_as_behind(v3_tx, seeded):
    tickers = seeded(6)
    put_bars(v3_tx, tickers[4], bars_of(SEEDS[4])[:-3])  # its last bar is three sessions before the others'
    put_bars(v3_tx, tickers[1], bars_of(SEEDS[1])[:-1])
    v3_tx.commit()

    result = run(cfg=CFG, now=NOW, progress=lambda _: None)

    done = backtest_repo.latest_done_run(v3_tx)
    assert result["status"] == "done" and done["through"] == bars_of(6)[-1]["price_date"]
    assert done["report"]["behind"] == sorted([tickers[1], tickers[4]])
    assert done["report"]["tickers"] == sorted(tickers)  # they were replayed, on what they have


def test_no_stock_behind_gives_an_empty_list(v3_tx, seeded):
    seeded(6)

    run(cfg=CFG, now=NOW, progress=lambda _: None)

    assert backtest_repo.latest_done_run(v3_tx)["report"]["behind"] == []


def test_a_failure_that_cannot_be_recorded_is_said_not_swallowed(v3_tx, seeded, monkeypatch):
    seeded(10, missing=names(10)[:2])
    real = backtest_repo.finish_run

    def broken(conn, run_id, *, status, **kwargs):
        if status == "failed":
            raise RuntimeError("connection lost")
        return real(conn, run_id, status=status, **kwargs)

    monkeypatch.setattr(backtest_repo, "finish_run", broken)
    lines = []

    with pytest.raises(BacktestFailed, match="2 只没有回测日线"):  # the original failure still reaches the caller
        run(cfg=CFG, now=NOW, progress=lines.append)

    run_id = v3_tx.execute("SELECT id FROM v3_backtest_runs").fetchone()[0]
    assert any(f"运行 {run_id} " in line and "connection lost" in line for line in lines)
    assert backtest_repo.latest_done_run(v3_tx) is None


def test_run_without_the_benchmark_bars_fails(v3_tx, seeded):
    seeded(6)
    v3_tx.execute("DELETE FROM v3_backtest_bars WHERE ticker = 'SPY'")
    v3_tx.commit()

    with pytest.raises(BacktestFailed, match="SPY"):
        run(cfg=CFG, now=NOW, progress=lambda _: None)

    assert v3_tx.execute("SELECT status FROM v3_backtest_runs").fetchone()[0] == "failed"


def test_run_before_041_fails_without_a_run_row(v3_tx_before_041):
    with pytest.raises(BacktestFailed, match="041"):
        run(cfg=CFG, now=NOW, progress=lambda _: None)

    assert not backtest_repo.tables_ready(v3_tx_before_041)  # nothing was created, so there is no run row either


def test_daily_draft_is_identical_before_and_after(v3_tx, tmp_path, monkeypatch):
    """Fetching the backtest bars and running a backtest between two runs of the facts job on the same session
    changes neither the draft nor ``price_bars``."""
    cfg = cfg_with_briefs(tmp_path)
    seed_world(v3_tx, cfg)
    for ticker in (*STOCKS, "WATC"):
        put_sector(v3_tx, ticker, "半导体", at=JOB_NOW - timedelta(days=30))  # the daily job already classified them
    v3_tx.commit()
    path = tmp_path / "backtest.json"
    path.write_text(json.dumps({"as_of": "2026-11-20", "tickers": [*STOCKS, "EXTR"], "share_classes": []}))
    monkeypatch.setattr(backtest_data, "POOL_FILE", path)
    monkeypatch.setattr(backtest_data, "load_universe", lambda: SimpleNamespace(tickers=STOCKS))
    snapshot = "SELECT count(*), max(id), sum(extract(epoch FROM fetched_at)), sum(close), sum(volume) FROM price_bars"

    before = draft_of(run_facts(now=JOB_NOW, collect=False, cfg=cfg))
    prices = v3_tx.execute(snapshot).fetchone()

    info = backtest_data.pool(v3_tx, cfg)
    assert {*STOCKS, "EXTR", "WATC", "HELD"} == set(info["tickers"])
    later = JOB_NOW - timedelta(minutes=10)  # its new rows are visible to the second run of the job
    fetcher = Fetcher({ticker: bars_of(seed) for ticker, seed in zip(["SPY", *info["tickers"]], SEEDS)})
    fetched = backtest_data.fetch_bars(backtest_data.fetch_targets(info), cfg=cfg, now=later, fetcher=fetcher,
                                       progress=lambda _: None)
    added = backtest_data.fill_sectors(backtest_data.sector_targets(info), cfg=cfg, now=later,
                                       deps=sec_deps({"EXTR": "3674", "HELD": "2834"}), progress=lambda _: None)
    assert not fetched["failed"] and sorted(added["added"]) == ["EXTR", "HELD"]
    result = run(cfg=CFG, now=later, progress=lambda _: None)
    assert result["status"] == "done" and result["counts"]["signals"] > 0

    after = draft_of(run_facts(now=JOB_NOW, collect=False, cfg=cfg))

    assert after == before
    assert v3_tx.execute(snapshot).fetchone() == prices
    assert prices[0] > 0
